// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sync"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
)

// Index holds many wishes, ready to be matched. [Open] and [Builder.Index] make
// it. It has nothing to close.
//
// Each wish has a number, from 0, in the order that their keys came. The numbers
// mean nothing in an index that was built apart. A key is the lasting name.
type Index struct {
	fields []spec
	byName map[string]uint16
	ids    *goaring.Bitmap // the wishes there are
	keys   []string        // of the wishes, in the order of ids
	end    uint32          // the next number
	layers []*layer
	lookup func() map[string]uint32

	phrased []bool // whether a wish has a phrase in each field
}

// layer holds one clause of each of its wishes. They all ask about the same
// fields in the same way, so a set or two for each value of the item answers all
// of them. A wish with several clauses alike has the first in one layer, the
// second in the next, and so on.
type layer struct {
	place
	asks  *goaring.Bitmap // wishes with a clause here
	free  *goaring.Bitmap // all others, or nil: see without
	parts []part          // one for each slot
}

// without returns the wishes that do not ask for something, to match faster where many do.
// If few do, it returns nil. There can be very many such layers, and in each of them the
// others would be nearly everybody.
func without(ids, asks *goaring.Bitmap) *goaring.Bitmap {
	if asks.Count() < ids.Count()/16 {
		return nil
	}
	return goaring.AndNot(nil, ids, asks).Clone()
}

// place says which clauses a layer holds. No two layers have the same.
type place struct {
	shape string // the slots
	nth   int    // of a wish's clauses with this shape
}

type part struct {
	values map[string]*goaring.Bitmap // for inside.In: the wishes that name each value

	// Those of each wish, in the order of asks.
	bounds  []bounds     // for inside.Range
	phrases []words      // for inside.Phrase
	areas   []globe.Area // for inside.Box and inside.Circle
}

var empty = goaring.Of()

const (
	slotSize = 3   // bytes in a shape
	notBit   = 128 // in the last of them
)

func (s slot) code() byte {
	if s.not {
		return byte(s.op) | notBit
	}
	return byte(s.op)
}

func shapeOf(slots []slot) string {
	shape := make([]byte, 0, slotSize*len(slots))
	for _, s := range slots {
		shape = append(shape, byte(s.field>>8), byte(s.field), s.code())
	}
	return string(shape)
}

func (p place) slots() []slot {
	slots := make([]slot, len(p.shape)/slotSize)
	for i := range slots {
		b := p.shape[slotSize*i:]
		slots[i] = slot{uint16(b[0])<<8 | uint16(b[1]), inside.Op(b[2] &^ notBit), b[2]&notBit != 0}
	}
	return slots
}

// compare puts layers in the order that Match goes through them. Those that are
// checked wish by wish come last.
func (p place) compare(q place) int {
	return cmp.Or(cmp.Compare(p.apart(), q.apart()), cmp.Compare(p.shape, q.shape), cmp.Compare(p.nth, q.nth))
}

// apart is 1 if a slot is checked wish by wish, and otherwise 0.
func (p place) apart() int {
	if slices.ContainsFunc(p.slots(), slot.apart) {
		return 1
	}
	return 0
}

func (s slot) apart() bool { return s.op != inside.In && s.op != inside.Has }

func (x *Index) ready() {
	slices.SortFunc(x.layers, func(a, b *layer) int { return a.compare(b.place) })
	x.phrased = make([]bool, len(x.fields))
	for _, l := range x.layers {
		for _, s := range l.slots() {
			if s.op == inside.Phrase {
				x.phrased[s.field] = true
			}
		}
	}
	x.lookup = sync.OnceValue(x.numbers)
}

// nameFields checks the fields, and makes an index without wishes ready.
func (x *Index) nameFields() error {
	if len(x.fields) > maxFields {
		return fmt.Errorf("%d fields; at most %d", len(x.fields), maxFields)
	}
	x.byName = make(map[string]uint16, len(x.fields))
	for i, f := range x.fields {
		if err := f.valid(); err != nil {
			return fmt.Errorf("field %q: %w", f.name, err)
		}
		if _, ok := x.byName[f.name]; ok {
			return fmt.Errorf("two fields are called %q", f.name)
		}
		x.byName[f.name] = uint16(i)
	}
	x.ready()
	return nil
}

// number returns the number of a field, if the index has it as it is declared.
func (x *Index) number(s spec) (uint16, error) {
	n, ok := x.byName[s.name]
	if !ok {
		return 0, goardex.ErrField
	}
	return n, x.fields[n].same(s)
}

// wishes yields the key and number of each wish.
func (x *Index) wishes() iter.Seq2[string, uint32] {
	return func(yield func(string, uint32) bool) {
		n := 0
		for wish := range x.ids.All() {
			if !yield(x.keys[n], wish) {
				return
			}
			n++
		}
	}
}

// numbers returns the number of each wish, by its key.
func (x *Index) numbers() map[string]uint32 {
	m := make(map[string]uint32, len(x.keys))
	maps.Insert(m, x.wishes())
	return m
}

// Len returns the number of wishes.
func (x *Index) Len() int { return int(x.ids.Count()) }

// End returns the number after the last wish's. A program that keeps its own
// data by wish needs room for this many. It can be more than Len, because the
// numbers of wishes that were removed are not used again.
func (x *Index) End() uint32 { return x.end }

// Lookup returns the number of the wish with this key, or ErrNoWish.
func (x *Index) Lookup(key string) (uint32, error) {
	wish, ok := x.lookup()[key]
	if !ok {
		return 0, ErrNoWish
	}
	return wish, nil
}

// Key returns the key of the wish with this number, or ErrNoWish.
func (x *Index) Key(wish uint32) (string, error) {
	if !x.ids.Contains(wish) {
		return "", ErrNoWish
	}
	return x.keys[x.ids.Rank(wish)], nil
}

// Has reports whether the index has this field, as it is declared here.
// No index of wishes has a key, a vector or a stored field.
func (x *Index) Has(field goardex.Field) bool {
	declared, err := specs([]goardex.Field{field})
	return err == nil && len(declared) > 0 && x.Check(field) == nil
}

// Check returns an error unless the index has all of these fields, as they are
// declared here. It passes over those that wishes cannot ask about. Match makes the
// same check, but only for the values it gets.
func (x *Index) Check(fields ...goardex.Field) error {
	declared, err := specs(fields)
	if err != nil {
		return fmt.Errorf("goarbell: %w", err)
	}
	var failed []error
	for _, s := range declared {
		if _, err := x.number(s); err != nil {
			failed = append(failed, fmt.Errorf("goarbell: field %q: %w", s.name, err))
		}
	}
	return errors.Join(failed...)
}

// FieldInfo describes a field of an index.
type FieldInfo struct {
	Name string
	// Type is "text", "keyword", "int64", "float64", "time", "bool" or "point".
	// Each language of a multilingual field is a text field.
	Type string
	// Analyzer is the name of a text field's analyser, and AnalyzerVersion its
	// version.
	Analyzer        string
	AnalyzerVersion uint32
	// Wishes is how many wishes ask about the field, and Size how many bytes
	// their answers take in the file.
	Wishes int
	Size   int64
}

// Fields lists the index's fields, in the order that they were declared.
func (x *Index) Fields() []FieldInfo {
	out := make([]FieldInfo, len(x.fields))
	asks := make([]goaring.Bitmap, len(x.fields))
	for i, f := range x.fields {
		out[i] = FieldInfo{Name: f.name, Type: f.kind.String(), Analyzer: f.analyzer, AnalyzerVersion: f.analyzerVersion}
	}
	for _, l := range x.layers {
		for i, s := range l.slots() {
			goaring.Or(&asks[s.field], &asks[s.field], l.asks)
			out[s.field].Size += int64(len(appendPart(nil, s, l.parts[i])))
		}
	}
	for i := range out {
		out[i].Wishes = int(asks[i].Count())
	}
	return out
}
