// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"hash/crc32"
	"io"
	"math"
	"slices"

	"github.com/jpg/goaring"
)

type section struct {
	kind  sectionType
	field uint16
	crc   uint32
	size  uint64
	sum   [sha256.Size]byte
	data  []byte
	write writing // in place of data, for one that is made as it is written
}

func newSection(kind sectionType, field uint16, data []byte) section {
	return section{kind, field, crc32.Checksum(data, castagnoli), uint64(len(data)), sha256.Sum256(data), data, nil}
}

// meter takes the data of a section that is made as it is written, and keeps only what a
// file says of it.
type meter struct {
	crc  uint32
	size uint64
	hash hash.Hash
}

func newMeter() *meter { return &meter{hash: sha256.New()} }

func (m *meter) Write(b []byte) (int, error) {
	m.crc = crc32.Update(m.crc, castagnoli, b)
	m.size += uint64(len(b))
	return m.hash.Write(b)
}

func (m *meter) section(kind sectionType, field uint16, write writing) section {
	return section{kind: kind, field: field, crc: m.crc, size: m.size, sum: [sha256.Size]byte(m.hash.Sum(nil)), write: write}
}

// sections lays out the whole build, in the order of the section table.
func (b *Builder) sections() ([]section, error) {
	var all []section
	add := func(kind sectionType, field uint16, data []byte) {
		all = append(all, newSection(kind, field, data))
	}
	// What takes the most room is not copied to lay it out. Writing it to a
	// meter cannot fail.
	made := func(kind sectionType, field uint16, write writing) {
		m := newMeter()
		write(m)
		all = append(all, m.section(kind, field, write))
	}
	add(fieldsSection, noField, b.fieldsSection())
	for _, f := range b.fields {
		n := uint16(f.number)
		switch f.kind {
		case keyKind, textKind, keywordKind:
			parts, err := f.wordSections()
			if err != nil {
				return nil, err
			}
			add(wordsSection, n, parts.words)
			if f.kind != keyKind {
				all = append(all, parts.matches.section(matchesSection, n, parts.writeMatches))
			}
			if f.kind == textKind {
				if parts.peaks != nil {
					add(peaksSection, n, parts.peaks)
				}
				if f.parts {
					add(partsSection, n, parts.parts)
				}
				if f.places {
					all = append(all, parts.positions.section(positionsSection, n, parts.writePositions))
				}
				data, err := f.lengthsSection(b.n)
				if err != nil {
					return nil, err
				}
				add(lengthsSection, n, data)
				continue
			}
			data, err := f.columnSection(b.n, parts.numbers)
			if err != nil {
				return nil, err
			}
			add(columnSection, n, data)
		case int64Kind, float64Kind, timeKind, boolKind, pointKind:
			data, err := f.columnSection(b.n, nil)
			if err != nil {
				return nil, err
			}
			add(columnSection, n, data)
		case vectorKind:
			write, err := f.vectorsSection(b.n)
			if err != nil {
				return nil, err
			}
			made(vectorsSection, n, write)
		case storedKind:
			write, err := f.storedSection(b.n)
			if err != nil {
				return nil, err
			}
			made(storedSection, n, write)
		}
	}
	slices.SortFunc(all, func(a, b section) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.field, b.field))
	})
	return all, nil
}

// identify names a build after everything in it.
func identify(n uint32, sections []section) [16]byte {
	h := sha256.New()
	h.Write(le.AppendUint32(nil, n))
	var row [12]byte
	for _, s := range sections {
		le.PutUint16(row[0:], uint16(s.kind))
		le.PutUint16(row[2:], s.field)
		le.PutUint64(row[4:], s.size)
		h.Write(row[:])
		h.Write(s.sum[:])
	}
	return [16]byte(h.Sum(nil))
}

// identifyOld is identify as it was before version 1.
func identifyOld(sections []section) [16]byte {
	h := sha256.New()
	var row [16]byte
	for _, s := range sections {
		le.PutUint16(row[0:], uint16(s.kind))
		le.PutUint16(row[2:], s.field)
		le.PutUint64(row[4:], s.size)
		le.PutUint32(row[12:], s.crc)
		h.Write(row[:])
	}
	return [16]byte(h.Sum(nil))
}

func writeFile(w io.Writer, n uint32, identity [16]byte, sections []section) (int64, error) {
	head := make([]byte, headerSize+rowSize*len(sections))
	at := alignUp(len(head), sectionAlign)
	for i, s := range sections {
		row := head[headerSize+rowSize*i:]
		le.PutUint16(row[0:], uint16(s.kind))
		le.PutUint16(row[2:], s.field)
		if !s.kind.optional() {
			le.PutUint32(row[4:], required)
		}
		le.PutUint64(row[8:], uint64(at))
		le.PutUint64(row[16:], s.size)
		le.PutUint32(row[24:], s.crc)
		if i == len(sections)-1 {
			at += int(s.size)
		} else {
			at = alignUp(at+int(s.size), sectionAlign)
		}
	}
	copy(head, magic)
	le.PutUint32(head[8:], formatVersion)
	le.PutUint32(head[12:], uint32(len(sections)))
	le.PutUint32(head[16:], n)
	le.PutUint64(head[24:], uint64(at))
	copy(head[32:], identity[:])
	le.PutUint32(head[20:], crc32.Checksum(head, castagnoli))

	written, err := w.Write(head)
	total := int64(written)
	for _, s := range sections {
		if err != nil {
			return total, err
		}
		if gap := alignUp(int(total), sectionAlign) - int(total); gap > 0 {
			written, err = w.Write(make([]byte, gap))
			total += int64(written)
			if err != nil {
				return total, err
			}
		}
		if s.write != nil {
			var made int64
			made, err = s.write(w)
			total += made
			continue
		}
		written, err = w.Write(s.data)
		total += int64(written)
	}
	return total, err
}

func (b *Builder) fieldsSection() []byte {
	out := le.AppendUint16(nil, uint16(len(b.fields)))
	for _, f := range b.fields {
		options := byte(0)
		if f.places {
			options = keepsPositions
		}
		out = append(out, byte(f.kind), options, byte(len(f.name)))
		out = append(out, f.name...)
		switch f.kind {
		case textKind:
			name := f.analyzer.Name()
			out = append(append(out, byte(len(name))), name...)
			out = le.AppendUint32(out, f.analyzer.Version())
		case vectorKind:
			out = le.AppendUint32(out, uint32(f.dims))
		}
	}
	return out
}

// wordParts is a field's words as they go into a file.
type wordParts struct {
	words, peaks                 []byte
	parts                        []byte // of words, if the field asks for them
	matches, positions           *meter
	writeMatches, writePositions writing
	numbers                      []uint32 // the number that each word ends up with
}

// wordSections lays out a field's words. Matches and Positions are most of an
// index, so they are only measured here, and made again as they are written.
func (f *fieldBuilder) wordSections() (wordParts, error) {
	parts := wordParts{matches: newMeter(), positions: newMeter()}
	total := uint64(0)
	for _, l := range f.lengths {
		total += uint64(l)
	}
	made := newPeakMaker(total, uint32(len(f.present)))
	length := func(doc uint32) uint64 { return uint64(f.lengths[doc]) }
	inside := newPartMaker()
	sorted := f.lists.sorted()
	numbers := make([]uint32, len(sorted))
	blocks := (len(sorted) + wordsPerBlock - 1) / wordsPerBlock
	rows := make([]byte, 0, (blocks+1)*wordsRow)
	first := wordsHeader + (blocks+1)*wordsRow
	row := func(at int) {
		rows = le.AppendUint64(rows, uint64(at))
		rows = le.AppendUint64(rows, parts.matches.size)
		rows = le.AppendUint64(rows, parts.positions.size)
	}
	var body []byte
	var enc listEncoder
	longest, last := 0, []byte(nil)
	for i, id := range sorted {
		word := f.lists.word(id)
		if i%wordsPerBlock == 0 {
			row(first + len(body))
			last = nil
		}
		numbers[id] = uint32(i)
		longest = max(longest, len(word))
		same := 0
		for same < len(last) && same < len(word) && last[same] == word[same] {
			same++
		}
		last = word
		body = binary.AppendUvarint(body, uint64(same))
		body = binary.AppendUvarint(body, uint64(len(word)-same))
		body = append(body, word[same:]...)
		if f.parts {
			inside.add(uint32(i), word, same)
		}
		l := &f.lists.words[id]
		if f.kind != keyKind {
			body = binary.AppendUvarint(body, uint64(l.n))
		}
		if l.n > 1 || f.places {
			f.lists.read(id, &enc.wordDocs)
		}
		if l.n == 1 {
			body = binary.AppendUvarint(body, uint64(l.first))
			if f.kind == textKind {
				body = binary.AppendUvarint(body, uint64(l.firstCount))
			}
		} else {
			data, err := enc.matches(enc.out[:0], f, id)
			if err != nil {
				return wordParts{}, err
			}
			enc.out = data
			if f.kind == textKind && l.n > perPeak {
				made.add(uint32(i), enc.docs, enc.counts, length)
			}
			body = parts.matches.record(body, data)
		}
		if f.places {
			enc.out = enc.appendPlaces(enc.out[:0])
			body = parts.positions.record(body, enc.out)
		}
	}
	parts.writeMatches = func(w io.Writer) (int64, error) {
		return f.writeRecords(w, parts.matches.size, numbers, func(b []byte, id uint32) ([]byte, error) {
			if f.lists.words[id].n == 1 {
				return b, nil
			}
			f.lists.read(id, &enc.wordDocs)
			return enc.matches(b, f, id)
		})
	}
	parts.writePositions = func(w io.Writer) (int64, error) {
		return f.writeRecords(w, parts.positions.size, numbers, func(b []byte, id uint32) ([]byte, error) {
			f.lists.read(id, &enc.wordDocs)
			return enc.appendPlaces(b), nil
		})
	}
	row(first + len(body))
	words := le.AppendUint32(nil, uint32(len(sorted)))
	words = le.AppendUint32(words, uint32(len(f.present)))
	words = le.AppendUint64(words, total)
	words = le.AppendUint32(words, uint32(longest))
	words = le.AppendUint32(words, 0)
	parts.words, parts.peaks, parts.numbers = append(append(words, rows...), body...), made.section(), numbers
	if f.parts {
		parts.parts = inside.section()
	}
	return parts, nil
}

// record adds the length of a record to body.
func (m *meter) record(body, record []byte) []byte {
	m.Write(record)
	return binary.AppendUvarint(body, uint64(len(record)))
}

// writeRecords writes one record for each word, given its number. They have size bytes in all.
func (f *fieldBuilder) writeRecords(w io.Writer, size uint64, numbers []uint32, record func(b []byte, id uint32) ([]byte, error)) (total int64, err error) {
	order := make([]uint32, len(numbers))
	for id, number := range numbers {
		order[number] = uint32(id)
	}
	out := make([]byte, 0, min(size, writeBytes))
	for _, id := range order {
		if out, err = record(out, id); err != nil {
			return total, err
		}
		if len(out) >= writeBytes {
			n, err := w.Write(out)
			total += int64(n)
			if err != nil {
				return total, err
			}
			out = out[:0]
		}
	}
	n, err := w.Write(out)
	return total + int64(n), err
}

// writeBytes is about how much writeRecords makes at a time.
const writeBytes = 1 << 18

// listEncoder lays out words' lists, and uses its memory again.
type listEncoder struct {
	wordDocs
	out []byte
}

// matches appends the record in Matches of the word that e holds.
func (e *listEncoder) matches(b []byte, f *fieldBuilder, id uint32) ([]byte, error) {
	if f.kind == textKind {
		w := width(uint64(f.lists.words[id].most - 1))
		b = append(b, w)
		for _, c := range e.counts {
			b = appendInt(b, uint64(c-1), w)
		}
	}
	return appendSet(b, e.docs)
}

// appendSet appends the smallest layout of a set.
func appendSet(b []byte, docs []uint32) ([]byte, error) {
	return goaring.AppendSorted(b, docs)
}

func (f *fieldBuilder) appendPresent(b []byte, n uint32) ([]byte, error) {
	if len(f.present) == int(n) {
		return b, nil
	}
	return appendSet(b, f.present)
}

func (f *fieldBuilder) lengthsSection(n uint32) ([]byte, error) {
	top := uint32(0)
	for _, l := range f.lengths {
		top = max(top, l)
	}
	w := width(uint64(top))
	out := le.AppendUint32(nil, top)
	out = append(out, w, 0, 0, 0)
	for _, l := range f.lengths {
		out = appendInt(out, uint64(l), w)
	}
	return f.appendPresent(out, n)
}

// columnSection lays out numbers, or the words whose new numbers are given.
func (f *fieldBuilder) columnSection(n uint32, words []uint32) ([]byte, error) {
	var values []uint64
	base := int64(0)
	switch {
	case words != nil:
		start := uint64(0)
		for _, id := range f.values {
			values = append(values, uint64(words[id]))
		}
		for _, end := range f.ends {
			slices.Sort(values[start:end])
			start = end
		}
	case f.kind == float64Kind:
		for _, v := range f.numbers {
			values = append(values, math.Float64bits(v.f))
		}
	default:
		if f.kind != boolKind && f.kind != pointKind && len(f.numbers) > 0 {
			base = slices.MinFunc(f.numbers, f.kind.compare).i
		}
		for _, v := range f.numbers {
			values = append(values, uint64(v.i)-uint64(base))
		}
	}

	several, start := false, uint64(0)
	for _, end := range f.ends {
		several = several || end-start > 1
		start = end
	}
	offsets := uint8(0)
	if several {
		offsets = offsetWidth(uint64(len(values)))
	} else {
		single := make([]uint64, n)
		for i, doc := range f.present {
			single[doc] = values[i]
		}
		values = single
	}
	w := uint8(8)
	if !f.kind.wide() {
		top := uint64(0)
		for _, v := range values {
			top = max(top, v)
		}
		w = width(top)
	}

	out := le.AppendUint64(nil, uint64(len(values)))
	out = le.AppendUint64(out, uint64(base))
	out = le.AppendUint32(out, uint32(len(f.present)))
	out = append(out, w, offsets)
	out = append(out, make([]byte, columnHeader-len(out))...)
	if several {
		out = appendInt(out, 0, offsets)
		for _, end := range f.ends {
			out = appendInt(out, end, offsets)
		}
		out = appendZeros(out, 8)
	}
	for _, v := range values {
		out = appendInt(out, v, w)
	}
	return f.appendPresent(out, n)
}

func (f *fieldBuilder) storedSection(n uint32) (writing, error) {
	w := offsetWidth(uint64(len(f.bytes)))
	out := le.AppendUint32(nil, uint32(len(f.present)))
	out = append(out, w, 0, 0, 0)
	out = appendInt(out, 0, w)
	for _, end := range f.ends {
		out = appendInt(out, end, w)
	}
	present, err := f.appendPresent(nil, n)
	return inTurn(asIs(out), asIs(f.bytes), asIs(present)), err
}

// writing makes part of a file as it is written.
type writing func(io.Writer) (int64, error)

// inTurn writes parts one after another.
func inTurn(parts ...writing) writing {
	return func(w io.Writer) (total int64, err error) {
		for _, part := range parts {
			n, err := part(w)
			if total += n; err != nil {
				return total, err
			}
		}
		return total, nil
	}
}

func asIs(b []byte) writing {
	return func(w io.Writer) (int64, error) {
		n, err := w.Write(b)
		return int64(n), err
	}
}

// writeEach lays out numbers with put, a few at a time.
func writeEach[T any](numbers []T, put func([]byte, T) []byte) writing {
	return func(w io.Writer) (total int64, err error) {
		var b []byte
		for some := range slices.Chunk(numbers, writeCount) {
			b = b[:0]
			for _, x := range some {
				b = put(b, x)
			}
			n, err := w.Write(b)
			if total += int64(n); err != nil {
				return total, err
			}
		}
		return total, nil
	}
}

// writeCount is how many numbers writeEach lays out at a time.
const writeCount = 1 << 14
