// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/internal/phrase"
)

// Open reads an index from data, which must not change while the Index, or one
// that a [Builder] made from it, is in use. Its sets are read where they lie.
//
// It checks everything, checksums included, and any data is safe to pass. There
// is no Verify as in Goardex, because matching needs nearly all of the file
// anyway.
func Open(data []byte) (*Index, error) {
	sections, end, err := openSections(data)
	if err != nil {
		return nil, err
	}
	x := &Index{}
	r := reader{data: sections[0]}
	x.readFields(&r)
	r.finish("fields")

	r.data = sections[1]
	x.readWishes(&r, end)
	r.finish("wishes")

	r.data = sections[2]
	x.readLayers(&r)
	r.finish("layers")
	if r.err != nil {
		return nil, r.err
	}
	x.ready()
	return x, nil
}

// openSections returns the sections, in the order of sectionTypes, and the number
// after the last wish's. It passes over sections of other types that are not required.
func openSections(data []byte) ([][]byte, uint32, error) {
	if len(data) < len(magic) || string(data[:len(magic)]) != magic {
		return nil, 0, ErrFormat
	}
	if len(data) < headerSize {
		return nil, 0, damaged("it ends too soon")
	}
	if le.Uint32(data[8:]) > formatVersion {
		return nil, 0, ErrVersion
	}
	count := uint64(le.Uint32(data[12:]))
	table := headerSize + count*rowSize
	switch {
	case le.Uint64(data[24:]) != uint64(len(data)):
		return nil, 0, damaged("%d bytes, not %d", len(data), le.Uint64(data[24:]))
	case table > uint64(len(data)):
		return nil, 0, damaged("%d sections", count)
	case le.Uint32(data[20:]) != headerSum(data[:table]):
		return nil, 0, damaged("the header does not agree with its checksum")
	case !zeros(data[32:headerSize]):
		return nil, 0, damaged("the header's spare bytes")
	}
	var sections [][]byte
	at, last := table, uint32(0) // the type and field of the row before, as one number
	for i := range count {
		row := data[headerSize+i*rowSize:]
		t, field, flags := sectionType(le.Uint16(row)), le.Uint16(row[2:]), le.Uint32(row[4:])
		place := uint32(t)<<16 | uint32(field)
		start, size := le.Uint64(row[8:]), le.Uint64(row[16:])
		before := at
		at = uint64(alignUp(int(at), sectionAlign))
		switch {
		case t == 0 || place <= last:
			return nil, 0, damaged("section type %d is out of order", t)
		case start != at || start > uint64(len(data)) || size > uint64(len(data))-start:
			return nil, 0, damaged("section type %d is out of place", t)
		case le.Uint32(row[24:]) != crc32.Checksum(data[start:start+size], castagnoli):
			return nil, 0, damaged("section type %d does not agree with its checksum", t)
		case flags&^required != 0 || le.Uint32(row[28:]) != 0 || !zeros(data[before:start]):
			return nil, 0, damaged("the spare bytes of section type %d", t)
		}
		if next := len(sections); next < len(sectionTypes) && t == sectionTypes[next] && field == noField && flags == required {
			sections = append(sections, data[start:start+size:start+size])
		} else if slices.Contains(sectionTypes, t) {
			return nil, 0, damaged("section type %d is not as it should be", t)
		} else if flags == required {
			return nil, 0, fmt.Errorf("%w: section type %d", ErrVersion, t)
		}
		at, last = start+size, place
	}
	if len(sections) != len(sectionTypes) {
		return nil, 0, damaged("%d of its %d sections", len(sections), len(sectionTypes))
	}
	if at != uint64(len(data)) {
		return nil, 0, damaged("something follows the last section")
	}
	return sections, le.Uint32(data[16:]), nil
}

func zeros(b []byte) bool {
	return !slices.ContainsFunc(b, func(x byte) bool { return x != 0 })
}

// reader takes parts off the front of data. After an error there is nothing
// left, and every part is empty.
type reader struct {
	data []byte
	err  error
}

func (r *reader) fail(format string, args ...any) {
	if r.err == nil {
		r.err = damaged(format, args...)
	}
	r.data = nil
}

func (r *reader) finish(what string) {
	if len(r.data) > 0 {
		r.fail("something follows the %s", what)
	}
}

// uvarint reads a number up to most, in its shortest form.
func (r *reader) uvarint(most uint64) uint64 {
	v, n := binary.Uvarint(r.data)
	if n <= 0 || n > 1 && r.data[n-1] == 0 || v > most {
		r.fail("a wrong number")
		return 0
	}
	r.data = r.data[n:]
	return v
}

// length reads how many parts follow. Each takes a byte or more, so there cannot
// be more than what is left.
func (r *reader) length() int { return int(r.uvarint(uint64(len(r.data)))) }

func (r *reader) take(n int) []byte {
	if n > len(r.data) {
		r.fail("it ends too soon")
		return nil
	}
	b := r.data[:n]
	r.data = r.data[n:]
	return b
}

func (r *reader) byte() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) phrase() words {
	w := words{near: uint32(r.uvarint(phrase.MostNear))}
	for i := range r.length() {
		if r.err != nil {
			break
		}
		w.order = append(w.order, phrase.Word{List: i, Gap: uint32(r.uvarint(phrase.Between))})
		w.texts = append(w.texts, r.string())
	}
	near, ok := phrase.Near(w.order, w.near)
	if !ok || near != w.near || len(w.order) < 2 || w.order[0].Gap != 0 {
		r.fail("a phrase that cannot be")
	}
	return w
}

// area reads a circle's place and distance, or two corners of a box.
func area(op inside.Op, one, two uint64) (globe.Area, bool) {
	p, q := globe.Unpack(one), globe.Unpack(two)
	if op == inside.Circle {
		a, err := globe.Circle(p, math.Float64frombits(two))
		return a, err == nil && p.Valid()
	}
	return globe.Area{South: p.Lat, North: q.Lat, West: p.Lon, East: q.Lon}, p.Valid() && q.Valid() && p.Lat <= q.Lat
}

func (r *reader) string() string { return string(r.take(int(r.uvarint(maxWord)))) }

// set reads a set, all of which must be in within.
func (r *reader) set(within *goaring.Bitmap) *goaring.Bitmap {
	s, rest, err := goaring.OpenPrefix(r.data)
	switch {
	case err != nil:
		r.fail("a set: %v", err)
		return empty
	case !goaring.Subset(s, within):
		r.fail("a set has a wish that it should not")
		return empty
	}
	r.data = rest
	return s
}

func (x *Index) readFields(r *reader) {
	n := r.length()
	if n > maxFields {
		r.fail("%d fields", n)
	}
	for range n {
		f := spec{name: r.string(), kind: inside.Kind(r.byte())}
		if f.kind == inside.Text {
			f.analyzer, f.analyzerVersion = r.string(), uint32(r.uvarint(math.MaxUint32))
		}
		if err := f.valid(); err != nil {
			r.fail("field %q: %v", f.name, err)
		}
		if r.err != nil {
			return
		}
		x.fields = append(x.fields, f)
	}
	if r.err == nil {
		if err := x.nameFields(); err != nil {
			r.fail("%v", err)
		}
	}
}

func (x *Index) readWishes(r *reader, end uint32) {
	x.ids = r.set(goaring.FromRange(0, uint64(end)))
	if x.ids.Count() > uint64(len(r.data)) { // each key takes a byte or more
		r.fail("too few keys")
		return
	}
	x.end, x.keys = end, make([]string, 0, x.ids.Count())
	seen := make(map[string]uint32, x.ids.Count())
	for wish := range x.ids.All() {
		key := r.string()
		if other, ok := seen[key]; ok { // a log may have this, and a key can say who somebody is
			r.fail("wishes %d and %d have the same key", other, wish)
		}
		if r.err != nil {
			return
		}
		seen[key] = wish
		x.keys = append(x.keys, key)
	}
}

func (x *Index) readLayers(r *reader) {
	for range r.length() {
		nth := int(r.uvarint(maxClauses))
		var slots []slot
		for range r.length() {
			field, code := r.uvarint(maxFields), r.byte()
			s := slot{uint16(field), inside.Op(code &^ notBit), code&notBit != 0}
			if int(field) >= len(x.fields) || !answers(x.fields[field].kind, s.op) {
				r.fail("a condition that cannot be")
			} else if len(slots) > 0 && slots[len(slots)-1].compare(s) > 0 {
				r.fail("conditions out of order")
			}
			if r.err != nil {
				return
			}
			slots = append(slots, s)
		}
		l := &layer{place: place{shapeOf(slots), nth}}
		before := &layer{asks: x.ids}
		if n := len(x.layers); n > 0 && x.layers[n-1].compare(l.place) >= 0 {
			r.fail("layers out of order")
		} else if l.nth > 0 {
			// Whoever has a second condition of a shape has a first one.
			if n == 0 || x.layers[n-1].place != (place{l.shape, l.nth - 1}) {
				r.fail("a layer without the one before it")
				return
			}
			before = x.layers[n-1]
		}
		l.asks = r.set(before.asks)
		if l.asks.IsEmpty() {
			r.fail("a layer without wishes")
		}
		l.free = without(x.ids, l.asks)
		for _, s := range slots {
			l.parts = append(l.parts, r.part(s, x.fields[s.field].kind, l.asks))
		}
		if r.err != nil {
			return
		}
		x.layers = append(x.layers, l)
	}
}

// answers reports whether wishes can ask this about a field of this kind.
func answers(k inside.Kind, op inside.Op) bool {
	switch op {
	case inside.In:
		return !ordered(k) && k != inside.Point
	case inside.Range:
		return ordered(k)
	case inside.Phrase:
		return k == inside.Text
	case inside.Box, inside.Circle:
		return k == inside.Point
	}
	return op == inside.Has
}

func (r *reader) part(s slot, k inside.Kind, asks *goaring.Bitmap) part {
	p := part{}
	switch s.op {
	case inside.In:
		p.values = map[string]*goaring.Bitmap{}
		last := ""
		for i := range r.length() {
			v := r.string()
			if i > 0 && v <= last {
				r.fail("values out of order")
			}
			last = v
			if k == inside.Bool && v != "true" && v != "false" {
				r.fail("the value %q of a bool", v)
			}
			set := r.set(asks)
			if set.IsEmpty() {
				r.fail("a value that no wish names")
				return p
			}
			p.values[v] = set
		}
	case inside.Range, inside.Box, inside.Circle:
		if asks.Count() > uint64(len(r.data)/boundsSize) {
			r.fail("it ends too soon")
			return p
		}
		for range asks.Count() {
			b := r.take(boundsSize)
			one, two := le.Uint64(b), le.Uint64(b[8:])
			if s.op == inside.Range {
				p.bounds = append(p.bounds, bounds{inside.Number(one), inside.Number(two)})
				continue
			}
			a, ok := area(s.op, one, two)
			if !ok {
				r.fail("an area that cannot be")
				return p
			}
			p.areas = append(p.areas, a)
		}
	case inside.Phrase:
		for range asks.Count() {
			p.phrases = append(p.phrases, r.phrase())
			if r.err != nil {
				return p
			}
		}
	}
	return p
}
