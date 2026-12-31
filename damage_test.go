// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/internal/expr"
	"github.com/jpg/goardex/internal/globe"
)

// TestDamaged changes bytes at random. These tests make the damage that chance
// is unlikely to: each breaks one rule of FORMAT.md and keeps the others, with
// the checksums put right, and the error must say which.

var (
	dID   = Key("id")
	dText = Text("text", whitespace.Analyzer).WithParts()
	dTag  = Keyword("tag")
	dTags = Keyword("tags")
	dNum  = Int64("num")
	dNums = Int64("nums")
	dReal = Float64("real")
	dVec  = Vector("vec", 3)
	dHalf = Vector("half", 3)
	dCard = Stored("card")
	dAt   = Point("at")
)

// Their places in the file.
const (
	atID uint16 = iota
	atText
	atTag
	atTags
	atNum
	atNums
	atReal
	atVec
	atHalf
	atCard
	atAt
)

// sound writes an index of 100 documents. The last lacks every field that it can.
func sound(t *testing.T) []byte {
	b, err := NewBuilder(dID, dText, dTag, dTags, dNum, dNums, dReal, dVec, dHalf, dCard, dAt)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		x := float32(i)
		values := []Value{dID.Value(fmt.Sprint("d", i)), dTag.Value([]string{"a", "b"}[i%2]), dNum.Value(int64(i)), dReal.Value(float64(i) * 1.5)}
		if i == 7 {
			values[2] = dNum.Value(1000)
		}
		if i < 99 {
			text := strings.Repeat("common ", 1+i%3)
			if i < 80 {
				text += "often "
			}
			if i < 40 {
				text += fmt.Sprintf("w%02d ", i)
			}
			if i == 98 {
				text += "zz"
			}
			values = append(values, dText.Value(text), dCard.Value([]byte(text)))
			if i == 0 {
				values = append(values, dTags.Value("x", "y"), dNums.Value(1, 2))
			} else {
				values = append(values, dTags.Value("x"), dNums.Value(int64(i+3)))
			}
		}
		if i < 49 {
			values = append(values, dVec.Value([]float32{x / 3, 1.1, -x / 7}), dHalf.Value([]float32{x, 1, -x}))
			if i == 0 {
				values = append(values, dAt.Value(LatLon{2, 3}, LatLon{-1, 5}))
			} else {
				values = append(values, dAt.Value(LatLon{float64(i), -float64(i)}))
			}
		}
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// same writes an index of three documents with the same tag.
func same(t *testing.T) []byte {
	b, err := NewBuilder(dTag)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := b.Add(dTag.Value("a")); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// parts are the sections of a file that is being changed.
type parts struct{ sections []section }

func (p *parts) find(kind sectionType, field uint16) *section {
	i := slices.IndexFunc(p.sections, func(s section) bool { return s.kind == kind && s.field == field })
	return &p.sections[i]
}

func (p *parts) edit(kind sectionType, field uint16, change func([]byte) []byte) {
	s := p.find(kind, field)
	s.data = change(slices.Clone(s.data))
}

func (p *parts) drop(kind sectionType, field uint16) {
	p.sections = slices.DeleteFunc(p.sections, func(s section) bool { return s.kind == kind && s.field == field })
}

// put changes one number of a section.
func (p *parts) put(kind sectionType, field uint16, at int, v uint64, w uint8) {
	p.edit(kind, field, func(b []byte) []byte {
		copy(b[at:], appendInt(nil, v, w))
		return b
	})
}

// cut keeps only so many bytes of a section.
func (p *parts) cut(kind sectionType, field uint16, size int) {
	p.edit(kind, field, func(b []byte) []byte { return b[:size] })
}

// rewrite writes a file again after change has been at its sections.
func rewrite(t *testing.T, data []byte, change func(p *parts)) []byte {
	t.Helper()
	ix, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	p := &parts{slices.Clone(ix.files[0].sections)}
	change(p)
	for i := range p.sections {
		s := &p.sections[i]
		*s = newSection(s.kind, s.field, s.data)
	}
	var out bytes.Buffer
	if _, err := writeFile(&out, ix.n, identify(ix.n, p.sections), p.sections); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// columnParts is a Column section, to change.
type columnParts struct {
	base            int64
	docs            uint32
	w, o            uint8
	offsets, values []uint64
	present         []uint32 // nil if every document has the field
}

func (p *parts) editColumn(t *testing.T, field uint16, change func(c *columnParts)) {
	p.edit(columnSection, field, func(b []byte) []byte {
		old, err := openColumn(b, int64Kind, 100)
		if err != nil {
			t.Fatal(err)
		}
		c := columnParts{base: old.base, docs: old.docs, w: old.values.w, o: old.offsets.w}
		if c.o != 0 {
			for i := range 101 {
				c.offsets = append(c.offsets, old.offsets.at(i))
			}
		}
		for i := range int(le.Uint64(b)) {
			c.values = append(c.values, old.values.at(i))
		}
		if old.present != nil {
			c.present = slices.Collect(old.present.All())
		}
		change(&c)
		out := le.AppendUint64(nil, uint64(len(c.values)))
		out = le.AppendUint64(out, uint64(c.base))
		out = le.AppendUint32(out, c.docs)
		out = append(append(out, c.w, c.o), make([]byte, 10)...)
		for _, v := range c.offsets {
			out = appendInt(out, v, c.o)
		}
		out = appendZeros(out, 8)
		for _, v := range c.values {
			out = appendInt(out, v, c.w)
		}
		if c.present != nil {
			out = appendDocs(t, out, c.present)
		}
		return out
	})
}

func appendDocs(t *testing.T, b []byte, docs []uint32) []byte {
	b, err := goaring.AppendSorted(b, docs)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// give adds a last value to document 0.
func (c *columnParts) give(v uint64) {
	c.values = slices.Insert(c.values, int(c.offsets[1]), v)
	for i := range c.offsets[1:] {
		c.offsets[i+1]++
	}
}

func upTo(n uint32) []uint32 {
	docs := make([]uint32, n)
	for i := range docs {
		docs[i] = uint32(i)
	}
	return docs
}

func TestBrokenRules(t *testing.T) {
	whole := sound(t)
	for _, test := range []struct {
		want   string
		change func(p *parts)
	}{
		{"", func(*parts) {}},

		// The file.
		{"no list of fields", func(p *parts) { p.drop(fieldsSection, noField) }},
		{`field "tag" has the wrong sections`, func(p *parts) { p.drop(columnSection, atTag) }},

		{"a section of type 10 for field 11", func(p *parts) { p.find(peaksSection, atText).field = 11 }},

		// The list of fields.
		{`name "\xffum"`, func(p *parts) {
			p.edit(fieldsSection, noField, func(b []byte) []byte { return bytes.Replace(b, []byte("num"), []byte("\xffum"), 1) })
		}},
		{"1 bytes after the list of fields", func(p *parts) {
			p.edit(fieldsSection, noField, func(b []byte) []byte { return append(b, 0) })
		}},
		{`field "vec" has 0 dimensions`, func(p *parts) {
			p.edit(fieldsSection, noField, func(b []byte) []byte {
				le.PutUint32(b[bytes.Index(b, []byte("vec"))+3:], 0)
				return b
			})
		}},
		{`two fields are called "tag"`, func(p *parts) {
			p.edit(fieldsSection, noField, func(b []byte) []byte { return bytes.Replace(b, []byte("num"), []byte("tag"), 1) })
		}},
		{"two keys", func(p *parts) {
			p.edit(fieldsSection, noField, func(b []byte) []byte {
				b[bytes.Index(b, []byte("tag"))-3] = byte(keyKind)
				return b
			})
		}},

		// Documents with a field.
		{`field "id": 1 bytes too many`, func(p *parts) {
			p.edit(columnSection, atID, func(b []byte) []byte { return append(b, 0) })
		}},

		{`field "nums": 101 documents of 100`, func(p *parts) { p.put(columnSection, atNums, 16, 101, 4) }},
		{`field "nums": a set of 99 documents, not 98`, func(p *parts) { p.put(columnSection, atNums, 16, 98, 4) }},

		// Columns.
		{`field "nums": column of 101 values, not 100`, func(p *parts) { p.put(columnSection, atNums, 0, 101, 8) }},
		{`field "nums": bytes after the offsets`, func(p *parts) { p.put(columnSection, atNums, columnHeader+4*101, 1, 1) }},
		{`field "num": column is cut short`, func(p *parts) { p.cut(columnSection, atNum, columnHeader-1) }},
		{`field "nums": column offsets are cut short`, func(p *parts) { p.cut(columnSection, atNums, columnHeader+4*101-1) }},
		{`field "nums": column is cut short`, func(p *parts) { p.cut(columnSection, atNums, columnHeader+4*101) }},
		{`field "nums": column values are cut short`, func(p *parts) { p.cut(columnSection, atNums, columnHeader+4*101+4+99) }},
		{`field "num": numbers of 2 bytes that fit 1`, func(p *parts) {
			p.editColumn(t, atNum, func(c *columnParts) { c.values[7] = 7 })
		}},
		{`field "real": document 3 has the number NaN`, func(p *parts) {
			p.editColumn(t, atReal, func(c *columnParts) { c.values[3] = math.Float64bits(math.NaN()) })
		}},
		{`field "real": a base of 1`, func(p *parts) {
			p.editColumn(t, atReal, func(c *columnParts) { c.base = 1 })
		}},
		{`field "real": document 3 has the number -0`, func(p *parts) {
			p.editColumn(t, atReal, func(c *columnParts) { c.values[3] = 1 << 63 })
		}},
		{`field "num": document 7 has a number too large`, func(p *parts) {
			p.editColumn(t, atNum, func(c *columnParts) { c.base = math.MaxInt64 - 999 })
		}},
		{`field "num": the base is not the smallest number`, func(p *parts) {
			p.editColumn(t, atNum, func(c *columnParts) { c.values[0]++ })
		}},
		{`field "nums": 99 documents have the field, not 100`, func(p *parts) {
			p.editColumn(t, atNums, func(c *columnParts) { c.docs, c.present = 100, nil })
		}},
		{`field "nums": offsets that are not needed`, func(p *parts) {
			p.editColumn(t, atNums, func(c *columnParts) {
				c.values = slices.Delete(c.values, 1, 2)
				for i := range c.offsets[1:] {
					c.offsets[i+1]--
				}
			})
		}},
		{`field "nums": offsets of 8 bytes`, func(p *parts) {
			p.editColumn(t, atNums, func(c *columnParts) { c.o = 8 })
		}},

		{`field "at": the values of document 0 are out of order`, func(p *parts) {
			p.editColumn(t, atAt, func(c *columnParts) { c.values[0], c.values[1] = c.values[1], c.values[0] })
		}},
		{`field "at": document 1 has the place {900000001 0}`, func(p *parts) {
			p.editColumn(t, atAt, func(c *columnParts) { c.values[2] = globe.Place{Lat: 900_000_001}.Pack() })
		}},
		{`field "at": document 1 has the place {0 1800000000}`, func(p *parts) {
			p.editColumn(t, atAt, func(c *columnParts) { c.values[2] = globe.Place{Lon: 1_800_000_000}.Pack() })
		}},
		{`field "at": a base of 1`, func(p *parts) {
			p.editColumn(t, atAt, func(c *columnParts) { c.base = 1 })
		}},

		// Words, and what their documents have.
		{`field "text": words are cut short`, func(p *parts) { p.cut(wordsSection, atText, wordsHeader-1) }},
		{`field "text": word 42`, func(p *parts) { // zz, which is last, no times in its document
			p.edit(wordsSection, atText, func(b []byte) []byte {
				b[len(b)-1] = 0
				return b
			})
		}},
		{`field "text": block 1 of words is empty`, func(p *parts) {
			p.edit(wordsSection, atText, func(b []byte) []byte {
				rows := b[wordsHeader:]
				copy(rows[wordsRow:][:8], rows[2*wordsRow:])
				return b
			})
		}},
		{`field "text": numbers of 1 bytes that fit 0`, func(p *parts) { // every count of the first word is 1
			p.edit(matchesSection, atText, func(b []byte) []byte {
				clear(b[1 : 1+99])
				return b
			})
		}},
		{`field "text": word 1 shares 1 bytes, not 0`, func(p *parts) { // cften, after common
			p.edit(wordsSection, atText, func(b []byte) []byte { return bytes.Replace(b, []byte("often"), []byte("cften"), 1) })
		}},
		{`field "tag": 100 documents, or 99`, func(p *parts) { p.put(wordsSection, atTag, 4, 99, 4) }},
		{`field "tags": words say 100 values, not 101`, func(p *parts) {
			p.editColumn(t, atTags, func(c *columnParts) {
				at := c.offsets[2]
				c.values = slices.Insert(c.values, int(at), 1) // document 1 has y too
				for i := range c.offsets[2:] {
					c.offsets[i+2]++
				}
			})
		}},
		{`field "tags": word 9 of 2`, func(p *parts) {
			p.editColumn(t, atTags, func(c *columnParts) { c.give(9) })
		}},

		{`field "text": 4000000000 words do not fit`, func(p *parts) { p.put(wordsSection, atText, 0, 4_000_000_000, 4) }},
		{`field "text": the longest word has 6 bytes, not 7`, func(p *parts) { p.put(wordsSection, atText, 16, 7, 4) }},
		{`field "text": the spare bytes of words`, func(p *parts) { p.put(wordsSection, atText, 20, 1, 4) }},

		// Lengths.
		{`field "text": the spare bytes of lengths`, func(p *parts) { p.put(lengthsSection, atText, 5, 1, 1) }},
		{`field "text": the greatest length is 5, not 6`, func(p *parts) { p.put(lengthsSection, atText, 0, 6, 4) }},
		{`field "text": lengths`, func(p *parts) { p.cut(lengthsSection, atText, lengthsHeader-1) }},
		{`field "text": the lengths of texts with words are 0`, func(p *parts) { p.put(lengthsSection, atText, 4, 0, 1) }},
		{`field "text": document 97 has more than 1 words`, func(p *parts) { p.put(lengthsSection, atText, lengthsHeader+97, 1, 1) }},
		{`field "text": document 97 has 2 words, not 3`, func(p *parts) { p.put(lengthsSection, atText, lengthsHeader+97, 3, 1) }},
		{`field "text": lengths are cut short`, func(p *parts) { p.cut(lengthsSection, atText, lengthsHeader+99) }},
		{`field "text": document 98 has words but not the field`, func(p *parts) {
			p.edit(lengthsSection, atText, func(b []byte) []byte {
				return appendDocs(t, b[:lengthsHeader+100], append(upTo(98), 99))
			})
		}},

		// Peaks.
		{`field "text": peaks are cut short`, func(p *parts) { p.cut(peaksSection, atText, peaksHeader-1) }},
		{`field "text": peaks do not end where they should`, func(p *parts) {
			p.edit(peaksSection, atText, func(b []byte) []byte { return append(b, 0) })
		}},

		// Parts of words.
		{`field "text": parts of words are cut short`, func(p *parts) { p.cut(partsSection, atText, partsHeader-1) }},
		{`field "text": parts of words are cut short`, func(p *parts) { p.cut(partsSection, atText, partsHeader+partsRow) }},
		{`field "text": part 0 of words`, func(p *parts) { p.put(partsSection, atText, partsHeader, 1, 1) }},
		{`field "text": part 1 of words`, func(p *parts) { p.put(partsSection, atText, partsHeader+partsRow, 0, 8) }},
		{`field "text": parts are not those of the words`, func(p *parts) { p.put(partsSection, atText, 4, 1, 4) }},
		{`field "tag" has the wrong sections`, func(p *parts) {
			p.sections = append(p.sections, section{kind: partsSection, field: atTag, data: make([]byte, partsHeader)})
		}},

		// Vectors.
		{`field "vec": vectors`, func(p *parts) { p.cut(vectorsSection, atVec, vectorsHeader-1) }},
		{`field "half": vectors are cut short`, func(p *parts) { p.cut(vectorsSection, atHalf, vectorsHeader+2*3*49) }},
		{`field "vec": lengths of vectors are cut short`, func(p *parts) { p.cut(vectorsSection, atVec, vectorsHeader+4*3*49+4*48) }},
		{`field "half": bytes after the vectors`, func(p *parts) { p.put(vectorsSection, atHalf, vectorsHeader+2*3*49, 1, 1) }},

		{`field "vec": vectors are cut short`, func(p *parts) { p.cut(vectorsSection, atVec, vectorsHeader+4*3*49-1) }},
		{`field "half": vectors are cut short`, func(p *parts) { p.cut(vectorsSection, atHalf, vectorsHeader+2*3*49-1) }},
		{`field "half": scales of vectors are cut short`, func(p *parts) { p.cut(vectorsSection, atHalf, vectorsHeader+2*3*49+2+4*48) }},

		{`field "vec": vectors of form 2`, func(p *parts) { p.put(vectorsSection, atVec, 8, 2, 4) }},

		// Stored values.
		{`field "card": stored values are cut short`, func(p *parts) { p.cut(storedSection, atCard, storedHeader+4*101+9) }},
		{`field "card": document 98 has bytes but not the field`, func(p *parts) {
			p.edit(storedSection, atCard, func(b []byte) []byte {
				end := storedHeader + 4*101 + int(le.Uint32(b[storedHeader+4*100:]))
				return appendDocs(t, b[:end], append(upTo(98), 99))
			})
		}},
		{`field "card": stored values`, func(p *parts) { p.cut(storedSection, atCard, storedHeader-1) }},
		{`field "card": stored offsets are cut short`, func(p *parts) { p.cut(storedSection, atCard, storedHeader+4*101-1) }},
		{`field "card": the spare bytes of stored values`, func(p *parts) { p.put(storedSection, atCard, 5, 1, 1) }},
		{`field "card": offsets of 8 bytes`, func(p *parts) {
			p.edit(storedSection, atCard, func(b []byte) []byte {
				out := append(slices.Clone(b[:4]), 8, 0, 0, 0)
				for i := range 101 {
					out = le.AppendUint64(out, uint64(le.Uint32(b[storedHeader+4*i:])))
				}
				return append(out, b[storedHeader+4*101:]...)
			})
		}},
	} {
		ix, err := Open(rewrite(t, whole, test.change))
		if err == nil {
			err = ix.Verify()
		}
		checkDamage(t, err, test.want)
	}

	// Documents that share the only word, in an index that has no word.
	ix, err := Open(rewrite(t, same(t), func(p *parts) {
		p.cut(matchesSection, 0, 0)
		p.edit(wordsSection, 0, func([]byte) []byte {
			b := le.AppendUint32(make([]byte, 4), 3) // no words, in 3 documents
			b = append(b, make([]byte, wordsHeader-len(b))...)
			b = le.AppendUint64(b, wordsHeader+wordsRow) // where the words end
			return append(b, make([]byte, wordsRow-8)...)
		})
	}))
	if err != nil {
		t.Fatal(err)
	}
	checkDamage(t, ix.Verify(), `field "tag": documents but no words`)
}

func checkDamage(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Errorf("a sound file: %v", err)
		}
		return
	}
	got := fmt.Sprint(err)
	kind := ErrDamaged
	if strings.Contains(want, "of form") {
		kind = ErrVersion
	}
	if field, what, ok := strings.Cut(want, ": "); ok && strings.HasPrefix(field, "field ") {
		want = field + ": " + kind.Error() + ": " + what
	} else {
		want = kind.Error() + ": " + want
	}
	if got != want || !errors.Is(err, kind) {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestBrokenValues(t *testing.T) {
	sold, spot := Bool("sold"), Vector("spot", 2)
	b, err := NewBuilder(sold, spot)
	if err != nil {
		t.Fatal(err)
	}
	for _, values := range [][]Value{{sold.Value(true), spot.Value([]float32{0, 0})}, {sold.Value(false), spot.Value([]float32{1, 2})}} {
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	for want, change := range map[string]func(p *parts){
		`field "sold": document 0 is neither true nor false`:      func(p *parts) { p.put(columnSection, 0, columnHeader, 2, 1) },
		`field "spot": vector 0 is all zeros, with the scale 0.5`: func(p *parts) { p.put(vectorsSection, 1, vectorsHeader+2*4, uint64(math.Float32bits(0.5)), 4) },
	} {
		ix, err := Open(rewrite(t, out.Bytes(), change))
		if err != nil {
			t.Fatal(err)
		}
		checkDamage(t, ix.Verify(), want)
	}
}

// Files with other contents never have the same identity.
func TestIdentity(t *testing.T) {
	seen := map[[16]byte]string{}
	note, text := Stored("note"), Text("text", whitespace.Analyzer)
	add := func(what string, notes ...[]byte) {
		b, err := NewBuilder(note, text)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range notes {
			if n == nil {
				err = b.Add()
			} else {
				err = b.Add(note.Value(n))
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		var out bytes.Buffer
		if _, err := b.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		ix, err := Open(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if err := ix.Verify(); err != nil {
			t.Error(err)
		}
		if other, ok := seen[ix.identity]; ok {
			t.Errorf("%s has the identity of %s", what, other)
		}
		seen[ix.identity] = what
	}
	add("nothing")
	add("one document without a field", nil)
	add("two of them", nil, nil)

	// These differ by the polynomial of the checksum, so it is the same for both.
	one, two := []byte("a note"), []byte("a note")
	for i, c := range binary.LittleEndian.AppendUint64(nil, 1|crc32.Castagnoli<<1)[:5] {
		two[i] ^= c
	}
	if crc32.Checksum(one, castagnoli) != crc32.Checksum(two, castagnoli) || bytes.Equal(one, two) {
		t.Fatalf("%x and %x", one, two)
	}
	add("a note", one)
	add("another", two)
}

// Every way to cut the list of fields short is one.
func TestShortListOfFields(t *testing.T) {
	whole := sound(t)
	size := 0
	rewrite(t, whole, func(p *parts) { size = len(p.find(fieldsSection, noField).data) })
	for n := range size {
		_, err := Open(rewrite(t, whole, func(p *parts) { p.cut(fieldsSection, noField, n) }))
		checkDamage(t, err, "the list of fields is cut short")
	}
}

// These are damage to the header and the section table.
func TestBrokenHeader(t *testing.T) {
	whole := sound(t)
	count := int(le.Uint32(whole[12:]))
	for want, change := range map[string]func(b []byte) []byte{
		"4000000000 sections": func(b []byte) []byte {
			le.PutUint32(b[12:], 4_000_000_000)
			return b
		},
		"the last section does not end the file": func(b []byte) []byte {
			b = append(b, 0)
			Reseal(b)
			return b
		},
		"section 0 has no type": func(b []byte) []byte {
			b[headerSize] = 0
			Reseal(b)
			return b
		},
		"section 1 is wrong about whether it is required": func(b []byte) []byte {
			b[headerSize+rowSize+4] = 0
			Reseal(b)
			return b
		},
		"the identity is not that of the contents": func(b []byte) []byte {
			b[32] ^= 1
			head := headerSize + rowSize*count
			clear(b[20:24])
			le.PutUint32(b[20:], crc32.Checksum(b[:head], castagnoli))
			return b
		},
	} {
		ix, err := Open(change(slices.Clone(whole)))
		if err == nil {
			err = ix.Verify()
		}
		checkDamage(t, err, want)
	}
}

// A section of a type that this version does not know is passed over, unless
// the file says that it is required.
func TestUnknownSection(t *testing.T) {
	for _, kind := range []sectionType{unusedSection, lastSection + 1} {
		testUnknownSection(t, kind)
	}
}

func testUnknownSection(t *testing.T, kind sectionType) {
	data := rewrite(t, sound(t), func(p *parts) {
		at := len(p.sections)
		if kind < lastSection {
			at = slices.IndexFunc(p.sections, func(s section) bool { return s.kind > kind })
		}
		p.sections = slices.Insert(p.sections, at, section{kind: kind, field: 500, data: []byte("news")})
	})
	if _, err := Open(data); !errors.Is(err, ErrVersion) {
		t.Errorf("a required section: %v", err)
	}
	row := headerSize
	for sectionType(le.Uint16(data[row:])) != kind {
		row += rowSize
	}
	le.PutUint32(data[row+4:], 0)
	Reseal(data)
	ix, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Verify(); err != nil {
		t.Error(err)
	}
	if n, err := ix.NewSearcher().Count(context.Background(), dText.Match("often"), Filter{}); n != 80 || err != nil {
		t.Error(n, err)
	}
}

// A search that skips finds these by itself.
func TestPeaksOfOtherWords(t *testing.T) {
	whole := sound(t)
	for want, test := range map[string]struct {
		query  Query
		change func(p *parts)
	}{
		`field "text": no peaks of word 1`: {dText.Match("often"), func(p *parts) { p.put(peaksSection, atText, peaksHeader+peaksRow+8, 2, 4) }},
		`field "text": no peaks of word 0`: {Any(dText.Match("common")), func(p *parts) {
			p.put(peaksSection, atText, peaksHeader+8, 1, 4)
			p.put(peaksSection, atText, peaksHeader+peaksRow+8, 2, 4)
		}},
		`field "text": 1 peaks of word 0, which is in 99 documents`: {dText.MatchAll("common"), func(p *parts) {
			p.put(peaksSection, atText, peaksHeader+peaksRow, 1, 8)
		}},
		"the documents of a word are not where its peaks say": {dText.MatchAll("common"), func(p *parts) { // its last block ends at 97
			p.put(peaksSection, atText, peaksHeader+2*peaksRow+4, 97, 4)
		}},
	} {
		ix, err := Open(rewrite(t, whole, test.change))
		if err != nil {
			t.Fatal(err)
		}
		ix.skipFrom = 0
		_, err = ix.Search(context.Background(), Request{Query: test.query, Limit: 100})
		checkDamage(t, err, want)
		checkDamage(t, ix.Verify(), `field "text": peaks are not those of the words`)
	}
}

// Open looks at the outline only, so these come out when the word is read.
func TestDamagedWord(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	fd := ix.fields[atText]
	var e entry
	if ok, err := fd.words.find(&e, []byte("often")); !ok || err != nil {
		t.Fatal(ok, err)
	}
	var set goaring.Bitmap
	if _, err := fd.words.open(&e, &set); err != nil || set.Count() != 80 {
		t.Fatal(set.Count(), err)
	}
	e.record = append(slices.Clone(e.record), 0)
	_, err = fd.words.open(&e, &set)
	checkDamage(t, err, "documents of word 1: 1 bytes too many")

	ix, err = Open(rewrite(t, sound(t), func(p *parts) { p.put(wordsSection, atTag, wordsHeader+2*wordsRow, 1, 1) }))
	if err != nil {
		t.Fatal(err)
	}
	lookup := expr.Node{Op: expr.Lookup, Factor: 1, Field: dTag, Values: map[string]float64{"b": 1}}
	_, err = ix.Search(context.Background(), Request{Rank: signal(lookup)})
	checkDamage(t, err, `field "tag": word 0`)
}

func TestUvarint(t *testing.T) {
	for in, want := range map[string]struct {
		v uint64
		n int
	}{
		"": {0, 0}, "\x00": {0, 1}, "\x7f\x01": {127, 1}, "\x80\x01": {128, 2}, "\x80": {0, 0}, // cut short
		"\x80\x00": {0, 0}, "\xff\x80\x00": {0, 0}, // longer than they need be
		"\xff\xff\xff\xff\xff\xff\xff\xff\xff\x01": {math.MaxUint64, 10}, "\xff\xff\xff\xff\xff\xff\xff\xff\xff\x02": {0, 0},
	} {
		if v, n := uvarint([]byte(in)); v != want.v || n != want.n {
			t.Errorf("%x is %d of %d bytes, want %+v", in, v, n, want)
		}
	}
}

func TestJoinDamaged(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Join([]byte("not an index")); err != ErrFormat {
		t.Error(err)
	}
}

// Each way of counting values finds damage that the search did not come upon.
func TestDamagedTally(t *testing.T) {
	word := func(p *parts) { p.put(wordsSection, atTag, wordsHeader+2*wordsRow, 1, 1) }
	some := Request{Filter: dNum.From(10), Tally: []Tally{dTag.Tally(0)}}
	for name, test := range map[string]struct {
		want   string
		change func(p *parts)
		r      Request
		cost   uint64
	}{
		"a value's name":  {"word 0", word, some, math.MaxUint32},
		"every document":  {"word 0", word, Request{Tally: some.Tally}, 0},
		"a value's set":   {"documents of word 0", func(p *parts) { p.put(matchesSection, atTag, 0, 0, 1) }, some, 0},
		"a value too far": {"word 9 of 2", func(p *parts) { p.editColumn(t, atTags, func(c *columnParts) { c.give(9) }) }, Request{Tally: []Tally{dTags.Tally(0)}, Filter: some.Filter}, math.MaxUint32},
	} {
		ix, err := Open(rewrite(t, sound(t), test.change))
		if err != nil {
			t.Fatal(name, err)
		}
		ix.setCost = test.cost
		_, err = ix.Search(context.Background(), test.r)
		if !errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %s", name, err, test.want)
		}
	}
}

func TestDamagedPositions(t *testing.T) {
	text := Text("text", whitespace.Analyzer).WithPositions()
	b, err := NewBuilder(text)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 300 {
		value := "a b a" // so "a" is at 0 and 2, and "b" at 1
		if i == 299 {
			value += " c c"
		}
		if err := b.Add(text.Value(value)); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	const jumps = 16 // the bytes of each word's two
	for name, test := range map[string]struct {
		phrase       string
		change       func(p *parts)
		search, open string // what each says; a search that says nothing cannot know
		verify       string
	}{
		"nothing wrong":        {"a b", func(*parts) {}, "", "", ""},
		"a jump out of place":  {"c a", func(p *parts) { p.put(positionsSection, 0, 8, 1e6, 8) }, "positions of word 0 are cut short", "", "a jump in the positions of word 0"},
		"a jump somewhere":     {"a b", func(p *parts) { p.put(positionsSection, 0, 0, jumps, 8) }, "", "", "a jump in the positions of word 0"},
		"a jump near the end":  {"a b", func(p *parts) { p.put(positionsSection, 0, 8, jumps+599, 8) }, "", "", "a jump in the positions of word 0"},
		"two at one place":     {"a b", func(p *parts) { p.put(positionsSection, 0, jumps+1, 0, 1) }, "positions of word 0", "", "positions of word 0"},
		"fewer than there are": {"a b", func(p *parts) { p.put(matchesSection, 0, 0, 0, 1) }, "documents of word 0", "", "documents of word 0"},
		"no section":           {"a b", func(p *parts) { p.drop(positionsSection, 0) }, "", `field "text" has the wrong sections`, ""},
		"a section cut short":  {"a b", func(p *parts) { p.cut(positionsSection, 0, 100) }, "", "words do not end where they should", ""},
		"places in one document": {"c", func(p *parts) {
			at := len(p.find(positionsSection, 0).data) - 1
			p.put(positionsSection, 0, at, 0, 1)
		}, "", "", "positions of word 2"},
	} {
		check := func(did string, err error, want string) {
			if want == "" && err != nil || want != "" && (!errors.Is(err, ErrDamaged) || !strings.Contains(err.Error(), want)) {
				t.Errorf("%s: %s: %v, want %q", name, did, err, want)
			}
		}
		ix, err := Open(rewrite(t, out.Bytes(), test.change))
		check("open", err, test.open)
		if err != nil {
			continue
		}
		_, err = ix.Search(context.Background(), Request{Query: text.Phrase(test.phrase)})
		check("search", err, test.search)
		check("verify", ix.Verify(), test.verify)
	}

	// A file whose parts agree cannot have these.
	var set goaring.Bitmap
	if err := set.UnmarshalBinary(appendDocs(t, nil, upTo(300))); err != nil {
		t.Fatal(err)
	}
	var r placeReader
	for _, size := range []int{8, 16, jumps + 5} {
		r.reset(list{set: &set, df: 300, places: make([]byte, size)})
		checkDamage(t, r.find(100), "positions of word 0 are cut short")
	}
	r.reset(list{set: &set, df: 300, places: make([]byte, 8)})
	checkDamage(t, r.find(290), "positions of word 0 are cut short")
	for places, want := range map[string]string{"\x01\x01": "", "\x01\x01\x01": "positions of word 0: 1 bytes too many", "\x01": "positions of word 0"} {
		r.reset(list{count: 2, df: 1, places: []byte(places)})
		_, err := r.verify(nil)
		if fmt.Sprint(err) != "goardex: damaged index: "+want && (want != "" || err != nil) {
			t.Errorf("%x: %v, want %q", places, err, want)
		}
	}
}

func TestDamagedWords(t *testing.T) {
	text := Text("text", whitespace.Analyzer).WithPositions()
	b, err := NewBuilder(text)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"a b a", "a b", "c"} {
		if err := b.Add(text.Value(value)); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	good := opened(t, out.Bytes())
	read := func(w *Words) error {
		p, err := w.Find("a")
		for err == nil && p.Next() {
			_, err = p.Positions()
		}
		return err
	}
	for name, test := range map[string]struct {
		change func(p *parts)
		use    func(w *Words) error
		want   string
	}{
		"a word": {
			func(p *parts) { p.put(wordsSection, 0, wordsHeader+2*wordsRow, 1, 1) },
			read, "word 0",
		},
		"its documents": {
			func(p *parts) { p.put(matchesSection, 0, 0, 3, 1) },
			read, "counts of word 0",
		},
		"its positions": {
			func(p *parts) { p.put(positionsSection, 0, 1, 0, 1) },
			read, "positions of word 0",
		},
		"positions that are passed over": {
			func(p *parts) { p.put(positionsSection, 0, 1, 0x8080, 2) },
			func(w *Words) error {
				p, err := w.Find("a")
				if err != nil || !p.Next() || !p.Next() || !p.Next() || !p.Next() {
					t.Fatal("two documents of each file have it", err)
				}
				_, err = p.Positions()
				return err
			},
			"positions of word 0 are cut short",
		},
		"documents to count": {
			func(p *parts) { p.put(matchesSection, 0, 0, 3, 1) },
			func(w *Words) error {
				_, err := w.Counts("a")
				return err
			},
			"counts of word 0",
		},
	} {
		// The deleted document makes Counts look at each word's documents.
		ix := composed(t, []*goaring.Bitmap{nil, goaring.Of(2)}, good, opened(t, rewrite(t, out.Bytes(), test.change)))
		w, err := text.Words(ix)
		if err != nil {
			t.Fatal(err)
		}
		if err := test.use(w); !errors.Is(err, ErrDamaged) || !strings.HasSuffix(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}
