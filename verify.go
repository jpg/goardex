// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"fmt"
	"hash/crc32"
	"math"
	"slices"

	"github.com/jpg/goaring"
)

// Verify reads every open file whole. It compares each part with its checksum,
// and checks that the parts agree with each other.
func (ix *Index) Verify() error {
	for i, s := range ix.segments {
		if err := s.Verify(); err != nil {
			return fmt.Errorf("file %d: %w", i, err)
		}
	}
	if ix.segments != nil {
		return ix.verifyKeys()
	}
	complete := true
	for _, fd := range ix.fields {
		complete = complete && fd.here
	}
	var build []section
	for i, f := range ix.files {
		at := headerSize + rowSize*len(f.sections)
		if !zeros(f.data[48:headerSize]) {
			return damaged("the header's spare bytes")
		}
		for j, s := range f.sections {
			start := alignUp(at, sectionAlign)
			if !zeros(f.data[at:start]) {
				return damaged("bytes before section %d", j)
			}
			row := f.data[headerSize+rowSize*j:]
			if flags := le.Uint32(row[4:]); flags&^required != 0 || le.Uint32(row[28:]) != 0 {
				return damaged("the spare bytes of section %d", j)
			} else if s.kind.known() && s.kind.optional() == (flags == required) {
				return damaged("section %d is wrong about whether it is required", j)
			}
			if crc32.Checksum(s.data, castagnoli) != s.crc {
				return damaged("wrong checksum of section %d, type %d", j, s.kind)
			}
			at = start + len(s.data)
			if s.kind != fieldsSection || i == 0 {
				build = append(build, s)
			}
		}
	}
	if complete {
		slices.SortFunc(build, func(a, b section) int {
			return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.field, b.field))
		})
		identity := identifyOld(build)
		if le.Uint32(ix.files[0].data[8:]) > 0 {
			for i := range build {
				build[i].sum = sha256.Sum256(build[i].data)
			}
			identity = identify(ix.n, build)
		}
		if identity != ix.identity {
			return damaged("the identity is not that of the contents")
		}
	}
	sections := make([]map[sectionType][]byte, len(ix.fields))
	for _, s := range build {
		if s.kind == fieldsSection || int(s.field) >= len(sections) {
			continue // or one that this version does not know
		}
		if sections[s.field] == nil {
			sections[s.field] = map[sectionType][]byte{}
		}
		sections[s.field][s.kind] = s.data
	}
	for i, fd := range ix.fields {
		if !fd.here {
			continue
		}
		if err := fd.verify(sections[i], ix.n); err != nil {
			return fieldError(fd, err)
		}
	}
	return nil
}

func zeros(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

func (fd *fieldData) verify(data map[sectionType][]byte, n uint32) error {
	switch fd.kind {
	case vectorKind:
		return fd.vectors.verify(data[vectorsSection])
	case storedKind:
		return fd.verifyStored(data[storedSection], n)
	}
	if fd.column != nil {
		if err := fd.column.verify(data[columnSection], n); err != nil {
			return err
		}
	}
	if fd.words != nil {
		return fd.verifyWords(data, n)
	}
	return nil
}

// verifyWords reads every word, and compares what the words say of each
// document with its length or its column.
func (fd *fieldData) verifyWords(data map[sectionType][]byte, n uint32) error {
	w := fd.words
	if le.Uint32(data[wordsSection][20:]) != 0 {
		return damaged("the spare bytes of words")
	}
	for i := 1; i < w.blocks(); i++ {
		if bytes.Equal(w.rows[i*wordsRow:][:8], w.rows[(i+1)*wordsRow:][:8]) {
			return damaged("block %d of words is empty", i)
		}
	}
	var last []byte
	var set goaring.Bitmap
	var batch [256]uint32
	var lengths []uint32 // text: how many words of each document were read
	if fd.column == nil && w.n > 0 {
		lengths = make([]uint32, n)
	}
	total, longest, values := uint64(0), uint32(0), 0
	var made *peakMaker
	var docs, times []uint32
	if fd.peaks != nil {
		made = newPeakMaker(w.total, w.docs)
	}
	var inside *partMaker
	if fd.parts != nil {
		inside = newPartMaker()
	}
	var where placeReader
	var places []uint32
	length := func(doc uint32) uint64 { return fd.lengths.at(int(doc)) }
	err := w.each(func(e *entry) error {
		if e.number%wordsPerBlock != 0 {
			// next has checked that the word shares what it says it does.
			if at := sharedLength(last, e.word); at != e.shared {
				return damaged("word %d shares %d bytes, not %d", e.number, at, e.shared)
			}
		}
		if e.number > 0 && bytes.Compare(last, e.word) >= 0 || w.kind == textKind && len(e.word) == 0 {
			return damaged("word %d is out of order", e.number)
		}
		last = append(last[:0], e.word...)
		longest = max(longest, uint32(len(e.word)))
		if inside != nil {
			inside.add(e.number, e.word, e.shared)
		}
		check := func(doc uint32, count uint64) error {
			if fd.places {
				var err error
				if places, err = where.verify(places[:0]); err != nil {
					return err
				}
			}
			if fd.column != nil {
				values++
				if !fd.column.has(doc, uint64(e.number)) {
					return damaged("document %d does not have word %d", doc, e.number)
				}
				return nil
			}
			total += count
			if count > length(doc)-uint64(lengths[doc]) {
				return damaged("document %d has more than %d words", doc, length(doc))
			}
			lengths[doc] += uint32(count)
			return nil
		}
		if e.df == 1 {
			if fd.places {
				where.reset(list{doc: e.doc, count: e.count, df: 1, number: e.number, places: e.places})
			}
			return check(e.doc, uint64(e.count))
		}
		counts, err := w.open(e, &set)
		if err != nil {
			return err
		}
		if err := smallest(counts); err != nil {
			return err
		}
		if fd.places {
			where.reset(list{set: &set, counts: counts, df: e.df, number: e.number, places: e.places})
		}
		docs, times = docs[:0], times[:0]
		at := 0
		for c := set.Cursor(); ; {
			k := c.Fill(batch[:])
			for i, d := range batch[:k] {
				if err := check(d, counts.at(at+i)+1); err != nil {
					return err
				}
				if made != nil && e.df > perPeak {
					docs, times = append(docs, d), append(times, uint32(counts.at(at+i)+1))
				}
			}
			if at += k; k < len(batch) {
				if len(docs) > 0 {
					made.add(e.number, docs, times, length)
				}
				return nil
			}
		}
	})
	if err != nil {
		return err
	}
	if longest != w.longest {
		return damaged("the longest word has %d bytes, not %d", longest, w.longest)
	}
	if fd.column != nil {
		if err := fd.column.ready(); err != nil {
			return err
		}
		if want := fd.column.count(n); values != want {
			return damaged("words say %d values, not %d", values, want)
		}
		return nil
	}
	if total != w.total {
		return damaged("%d words in all, not %d", total, w.total)
	}
	section := data[lengthsSection]
	if !zeros(section[5:lengthsHeader]) {
		return damaged("the spare bytes of lengths")
	}
	top := uint32(0)
	for d, l := range lengths {
		if fd.lengths.at(d) != uint64(l) {
			return damaged("document %d has %d words, not %d", d, l, fd.lengths.at(d))
		}
		if l > 0 && fd.present != nil && !fd.present.Contains(uint32(d)) {
			return damaged("document %d has words but not the field", d)
		}
		top = max(top, l)
	}
	if le.Uint32(section) != top {
		return damaged("the greatest length is %d, not %d", top, le.Uint32(section))
	}
	if made != nil {
		if err := fd.verifyPeaks(data[peaksSection], made); err != nil {
			return err
		}
	}
	if inside != nil {
		if err := verifyParts(data[partsSection], inside); err != nil {
			return err
		}
	}
	return smallest(fd.lengths)
}

func sharedLength(a, b []byte) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// smallest returns an error if an array could have been narrower.
func smallest(a array) error {
	if a.w == 0 {
		return nil
	}
	top := uint64(0)
	for i := range len(a.b) / int(a.w) {
		top = max(top, a.at(i))
	}
	if width(top) != a.w {
		return damaged("numbers of %d bytes that fit %d", a.w, width(top))
	}
	return nil
}

// has reports whether a document has a value. Its values are in order.
func (c *column) has(doc uint32, v uint64) bool {
	lo, hi := c.find(doc)
	for lo < hi {
		switch mid := int(uint(lo+hi) / 2); cmp.Compare(c.values.at(mid), v) {
		case 0:
			return true
		case -1:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return false
}

// count returns how many values the documents have.
func (c *column) count(n uint32) int {
	if c.offsets.w != 0 {
		return int(c.offsets.at(int(n)))
	}
	return int(c.docs)
}

func (c *column) verify(data []byte, n uint32) error {
	if !zeros(data[22:columnHeader]) {
		return damaged("the spare bytes of a column")
	}
	if !c.kind.wide() {
		if err := smallest(c.values); err != nil {
			return err
		}
	}
	if c.kind != int64Kind && c.kind != timeKind && c.base != 0 {
		return damaged("a base of %d", c.base)
	}
	several, docs, least := false, uint32(0), uint64(math.MaxUint64)
	for d := range n {
		lo, hi := c.find(d)
		if lo < hi {
			docs++
			if c.present != nil && !c.present.Contains(d) {
				return damaged("document %d has a value but not the field", d)
			}
		}
		several = several || hi-lo > 1
		for i := lo; i < hi; i++ {
			v := c.values.at(i)
			least = min(least, v)
			if i > lo && c.compare(c.values.at(i-1), v) >= 0 {
				return damaged("the values of document %d are out of order", d)
			}
			if c.kind == float64Kind {
				if f := math.Float64frombits(v); f != f || v == 1<<63 {
					return damaged("document %d has the number %v", d, f)
				}
			} else if c.kind == boolKind && v > 1 {
				return damaged("document %d is neither true nor false", d)
			} else if c.kind == pointKind {
				if p := c.number(v).place(); !p.Valid() {
					return damaged("document %d has the place %v", d, p)
				}
			} else if (c.kind == int64Kind || c.kind == timeKind) && v > uint64(math.MaxInt64)-uint64(c.base) {
				return damaged("document %d has a number too large", d)
			}
		}
	}
	if docs != c.docs {
		return damaged("%d documents have the field, not %d", docs, c.docs)
	}
	if several != (c.offsets.w != 0) {
		return damaged("offsets that are not needed")
	}
	if c.offsets.w != 0 {
		end := columnHeader + len(c.offsets.b)
		if !zeros(data[end:alignUp(end, 8)]) {
			return damaged("bytes after the offsets")
		}
		if c.offsets.w != offsetWidth(c.offsets.at(int(n))) {
			return damaged("offsets of %d bytes", c.offsets.w)
		}
	}
	if (c.kind == int64Kind || c.kind == timeKind) && (docs > 0 && least != 0 || docs == 0 && c.base != 0) {
		return damaged("the base is not the smallest number")
	}
	return nil
}

func (fd *fieldData) verifyStored(data []byte, n uint32) error {
	if !zeros(data[5:storedHeader]) {
		return damaged("the spare bytes of stored values")
	}
	if fd.present != nil {
		for d := range n {
			if !fd.present.Contains(d) && len(fd.stored.read(int(d))) != 0 {
				return damaged("document %d has bytes but not the field", d)
			}
		}
	}
	if fd.stored.offsets.w != offsetWidth(uint64(len(fd.stored.data))) {
		return damaged("offsets of %d bytes", fd.stored.offsets.w)
	}
	return nil
}

func (v *vectors) verify(data []byte) error {
	if !zeros(data[12:vectorsHeader]) {
		return damaged("the spare bytes of vectors")
	}
	if v.half != nil {
		end := vectorsHeader + 2*len(v.half)
		if !zeros(data[end:alignUp(end, 4)]) {
			return damaged("bytes after the vectors")
		}
	}
	buf := make([]float32, v.dims)
	for i := range int(v.n) {
		if v.half != nil && !(v.scales[i] > 0 && v.scales[i] <= math.MaxFloat32) {
			return damaged("vector %d has the scale %v", i, v.scales[i])
		}
		x := v.readInto(buf, i)
		if err := checkVector(x, v.dims); err != nil {
			return damaged("vector %d: %v", i, err)
		}
		if v.half != nil && v.lengths[i] == 0 && v.scales[i] != 1 {
			return damaged("vector %d is all zeros, with the scale %v", i, v.scales[i])
		}
		if vectorLength(x) != v.lengths[i] {
			return damaged("vector %d has the length %v, not %v", i, vectorLength(x), v.lengths[i])
		}
	}
	return nil
}
