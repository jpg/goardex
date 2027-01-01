// SPDX-License-Identifier: Apache-2.0
//go:build goardex_frozen

package goardex

import (
	"bytes"
	"context"
	"fmt"
	"math/bits"
	"slices"

	"github.com/jpg/goaring"
)

// FilterPlan selects which work is done at open time and how to combine
// results. These experimental plans do not change the file.
type FilterPlan uint8

const (
	CachedBitmaps  FilterPlan = iota // ordinary Roaring, keyed by term
	FrozenPostings                   // frozen inputs and ordinary Roaring intermediates
	BitsetResults                    // regular dictionary and bitset intermediates
	FrozenBitsets                    // frozen inputs and bitset intermediates
	FrozenMasks                      // also keep dense words for large keyword lists
)

// PreparedFilters is read-only and can be shared by searchers. Text lists
// still carry their term frequencies and use the regular text matcher.
type PreparedFilters struct {
	ix     *Index
	plan   FilterPlan
	fields map[*words]map[string]item
}

const maskThreshold = 256

type posting struct {
	set  goaring.Frozen
	mask []uint64
}

// PrepareFilters makes an experimental query plan. It borrows the same
// bytes as ix. No change is made to ix or to existing searchers.
func (ix *Index) PrepareFilters(plan FilterPlan) (*PreparedFilters, error) {
	if plan > FrozenMasks {
		return nil, fmt.Errorf("goardex: unknown filter plan %d", plan)
	}
	p := &PreparedFilters{ix: ix, plan: plan}
	if !ix.canUseWords() || plan == BitsetResults {
		return p, nil
	}
	p.fields = make(map[*words]map[string]item)
	for _, fd := range ix.fields {
		if fd.kind != keywordKind || fd.words == nil {
			continue
		}
		field := make(map[string]item)
		var last []byte
		err := fd.words.each(func(e *entry) error {
			if e.number > 0 && bytes.Compare(last, e.word) >= 0 {
				return damaged("word %d is out of order", e.number)
			}
			last = append(last[:0], e.word...)
			if e.df == 1 {
				return nil
			}
			if plan == CachedBitmaps {
				b := new(goaring.Bitmap)
				if _, err := fd.words.open(e, b); err != nil {
					return err
				}
				field[string(e.word)] = item{bitmap: b}
				return nil
			}
			f, err := goaring.OpenFrozen(e.record)
			if err != nil {
				return damaged("documents of word %d: %v", e.number, err)
			}
			if f.Count() != uint64(e.df) {
				return damaged("a set of %d documents, not %d", f.Count(), e.df)
			}
			if top, _ := f.Select(f.Count() - 1); top >= ix.n {
				return damaged("document %d of %d", top, ix.n)
			}
			x := &posting{set: f}
			if plan == FrozenMasks && f.Count() >= maskThreshold {
				x.mask = make([]uint64, (ix.n+63)/64)
				var buf [256]uint32
				putDocs(x.mask, f.Cursor(), buf[:])
			}
			field[string(e.word)] = item{post: x}
			return nil
		})
		if err != nil {
			return nil, fieldError(fd, err)
		}
		p.fields[fd.words] = field
	}
	return p, nil
}

// Keep this experiment to one Roaring block. A filter then needs at most
// 8 KiB of scratch space. Other indexes use the regular searcher.
func (ix *Index) canUseWords() bool {
	return ix.segments == nil && ix.dead == nil && ix.n <= 1<<16
}

// FilterSearcher reuses its temporary sets across searches on one goroutine.
type FilterSearcher struct {
	*Searcher
	prepared *PreparedFilters
	dense    bool
	stack    pool[[]uint64]
}

// NewSearcher returns a searcher for one goroutine. Its temporary words
// are reused on subsequent calls. Only Search uses the experimental plan.
func (p *PreparedFilters) NewSearcher() *FilterSearcher {
	return &FilterSearcher{Searcher: p.ix.NewSearcher(), prepared: p, dense: p.plan >= BitsetResults}
}

// Only plain word matches or an empty text query need no further sets for
// scoring. More elaborate queries, segments and tallies use the normal path.
func canFilter(r Request) bool {
	if len(r.Tally) != 0 || len(r.Refine) != 0 || !plainWords(r.Query) {
		return false
	}
	return simpleFilter(r.Filter)
}

func plainWords(q Query) bool {
	n := q.node
	if n == nil {
		return true
	}
	if !q.flat() {
		return false
	}
	if n.op == anyOp {
		for _, k := range n.kids {
			if !plainWords(k) {
				return false
			}
		}
	}
	return !n.typing && !n.inside && n.fuzzy == 0
}

func simpleFilter(f Filter) bool {
	n := f.node
	if n == nil {
		return true
	}
	switch n.op {
	case andOp, orOp, notOp:
		for _, k := range n.kids {
			if !simpleFilter(k) {
				return false
			}
		}
		return true
	case inOp, hasOp, docsOp, rangeOp:
		return true
	}
	return false
}

// Search has the same result lifetime as Searcher.Search.
func (s *FilterSearcher) Search(ctx context.Context, r Request) (*Results, error) {
	ix := s.scorer.ix
	if !ix.canUseWords() || !canFilter(r) {
		return s.Searcher.Search(ctx, r)
	}
	defer s.release()
	s.stack.used = 0
	// Use the regular request checks, text lookup, BM25 and rank compiler.
	f := r.Filter
	r.Filter = Filter{}
	_, rank, err := s.start(ctx, r)
	if err != nil {
		return nil, err
	}
	var total int
	if s.dense {
		match, err := s.matchWords(ctx, r.Query, f)
		if err != nil {
			return nil, err
		}
		for _, w := range match {
			total += bits.OnesCount64(w)
		}
		if err = s.scoreWords(ctx, r.Query, match, total); err != nil {
			return nil, err
		}
		if err = s.collectWords(ctx, rank, match, needed(r, total)); err != nil {
			return nil, err
		}
	} else {
		set, err := s.matchFrozen(ctx, r.Query, f)
		if err != nil {
			return nil, err
		}
		total = int(set.Count())
		if err = s.scoreText(ctx, r.Query, set); err != nil {
			return nil, err
		}
		if err = s.collect(ctx, r, &found{matches: set, total: total, rank: rank}, needed(r, total)); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(s.top, s.compare)
	s.results = Results{Hits: s.results.Hits[:0]}
	if !r.NoTotal {
		s.results.Total, s.results.BestText = total, s.ranker.best
	}
	for i, c := range s.top {
		if i >= r.Offset {
			s.results.Hits = append(s.results.Hits, Hit{Doc(c.doc), c.score, c.text})
		}
	}
	return &s.results, ctx.Err()
}

func needed(r Request, total int) int {
	if r.Offset >= total || r.Limit == 0 {
		return 0
	}
	return r.Offset + min(total-r.Offset, r.Limit)
}

// Keep singleton terms in the file. This bounds the cache on fields such
// as IDs, where almost every entry is just one document.
func (s *FilterSearcher) lookup(fd *fieldData, v string) (item, error) {
	w := fd.words
	if x, ok := s.prepared.fields[w][v]; ok {
		return x, nil
	}
	e := &s.entry
	ok, err := w.find(e, []byte(v))
	if err != nil {
		return item{}, fieldError(fd, err)
	}
	if !ok {
		return item{bitmap: none}, nil
	}
	if e.df == 1 {
		return item{one: true, doc: e.doc}, nil
	}
	view := &s.views.next().set
	if _, err := w.open(e, view); err != nil {
		return item{}, fieldError(fd, err)
	}
	return item{bitmap: view}, nil
}

type item struct {
	post   *posting
	bitmap *goaring.Bitmap
	doc    uint32
	one    bool
}

func (s *FilterSearcher) bitmap(a item) *goaring.Bitmap {
	if a.post != nil {
		return a.post.set.Bitmap(&s.views.next().set)
	}
	if a.one {
		return s.fromSorted(append(s.single[:0], a.doc))
	}
	return a.bitmap
}

// matchFrozen is the control with ordinary Roaring intermediates. Keep
// leaves frozen until two operands meet, or the scorer needs a Bitmap.
func (s *FilterSearcher) matchFrozen(ctx context.Context, q Query, f Filter) (*goaring.Bitmap, error) {
	set, err := s.frozenFilter(ctx, f)
	if err != nil {
		return nil, err
	}
	b := s.bitmap(set)
	if q.node != nil {
		b = s.union(nil, s.lists, nil, b)
	}
	return b, nil
}

func (s *FilterSearcher) combine(x, y item, and bool) item {
	if x.post != nil && y.post != nil {
		a, b := x.post.set, y.post.set
		if and {
			return item{bitmap: a.And(s.made.next(), b)}
		}
		return item{bitmap: a.Or(s.made.next(), b)}
	}
	if and {
		return item{bitmap: s.and(s.bitmap(x), s.bitmap(y))}
	}
	return item{bitmap: goaring.Or(s.made.next(), s.bitmap(x), s.bitmap(y))}
}

func (s *FilterSearcher) frozenFilter(ctx context.Context, f Filter) (item, error) {
	if err := ctx.Err(); err != nil {
		return item{}, err
	}
	n := f.node
	if n != nil && n.op == inOp {
		fd, err := s.scorer.ix.use(n.field.spec())
		if err != nil {
			return item{}, err
		}
		out := item{bitmap: none}
		for i, v := range n.values {
			x, err := s.lookup(fd, v)
			if err != nil {
				return item{}, err
			}
			if i == 0 {
				out = x
			} else {
				out = s.combine(out, x, false)
			}
		}
		return out, nil
	}
	if n != nil && (n.op == andOp || n.op == orOp || n.op == notOp) {
		out := item{bitmap: none}
		if n.op == andOp {
			out.bitmap = s.scorer.ix.all
		}
		for i, k := range n.kids {
			x, err := s.frozenFilter(ctx, k)
			if err != nil {
				return item{}, err
			}
			if i == 0 {
				out = x
			} else {
				out = s.combine(out, x, n.op == andOp)
			}
		}
		if n.op == notOp {
			return item{bitmap: goaring.Flip(s.made.next(), s.bitmap(out), 0, uint64(s.scorer.ix.n))}, nil
		}
		return out, nil
	}
	b, err := s.filter(f, s.scorer.ix.all)
	return item{bitmap: b}, err
}

func putDocs(out []uint64, c goaring.Cursor, buf []uint32) {
	for {
		n := c.Fill(buf)
		for _, d := range buf[:n] {
			out[d>>6] |= 1 << (d & 63)
		}
		if n < len(buf) {
			return
		}
	}
}

func (s *FilterSearcher) addWords(out []uint64, x item) {
	switch {
	case x.one:
		out[x.doc>>6] |= 1 << (x.doc & 63)
	case x.post != nil && x.post.mask != nil:
		for i, w := range x.post.mask {
			out[i] |= w
		}
	case x.post != nil:
		putDocs(out, x.post.set.Cursor(), s.batch[:])
	case x.bitmap.Count() < maskThreshold:
		putDocs(out, x.bitmap.Cursor(), s.batch[:])
	default:
		s.members = x.bitmap.AppendWords(s.members[:0])
		for i, w := range s.members {
			out[i] |= w
		}
	}
}

// keepWords intersects an accumulator with a single term. A prepared mask
// is already the right length. For a sparse accumulator, probe Frozen
// directly. Otherwise expand the list once in scratch space.
func (s *FilterSearcher) keepWords(out []uint64, x item) {
	switch {
	case x.one:
		i := x.doc >> 6
		w := out[i] & (1 << (x.doc & 63))
		clear(out)
		out[i] = w
		return
	case x.post != nil && x.post.mask != nil:
		for i, w := range x.post.mask {
			out[i] &= w
		}
		return
	case x.post != nil && x.post.set.Count() >= maskThreshold:
		n := 0
		for _, w := range out {
			n += bits.OnesCount64(w)
			if n > 64 {
				break
			}
		}
		if n <= 64 {
			for i, w := range out {
				for ; w != 0; w &= w - 1 {
					d := uint32(64*i + bits.TrailingZeros64(w))
					if !x.post.set.Contains(d) {
						out[i] &^= 1 << (d & 63)
					}
				}
			}
			return
		}
	}
	tmp := s.buffer()
	s.addWords(tmp, x)
	for i, w := range tmp {
		out[i] &= w
	}
	s.stack.used--
}

func (s *FilterSearcher) buffer() []uint64 {
	n := (s.scorer.ix.n + 63) / 64
	p := s.stack.next()
	*p = slices.Grow((*p)[:0], int(n))[:n]
	clear(*p)
	return *p
}

func (s *FilterSearcher) invert(a []uint64) {
	for i := range a {
		a[i] = ^a[i]
	}
	if tail := s.scorer.ix.n % 64; tail != 0 {
		a[len(a)-1] &= 1<<tail - 1
	}
}

func (s *FilterSearcher) matchWords(ctx context.Context, q Query, f Filter) ([]uint64, error) {
	out := s.buffer()
	if err := s.filterWords(ctx, out, f); err != nil {
		return nil, err
	}
	if q.node != nil {
		union := s.buffer()
		for _, l := range s.lists {
			s.addWords(union, item{bitmap: l.set, doc: l.doc, one: l.set == nil})
		}
		for i, w := range union {
			out[i] &= w
		}
	}
	return out, nil
}

// filterWords writes into an empty buffer. Siblings reuse one temporary
// buffer at each level. Complements must drop padding past the last document.
func (s *FilterSearcher) filterWords(ctx context.Context, out []uint64, f Filter) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n := f.node
	if n == nil {
		s.invert(out)
		return nil
	}
	switch n.op {
	case andOp, orOp:
		if len(n.kids) == 0 && n.op == andOp {
			s.invert(out)
		}
		for i, k := range n.kids {
			if i == 0 {
				if err := s.filterWords(ctx, out, k); err != nil {
					return err
				}
				continue
			}
			// A single term can meet the accumulator directly. In particular,
			// avoid expanding thousands of documents to test a handful of bits.
			if k.node != nil && k.node.op == inOp && len(k.node.values) == 1 {
				fd, err := s.scorer.ix.use(k.node.field.spec())
				if err != nil {
					return err
				}
				x, err := s.lookup(fd, k.node.values[0])
				if err != nil {
					return err
				}
				if n.op == orOp {
					s.addWords(out, x)
				} else {
					s.keepWords(out, x)
				}
				continue
			}
			tmp := s.buffer()
			if err := s.filterWords(ctx, tmp, k); err != nil {
				return err
			}
			if n.op == andOp {
				for j, w := range tmp {
					out[j] &= w
				}
			} else {
				for j, w := range tmp {
					out[j] |= w
				}
			}
			s.stack.used--
		}
	case notOp:
		if err := s.filterWords(ctx, out, n.kids[0]); err != nil {
			return err
		}
		s.invert(out)
	case docsOp:
		for _, d := range n.docs {
			if uint32(d) >= s.scorer.ix.n {
				return fmt.Errorf("%w: %d of %d", ErrNoDocument, d, s.scorer.ix.n)
			}
			out[d>>6] |= 1 << (d & 63)
		}
	case inOp:
		fd, err := s.scorer.ix.use(n.field.spec())
		if err != nil {
			return err
		}
		for _, v := range n.values {
			x, err := s.lookup(fd, v)
			if err != nil {
				return err
			}
			s.addWords(out, x)
		}
	case hasOp:
		fd, err := s.scorer.ix.use(n.field.spec())
		if err != nil {
			return err
		}
		if fd.present == nil {
			s.invert(out)
		} else {
			s.addWords(out, item{bitmap: fd.present})
		}
	case rangeOp:
		fd, err := s.markBetween(n, s.scorer.ix.all)
		if err != nil {
			return err
		}
		if fd != nil {
			copy(out, s.bits)
			if fd.column.offsets.w == 0 && fd.present != nil {
				s.members = fd.present.AppendWords(s.members[:0])
				for i, w := range s.members {
					out[i] &= w
				}
				clear(out[len(s.members):])
			}
		}
	}
	return nil
}

// The flat query has no subgroups. The usual scorer may add scores outside
// the filter. Only matching documents are read or need to start at zero.
func (s *FilterSearcher) scoreWords(ctx context.Context, q Query, match []uint64, total int) error {
	s.ranker.best = 0
	if q.node == nil {
		s.scorer.text = s.scorer.text[:0]
		return nil
	}
	n := int(s.scorer.ix.n)
	text := slices.Grow(s.scorer.text[:0], n)[:n]
	s.scorer.text = text
	if total > n/8 {
		clear(text)
	} else {
		for i, w := range match {
			for ; w != 0; w &= w - 1 {
				text[64*i+bits.TrailingZeros64(w)] = 0
			}
		}
	}
	if err := s.score(ctx, q, 0, s.scorer.ix.all, false, true, 1); err != nil {
		return err
	}
	best := 0.0
	for i, w := range match {
		for ; w != 0; w &= w - 1 {
			best = max(best, text[64*i+bits.TrailingZeros64(w)])
		}
	}
	if best-best != 0 {
		return fmt.Errorf("goardex: a text score of %v", best)
	}
	s.ranker.best = best
	return nil
}

// collectWords streams set bits in document order straight to the ranker,
// preserving its batch boundaries and the order used to break ties.
func (s *FilterSearcher) collectWords(ctx context.Context, rank *part, match []uint64, want int) error {
	s.top = s.top[:0]
	if want == 0 && rank == nil {
		return nil
	}
	n := 0
	for i, w := range match {
		for ; w != 0; w &= w - 1 {
			s.docs[n] = uint32(64*i + bits.TrailingZeros64(w))
			n++
			if n == len(s.docs) {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := s.offerBatch(rank, n, want); err != nil {
					return err
				}
				n = 0
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.offerBatch(rank, n, want)
}
