// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
)

// Builder collects wishes for an [Index], and writes them as a file.
//
// It must not be used by two goroutines at once.
type Builder struct {
	base  *Index // the wishes as they were at the last call of Index
	byKey map[string]uint32
	added []string // the keys of new wishes, whose numbers follow those of base

	// The changes since then. Each has a number, its place in changes, and only
	// the last change to a wish counts.
	changes []change
	last    map[uint32]int
	layers  map[place]*newLayer
}

type change struct {
	wish    uint32
	removed bool
}

// newLayer holds what a layer does, with the numbers of changes in place of
// wishes.
type newLayer struct {
	asks  []int
	parts []newPart
}

type newPart struct {
	values map[string][]int

	// In the order of asks.
	bounds  []bounds
	phrases []words
	areas   []globe.Area
}

// NewBuilder makes a Builder for wishes about these fields. It returns an error
// if two share a name. Wishes cannot ask about keys, vectors and stored fields, so
// it passes over these.
func NewBuilder(fields ...goardex.Field) (*Builder, error) {
	declared, err := specs(fields)
	if err != nil {
		return nil, fmt.Errorf("goarbell: %w", err)
	}
	x := &Index{ids: empty, fields: declared}
	if err := x.nameFields(); err != nil {
		return nil, fmt.Errorf("goarbell: %w", err)
	}
	return x.NewBuilder(), nil
}

// NewBuilder returns a Builder that starts with the wishes of x, which does not
// change. Wishes keep their numbers.
func (x *Index) NewBuilder() *Builder {
	return &Builder{base: x, byKey: x.numbers()}
}

// Set makes f the wish with this key, in place of any it had. The key is a
// lasting name, such as that of a person. A person with several wishes needs a
// key for each.
//
// An item without a value in a field meets none of the field's filters, so a wish
// that refuses a brand admits an item that does not say its brand. To let one
// through elsewhere, say so, as in "from 90,000, or no salary given":
//
//	goardex.Or(salary.From(90_000), goardex.Not(salary.Has()))
//
// Some filters cannot be wishes: those that name documents or ask how a
// keyword begins, and queries that forgive typing errors, look inside words or have a word
// that is not finished.
//
// If Set returns an error, nothing has changed and the Builder can still be used.
func (b *Builder) Set(key string, f goardex.Filter) error {
	clauses, err := clausesOf(f, b.base.number)
	if err == nil && len(key) > maxWord {
		err = fmt.Errorf("a key of %d bytes; at most %d", len(key), maxWord)
	}
	wish, old := b.byKey[key]
	next := uint64(b.base.end) + uint64(len(b.added))
	if err == nil && !old && next >= mostWishes {
		err = errors.New("too many wishes")
	}
	if err != nil {
		return fmt.Errorf("goarbell: wish %q: %w", key, err)
	}
	if !old {
		wish = uint32(next)
		b.added = append(b.added, key)
		b.byKey[key] = wish
	}
	n := b.change(wish, false)
	nth := map[string]int{}
	for _, c := range clauses {
		shape := shapeOf(c.slots())
		at := place{shape, nth[shape]}
		nth[shape]++
		l := b.layers[at]
		if l == nil {
			l = &newLayer{parts: make([]newPart, len(c))}
			if b.layers == nil {
				b.layers = map[place]*newLayer{}
			}
			b.layers[at] = l
		}
		l.asks = append(l.asks, n)
		for i, t := range c {
			p := &l.parts[i]
			switch t.op {
			case inside.In:
				if p.values == nil {
					p.values = map[string][]int{}
				}
				for _, v := range t.values {
					p.values[v] = append(p.values[v], n)
				}
			case inside.Range:
				p.bounds = append(p.bounds, t.bounds)
			case inside.Phrase:
				p.phrases = append(p.phrases, t.phrase)
			case inside.Box, inside.Circle:
				p.areas = append(p.areas, t.area)
			}
		}
	}
	return nil
}

var mostWishes uint64 = math.MaxUint32 // tests change it

// Remove takes out the wish with this key, and reports whether there was one.
// Its number is not used again.
func (b *Builder) Remove(key string) bool {
	wish, ok := b.byKey[key]
	if ok {
		delete(b.byKey, key)
		b.change(wish, true)
	}
	return ok
}

func (b *Builder) change(wish uint32, removed bool) int {
	if b.last == nil {
		b.last = map[uint32]int{}
	}
	n := len(b.changes)
	b.last[wish] = n
	b.changes = append(b.changes, change{wish, removed})
	return n
}

// Index returns an Index of the wishes so far. The Builder can go on being used,
// and the Index does not change with it.
//
// An Index shares with the one before it whatever is the same in both, so a few
// changes to many wishes cost little time and memory.
func (b *Builder) Index() *Index {
	old := b.base
	if len(b.changes) == 0 {
		return old
	}
	var set, touched []uint32
	for wish, n := range b.last {
		touched = append(touched, wish)
		if !b.changes[n].removed {
			set = append(set, wish)
		}
	}
	m := merger{b, goaring.Of(touched...)}
	x := &Index{fields: old.fields, byName: old.byName, keys: old.keys, end: old.end + uint32(len(b.added))}
	x.ids = m.join(old.ids, goaring.Of(set...))
	if goaring.Equal(x.ids, old.ids) {
		x.ids = old.ids
	} else {
		x.keys = b.keys(x.ids)
	}
	for _, l := range old.layers {
		x.add(m.layer(l, b.layers[l.place], x.ids))
		delete(b.layers, l.place)
	}
	for at, l := range b.layers {
		x.add(m.layer(&layer{place: at, asks: empty, parts: make([]part, len(l.parts))}, l, x.ids))
	}
	x.ready()
	*b = Builder{base: x, byKey: b.byKey}
	return x
}

// keys returns the keys of the wishes of the next Index, in the order of ids.
func (b *Builder) keys(ids *goaring.Bitmap) []string {
	keys := make([]string, 0, ids.Count())
	for key, wish := range b.base.wishes() {
		if ids.Contains(wish) {
			keys = append(keys, key)
		}
	}
	for i, key := range b.added {
		if ids.Contains(b.base.end + uint32(i)) {
			keys = append(keys, key)
		}
	}
	return keys
}

func (x *Index) add(l *layer) {
	if !l.asks.IsEmpty() {
		x.layers = append(x.layers, l)
	}
}

// WriteTo writes an index of the wishes so far, for [Open]. The same wishes, set
// in the same order, always give the same bytes.
func (b *Builder) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(b.Index().encode())
	return int64(n), err
}

// merger puts the changes of a Builder into the sets of its last Index.
type merger struct {
	*Builder
	touched *goaring.Bitmap // the wishes that changed
}

// wish returns the wish a change is about, or false if a later change replaced
// it.
func (m merger) wish(n int) (uint32, bool) {
	wish := m.changes[n].wish
	return wish, m.last[wish] == n
}

// set returns old without the wishes that changed, and with those that the
// changes put in it. If that is old, it returns old itself. old can be nil.
func (m merger) set(old *goaring.Bitmap, changes []int) *goaring.Bitmap {
	wishes := make([]uint32, 0, len(changes))
	for _, n := range changes {
		if wish, ok := m.wish(n); ok {
			wishes = append(wishes, wish)
		}
	}
	if old == nil {
		old = empty
	}
	return m.join(old, goaring.Of(wishes...))
}

func (m merger) join(old, added *goaring.Bitmap) *goaring.Bitmap {
	if goaring.Intersects(old, m.touched) {
		old = goaring.AndNot(nil, old, m.touched)
	} else if added.IsEmpty() {
		return old
	}
	return goaring.Or(nil, old, added).Clone() // in the smallest layout
}

// source is where the bounds, phrase or area of a wish is: those of the old layer by
// their place, and after them those of the changes.
type source struct {
	wish uint32
	at   int
}

func gather[T any](from []source, old, changes []T) []T {
	out := make([]T, len(from))
	for i, s := range from {
		if s.at < len(old) {
			out[i] = old[s.at]
		} else {
			out[i] = changes[s.at-len(old)]
		}
	}
	return out
}

// layer merges one layer. ids is every wish of the new Index.
func (m merger) layer(old *layer, changes *newLayer, ids *goaring.Bitmap) *layer {
	if changes == nil {
		changes = &newLayer{parts: make([]newPart, len(old.parts))}
	}
	l := &layer{place: old.place, asks: m.set(old.asks, changes.asks)}
	same := l.asks == old.asks
	if same && ids == m.base.ids {
		return old
	}
	l.free = without(ids, l.asks)
	if same {
		l.parts = old.parts
		return l
	}

	var from []source
	if l.apart() == 1 {
		from = m.sources(old, changes)
	}
	l.parts = make([]part, len(old.parts))
	for i, s := range l.slots() {
		was, now := old.parts[i], changes.parts[i]
		switch s.op {
		case inside.In:
			l.parts[i].values = m.sets(was.values, now.values)
		case inside.Range:
			l.parts[i].bounds = gather(from, was.bounds, now.bounds)
		case inside.Phrase:
			l.parts[i].phrases = gather(from, was.phrases, now.phrases)
		case inside.Box, inside.Circle:
			l.parts[i].areas = gather(from, was.areas, now.areas)
		}
	}
	return l
}

// sources returns the wishes of a new layer in order, and where to find what each asks for.
func (m merger) sources(old *layer, changes *newLayer) []source {
	n := int(old.asks.Count())
	from := make([]source, 0, n+len(changes.asks))
	at := 0
	for wish := range old.asks.All() {
		if !m.touched.Contains(wish) {
			from = append(from, source{wish, at})
		}
		at++
	}
	for i, change := range changes.asks {
		if wish, ok := m.wish(change); ok {
			from = append(from, source{wish, n + i})
		}
	}
	slices.SortFunc(from, func(a, b source) int { return cmp.Compare(a.wish, b.wish) })
	return from
}

// sets merges the set of each value, and drops values that nobody has any more.
func (m merger) sets(old map[string]*goaring.Bitmap, changes map[string][]int) map[string]*goaring.Bitmap {
	sets := make(map[string]*goaring.Bitmap, max(len(old), len(changes)))
	for v, set := range old {
		if set = m.set(set, changes[v]); !set.IsEmpty() {
			sets[v] = set
		}
	}
	for v, ns := range changes {
		if old[v] == nil {
			if set := m.set(nil, ns); !set.IsEmpty() {
				sets[v] = set
			}
		}
	}
	return sets
}
