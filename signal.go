// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/expr"
	"github.com/jpg/goardex/internal/globe"
)

// blockSize is how many documents a signal is worked out for at a time.
const blockSize = 256

// ranker works out a Signal for documents in increasing order.
type ranker struct {
	ix    *Index
	used  int
	parts []*part
	temp  []*[blockSize]float64
	best  float64
}

// part is one signal, ready to work out. Its slices and map are used again.
type part struct {
	op     expr.Op
	factor float64
	node   *expr.Node
	kids   []*part

	col  *column
	pick pick

	origin        number
	scale, offset float64
	shape         float64      // the logarithm of the decay, or how much a line falls
	center        globe.Center // the origin, if it is a place

	like   likeness
	dense  bool // every document has a vector
	places goaring.Cursor
	// The next document that has a vector, and which vector it is.
	upcoming uint32
	at       int
	more     bool

	levels []level
	cols   []levelColumn // of every level
	vector []float32

	table []float64
	byKey map[uint64]float64
}

// level's columns are cols[lo:hi] of its part.
type level struct {
	value  float64
	lo, hi int
}

type levelColumn struct {
	col   *column
	pick  pick
	value uint64
}

func (r *ranker) part() *part {
	if r.used == len(r.parts) {
		r.parts = append(r.parts, &part{})
	}
	r.used++
	p := r.parts[r.used-1]
	*p = part{
		kids: p.kids[:0], levels: p.levels[:0], cols: p.cols[:0], vector: p.vector[:0], table: p.table[:0], byKey: p.byKey,
		like: likeness{unit: p.like.unit[:0]},
	}
	return p
}

var errFactor = errors.New("goardex: a signal's weight is a finite number")

// compile gets a signal ready.
func (r *ranker) compile(n *expr.Node) (*part, error) {
	p := r.part()
	p.op, p.factor, p.node = n.Op, n.Factor, n
	if x := n.Factor; x-x != 0 {
		return nil, errFactor
	}
	if n.Factor == 0 {
		return p, nil
	}
	switch n.Op {
	case expr.Sum, expr.Product:
		for i := range n.Parts {
			k, err := r.compile(&n.Parts[i])
			if err != nil {
				return nil, err
			}
			p.kids = append(p.kids, k)
		}
		return p, nil
	case expr.Text:
		return p, nil
	case expr.TextOverBest:
		if !(n.Floor >= 0) || math.IsInf(n.Floor, 0) {
			return nil, errors.New("goardex: the floor of TextOverBest is finite and not negative")
		}
		return p, nil
	case expr.Func:
		if n.Func == nil {
			return nil, errors.New("goardex: a nil Func")
		}
		return p, nil
	case expr.Closest:
		return p, r.compileClosest(p, n)
	}

	field, ok := n.Field.(Field)
	if !ok {
		return nil, errors.New("goardex: an empty Signal")
	}
	spec := field.spec()
	fd, err := r.ix.use(spec)
	if err != nil {
		return nil, err
	}
	switch n.Op {
	case expr.Gauss, expr.Exp, expr.Linear:
		err = p.compileDecay(fd, n)
	case expr.Lookup:
		err = p.compileLookup(fd, n)
	case expr.Similar:
		err = p.compileLike(fd, n.Vector)
	case expr.Like:
		var own *Index
		var doc uint32
		if own, doc, err = r.ix.locate(Doc(n.Doc)); err != nil {
			return nil, err
		}
		from := own.byName[fd.name].vectors
		i, ok := from.index(doc)
		if !ok {
			return nil, fieldError(fd, fmt.Errorf("%w: document %d", ErrNoVector, n.Doc))
		}
		p.vector = slices.Grow(p.vector, fd.dims)[:fd.dims]
		err = p.compileLike(fd, from.readInto(p.vector, i))
	default:
		err = fmt.Errorf("goardex: signal %d", n.Op)
	}
	if fd.column != nil && err == nil {
		p.col, p.pick = fd.column, spec.pick
		err = fd.single(spec.pick)
	}
	if err != nil {
		return nil, fieldError(fd, err)
	}
	return p, nil
}

func (p *part) compileLike(fd *fieldData, v []float32) error {
	p.dense = fd.vectors.present == nil
	if !p.dense {
		p.places = fd.vectors.present.Cursor()
		p.upcoming, p.more = p.places.Next()
	}
	return p.like.set(fd.vectors, v)
}

func (p *part) compileDecay(fd *fieldData, n *expr.Node) (err error) {
	if p.origin, err = toNumber(n.Origin); err != nil {
		return err
	}
	if p.scale, err = toDistance(n.Scale); err != nil {
		return err
	}
	if p.offset, err = toDistance(n.Offset); err != nil {
		return err
	}
	switch {
	case !(p.scale > 0) || math.IsInf(p.scale, 0):
		return errors.New("goardex: the scale of a decay is above 0")
	case !(p.offset >= 0) || math.IsInf(p.offset, 0):
		return errors.New("goardex: the offset of a decay is not negative")
	case !(n.To > 0 && n.To < 1):
		return errors.New("goardex: a decay falls to a value between 0 and 1")
	case fd.kind == pointKind && n.OneSided:
		return errors.New("goardex: a decay from a place has no sides")
	case n.Missing-n.Missing != 0:
		return errors.New("goardex: a decay's missing value is a finite number")
	case fd.kind == float64Kind && math.IsInf(p.origin.f, 0):
		return errors.New("goardex: the origin of a decay is a finite number")
	}
	if fd.kind == pointKind {
		p.center = p.origin.place().Center()
	}
	p.shape = math.Log(n.To)
	if n.Op == expr.Linear {
		p.shape = 1 - n.To
	}
	return nil
}

// decay is the value for a number.
func (p *part) decay(kind kind, v number) float64 {
	var distance float64
	if kind == float64Kind {
		if p.node.OneSided && v.f > p.origin.f {
			return 1
		}
		distance = math.Abs(v.f - p.origin.f)
	} else {
		if p.node.OneSided && v.i > p.origin.i {
			return 1
		}
		lo, hi := min(v.i, p.origin.i), max(v.i, p.origin.i)
		distance = float64(uint64(hi) - uint64(lo))
	}
	return p.fall(distance)
}

// fall is the value at a distance from the origin.
func (p *part) fall(distance float64) float64 {
	x := max(0, distance-p.offset) / p.scale
	switch p.op {
	case expr.Gauss:
		return math.Exp(p.shape * x * x)
	case expr.Exp:
		return math.Exp(p.shape * x)
	}
	return max(0, 1-float64(p.shape*x))
}

func (p *part) compileLookup(fd *fieldData, n *expr.Node) error {
	if n.Otherwise-n.Otherwise != 0 {
		return errors.New("goardex: Lookup's other value is a finite number")
	}
	p.col = fd.column
	if fd.kind == keywordKind || p.col.values.w <= 1 {
		size := 256
		if fd.kind == keywordKind {
			size = max(1, int(fd.words.n))
		}
		for range size {
			p.table = append(p.table, n.Otherwise)
		}
	} else if p.byKey == nil {
		p.byKey = map[uint64]float64{}
	} else {
		clear(p.byKey)
	}
	put := func(v uint64, to float64) {
		if len(p.table) == 0 {
			p.byKey[v] = to
		} else if v < uint64(len(p.table)) {
			p.table[v] = to
		}
	}
	// A number below the column's base is in no document.
	putInt := func(v int64, to float64) {
		if v >= p.col.base {
			put(uint64(v)-uint64(p.col.base), to)
		}
	}
	switch values := n.Values.(type) {
	case map[string]float64:
		var e entry
		for k, to := range values {
			ok, err := fd.words.find(&e, []byte(k))
			if err != nil {
				return err
			}
			if ok {
				put(uint64(e.number), to)
			}
		}
	case map[int64]float64:
		for k, to := range values {
			putInt(k, to)
		}
	case map[float64]float64:
		for k, to := range values {
			if k == k {
				put(math.Float64bits(k+0), to)
			}
		}
	case map[bool]float64:
		for k, to := range values {
			putInt(boolNumber(k).i, to)
		}
	case map[time.Time]float64:
		seen := make(map[int64]bool, len(values))
		for k, to := range values {
			v, err := toNumber(k)
			if err != nil {
				return err
			}
			if seen[v.i] {
				return fmt.Errorf("goardex: Lookup has two values for the millisecond of %v", k)
			}
			seen[v.i] = true
			putInt(v.i, to)
		}
	default:
		return fmt.Errorf("goardex: Lookup of %T", n.Values)
	}
	return nil
}

func (r *ranker) compileClosest(p *part, n *expr.Node) error {
	own, doc, err := r.ix.locate(Doc(n.Doc))
	if err != nil {
		return err
	}
	for _, l := range n.Levels {
		if l.Value-l.Value != 0 {
			return errors.New("goardex: a level's value is a finite number")
		}
		out, possible := level{value: l.Value, lo: len(p.cols)}, true
		for _, f := range l.Fields {
			s := f.(Field).spec()
			fd, err := r.ix.use(s)
			if err != nil {
				return err
			}
			if err := fd.single(s.pick); err != nil {
				return fieldError(fd, err)
			}
			from := own.byName[fd.name]
			if err := from.single(s.pick); err != nil {
				return fieldError(fd, err)
			}
			v, ok := from.column.one(doc, s.pick)
			if ok && from != fd {
				if v, ok, err = fd.words.number(from.words, v); err != nil {
					return fieldError(fd, err)
				}
			}
			possible = possible && ok
			p.cols = append(p.cols, levelColumn{fd.column, s.pick, v})
		}
		if out.hi = len(p.cols); possible {
			p.levels = append(p.levels, out)
		}
	}
	return nil
}

func (p *part) agrees(l level, doc uint32) bool {
	for i := l.lo; i < l.hi; i++ {
		c := &p.cols[i]
		// Most documents differ, so look at the value before asking whether
		// it is there. Only a missing value is stored as 0.
		if c.col.offsets.w == 0 {
			if c.col.values.at(int(doc)) != c.value {
				return false
			}
			if c.value != 0 || c.col.present == nil {
				continue
			}
		}
		if v, ok := c.col.one(doc, c.pick); !ok || v != c.value {
			return false
		}
	}
	return true
}

// reach moves on to document d, and reports whether it has a vector.
func (p *part) reach(d uint32) bool {
	if p.more && p.upcoming < d {
		p.upcoming, p.more = p.places.Next()
		p.at++
		if p.more && p.upcoming < d {
			p.places.Seek(d)
			p.at = int(p.places.Pos())
			p.upcoming, p.more = p.places.Next()
		}
	}
	return p.more && p.upcoming == d
}

// eval works a signal out for up to blockSize documents. text has their text
// scores.
func (r *ranker) eval(p *part, depth int, docs []uint32, text, out []float64) {
	out = out[:len(docs)]
	if p.factor == 0 {
		clear(out)
		return
	}
	switch p.op {
	case expr.Sum, expr.Product:
		if depth == len(r.temp) {
			r.temp = append(r.temp, new([blockSize]float64))
		}
		temp := r.temp[depth][:len(docs)]
		start := 0.0
		if p.op == expr.Product {
			start = 1
		}
		for i := range out {
			out[i] = start
		}
		for _, k := range p.kids {
			r.eval(k, depth+1, docs, text, temp)
			if p.op == expr.Sum {
				for i, v := range temp {
					out[i] += v
				}
			} else {
				for i, v := range temp {
					out[i] *= v
				}
			}
		}
	case expr.Text:
		copy(out, text)
	case expr.TextOverBest:
		over := max(r.best, p.node.Floor)
		for i := range out {
			out[i] = 0
			if over > 0 {
				out[i] = text[i] / over
			}
		}
	case expr.Gauss, expr.Exp, expr.Linear:
		for i, d := range docs {
			if v, ok := p.col.one(d, p.pick); ok && p.col.kind == pointKind {
				out[i] = p.fall(p.col.distance(&p.center, d))
			} else if ok {
				out[i] = p.decay(p.col.kind, p.col.number(v))
			} else {
				out[i] = p.node.Missing
			}
		}
	case expr.Similar, expr.Like:
		for i, d := range docs {
			at := int(d)
			if !p.dense {
				if !p.reach(d) {
					out[i] = 0
					continue
				}
				at = p.at
			}
			out[i] = p.like.cosine(at)
		}
	case expr.Closest:
		for i, d := range docs {
			out[i] = 0
			for _, l := range p.levels {
				if p.agrees(l, d) {
					out[i] = l.value
					break
				}
			}
		}
	case expr.Lookup:
		for i, d := range docs {
			out[i] = p.node.Otherwise
			v, ok := p.col.one(d, p.pick)
			if !ok {
				continue
			}
			if len(p.table) > 0 {
				out[i] = p.table[v]
			} else if to, ok := p.byKey[v]; ok {
				out[i] = to
			}
		}
	case expr.Func:
		for i, d := range docs {
			out[i] = p.node.Func(r.ix.first+d, text[i], r.best)
		}
	}
	if p.factor != 1 {
		for i := range out {
			out[i] = float64(p.factor * out[i])
		}
	}
}
