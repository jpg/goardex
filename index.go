// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"sync"
	"unicode/utf8"

	"github.com/jpg/goaring"
)

// Index is an open index. It has nothing to close.
type Index struct {
	n         uint32
	identity  [16]byte
	list      []byte // the Fields section
	fields    []*fieldData
	byName    map[string]*fieldData
	key       *fieldData
	files     []file
	all       *goaring.Bitmap
	searchers sync.Pool

	// An index of several files has segments. Each is an Index too, that knows of
	// the whole. Every other index is its own whole.
	segments []*Index
	whole    *Index
	first    uint32          // the number of its first document in the whole
	end      uint32          // the number after the last one of the whole
	docs     uint32          // documents in the whole that are not deleted
	dead     *goaring.Bitmap // the deleted ones, or nil if there are none
	live     *goaring.Bitmap // the others: the same Bitmap as all if none are deleted

	skipFrom uint64 // see leastToSkip; tests change it
	setCost  uint64 // tests change it
}

// file is what Verify needs of one of the build's files.
type file struct {
	data     []byte
	sections []section
}

// fieldData is one field of an open index.
type fieldData struct {
	name     string
	kind     kind
	analyzer string
	version  uint32
	dims     int
	places   bool // whether it keeps positions

	here    bool // whether its sections are in a file that is open
	present *goaring.Bitmap
	docs    uint32
	words   *words
	lengths array
	column  *column
	several bool       // whether a document that is not deleted has several values
	peaks   *peaks     // nil if the file has none
	parts   *partIndex // the same
	average float64    // text: words in the average document of the whole
	vectors *vectors
	stored  *stored
}

// Open reads an index from data, which must not change while the Index, or
// anything read from it, is in use. It checks the outline of the file. A search
// checks the parts that it reads, and [Index.Verify] checks everything.
func Open(data []byte) (*Index, error) {
	if len(data) < headerSize || string(data[:len(magic)]) != magic {
		return nil, ErrFormat
	}
	if v := le.Uint32(data[8:]); v > formatVersion {
		return nil, fmt.Errorf("%w: format %d", ErrVersion, v)
	}
	if size := le.Uint64(data[24:]); size != uint64(len(data)) {
		return nil, damaged("%d bytes of %d", len(data), size)
	}
	count := uint64(le.Uint32(data[12:]))
	headSize := headerSize + rowSize*count
	if headSize > uint64(len(data)) {
		return nil, damaged("%d sections", count)
	}
	crc := crc32.Checksum(data[:20], castagnoli)
	crc = crc32.Update(crc, castagnoli, []byte{0, 0, 0, 0})
	if crc32.Update(crc, castagnoli, data[24:headSize]) != le.Uint32(data[20:]) {
		return nil, damaged("wrong checksum of the header")
	}
	ix := &Index{n: le.Uint32(data[16:]), identity: [16]byte(data[32:]), byName: map[string]*fieldData{}, skipFrom: leastToSkip, setCost: setCost}
	ix.all = goaring.FromRange(0, uint64(ix.n))
	ix.alone()

	f := file{data: data}
	at := alignUp(int(headSize), sectionAlign)
	for i := range int(count) {
		row := data[headerSize+rowSize*i:]
		s := section{
			kind:  sectionType(le.Uint16(row)),
			field: le.Uint16(row[2:]),
			crc:   le.Uint32(row[24:]),
			size:  le.Uint64(row[16:]),
		}
		if i > 0 {
			before := f.sections[i-1]
			if cmp.Or(cmp.Compare(before.kind, s.kind), cmp.Compare(before.field, s.field)) >= 0 {
				return nil, damaged("section %d is out of order", i)
			}
			at = alignUp(at+len(before.data), sectionAlign)
		}
		if start := le.Uint64(row[8:]); start != uint64(at) || at > len(data) || s.size > uint64(len(data)-at) {
			return nil, damaged("section %d is out of place", i)
		}
		end := at + int(s.size)
		s.data = data[at:end:end]
		f.sections = append(f.sections, s)
		if s.kind == 0 {
			return nil, damaged("section %d has no type", i)
		}
		if !s.kind.known() && le.Uint32(row[4:])&required != 0 {
			return nil, fmt.Errorf("%w: section type %d", ErrVersion, s.kind)
		}
	}
	if count == 0 || at+len(f.sections[count-1].data) != len(data) {
		return nil, damaged("the last section does not end the file")
	}
	ix.files = []file{f}
	if f.sections[0].kind != fieldsSection || f.sections[0].field != noField {
		return nil, damaged("no list of fields")
	}
	ix.list = f.sections[0].data
	if err := ix.openFields(ix.list); err != nil {
		return nil, err
	}

	byField := make([]map[sectionType][]byte, len(ix.fields))
	for _, s := range f.sections[1:] {
		if !s.kind.known() {
			continue
		}
		if int(s.field) >= len(ix.fields) {
			return nil, damaged("a section of type %d for field %d", s.kind, s.field)
		}
		if byField[s.field] == nil {
			byField[s.field] = map[sectionType][]byte{}
		}
		byField[s.field][s.kind] = s.data
	}
	for i, sections := range byField {
		if sections == nil {
			continue
		}
		fd := ix.fields[i]
		want := fd.kind.sections()
		if fd.places {
			want = append(want, positionsSection)
		}
		for t := range sections {
			if t.optional() && fd.kind == textKind {
				want = append(want, t)
			}
		}
		ok := len(sections) == len(want)
		for _, t := range want {
			_, has := sections[t]
			ok = ok && has
		}
		if !ok {
			return nil, damaged("field %q has the wrong sections", fd.name)
		}
		if err := fd.open(sections, ix.n); err != nil {
			return nil, fieldError(fd, err)
		}
	}
	return ix, nil
}

func fieldError(fd *fieldData, err error) error { return fmt.Errorf("field %q: %w", fd.name, err) }

func (ix *Index) openFields(b []byte) error {
	short := damaged("the list of fields is cut short")
	take := func(n int) []byte {
		if n > len(b) {
			return nil
		}
		out := b[:n]
		b = b[n:]
		return out
	}
	name := func() (string, error) {
		size := take(1)
		if size == nil {
			return "", short
		}
		s := take(int(size[0]))
		if s == nil {
			return "", short
		}
		if !validName(string(s)) || !utf8.Valid(s) {
			return "", damaged("name %q", s)
		}
		return string(s), nil
	}
	head := take(2)
	if head == nil {
		return short
	}
	for range le.Uint16(head) {
		start := take(2)
		if start == nil {
			return short
		}
		fd := &fieldData{kind: kind(start[0])}
		fd.places = fd.kind == textKind && start[1] == keepsPositions
		if fd.kind.sections() == nil || start[1] != 0 && !fd.places {
			return fmt.Errorf("%w: field type %d, options %d", ErrVersion, start[0], start[1])
		}
		var err error
		if fd.name, err = name(); err != nil {
			return err
		}
		switch fd.kind {
		case textKind:
			if fd.analyzer, err = name(); err != nil {
				return err
			}
			v := take(4)
			if v == nil {
				return short
			}
			fd.version = le.Uint32(v)
		case vectorKind:
			d := take(4)
			if d == nil {
				return short
			}
			dims := le.Uint32(d)
			if dims < 1 || dims > math.MaxUint16 {
				return damaged("field %q has %d dimensions", fd.name, dims)
			}
			fd.dims = int(dims)
		case keyKind:
			if ix.key != nil {
				return damaged("two keys")
			}
			ix.key = fd
		}
		if ix.byName[fd.name] != nil {
			return damaged("two fields are called %q", fd.name)
		}
		ix.byName[fd.name] = fd
		ix.fields = append(ix.fields, fd)
	}
	if len(b) != 0 {
		return damaged("%d bytes after the list of fields", len(b))
	}
	return nil
}

// open reads the outline of a field's sections.
func (fd *fieldData) open(sections map[sectionType][]byte, n uint32) (err error) {
	fd.here = true
	if data, ok := sections[wordsSection]; ok {
		if fd.words, err = openWords(data, sections[matchesSection], sections[positionsSection], fd.kind, n); err != nil {
			return err
		}
	}
	switch fd.kind {
	case textKind:
		data := sections[lengthsSection]
		if len(data) < lengthsHeader || data[4] > 4 || data[4] == 3 {
			return damaged("lengths")
		}
		var rest []byte
		var ok bool
		if fd.lengths, rest, ok = takeArray(data[lengthsHeader:], uint64(n), data[4]); !ok {
			return damaged("lengths are cut short")
		}
		if data[4] == 0 && fd.words.n > 0 {
			// Or a small file could claim billions of documents, and a search takes memory for each.
			return damaged("the lengths of texts with words are 0")
		}
		fd.docs, fd.average = fd.words.docs, fd.words.average()
		if fd.present, err = openPresent(rest, fd.docs, n); err != nil {
			return err
		}
		if data, ok := sections[peaksSection]; ok {
			if fd.peaks, err = openPeaks(data, fd.words.n); err != nil {
				return err
			}
		}
		if data, ok := sections[partsSection]; ok {
			fd.parts, err = openParts(data, fd.words.blocks())
		}
	case vectorKind:
		fd.vectors, err = openVectors(sections[vectorsSection], fd.dims, n)
		if err == nil {
			fd.docs, fd.present = fd.vectors.n, fd.vectors.present
		}
	case storedKind:
		fd.stored, fd.docs, fd.present, err = openStored(sections[storedSection], n)
	default:
		if fd.column, err = openColumn(sections[columnSection], fd.kind, n); err != nil {
			return err
		}
		fd.docs, fd.present, fd.several = fd.column.docs, fd.column.present, fd.column.offsets.w != 0
		if fd.words != nil {
			fd.column.words = fd.words.n
			if fd.docs != fd.words.docs {
				return damaged("%d documents, or %d", fd.docs, fd.words.docs)
			}
		}
	}
	return err
}

// Join returns an Index with the fields of ix and those of the build's other
// file. It returns an error if the two are not from the same build.
func (ix *Index) Join(data []byte) (*Index, error) {
	if ix.segments != nil {
		return nil, errors.New("goardex: an index of several files cannot be joined to another")
	}
	other, err := Open(data)
	if err != nil {
		return nil, err
	}
	if other.n != ix.n || other.identity != ix.identity || !bytes.Equal(other.list, ix.list) {
		return nil, errors.New("goardex: the files are from different builds")
	}
	joined := &Index{
		n: ix.n, identity: ix.identity, list: ix.list, all: ix.all, skipFrom: ix.skipFrom, setCost: ix.setCost,
		byName: map[string]*fieldData{},
		files:  append(append([]file(nil), ix.files...), other.files...),
	}
	joined.alone()
	for i, fd := range ix.fields {
		if o := other.fields[i]; o.here {
			if fd.here {
				return nil, fmt.Errorf("goardex: both files have field %q", fd.name)
			}
			fd = o
		}
		joined.fields = append(joined.fields, fd)
		joined.byName[fd.name] = fd
		if fd.kind == keyKind {
			joined.key = fd
		}
	}
	return joined, nil
}

// same returns an error unless two declarations are of the same field.
func (s spec) same(other spec) error {
	if s.kind != other.kind || s.dims != other.dims {
		return ErrFieldType
	}
	if s.kind == textKind {
		if other.analyzer == nil || s.analyzer.Name() != other.analyzer.Name() ||
			s.analyzer.Version() != other.analyzer.Version() {
			return ErrAnalyzer
		}
	}
	return nil
}

// use finds a field of the index, and checks that it is as declared.
func (ix *Index) use(s spec) (*fieldData, error) {
	fd := ix.byName[s.name]
	var err error
	switch {
	case fd == nil:
		err = ErrField
	case fd.kind != s.kind:
		err = ErrFieldType
	case fd.dims != s.dims:
		err = fmt.Errorf("%w: %d dimensions, not %d", ErrFieldType, fd.dims, s.dims)
	case s.kind == textKind && s.analyzer == nil:
		err = ErrAnalyzer
	case s.kind == textKind && (fd.analyzer != s.analyzer.Name() || fd.version != s.analyzer.Version()):
		err = fmt.Errorf("%w: %s %d, not %s %d", ErrAnalyzer,
			fd.analyzer, fd.version, s.analyzer.Name(), s.analyzer.Version())
	case !fd.here:
		err = ErrOtherFile
	default:
		return fd, nil
	}
	return nil, fmt.Errorf("field %q: %w", s.name, err)
}

// Check returns an error unless the index has all of these fields, with the types,
// dimensions and analysers that are declared here. A search makes the same check, but only
// once it uses a field. Check does not look at [TextField.WithPositions]: see [Index.Fields].
func (ix *Index) Check(fields ...Field) error {
	fields, err := single(fields)
	if err != nil {
		return err
	}
	for _, f := range fields {
		if _, err := ix.use(f.spec()); err != nil {
			return err
		}
	}
	return nil
}

// Has reports whether [Index.Check] finds nothing wrong with this field.
func (ix *Index) Has(field Field) bool { return ix.Check(field) == nil }

// Len returns the number of documents.
func (ix *Index) Len() int { return int(ix.docs) }

// End returns the number after the last document's. A program that keeps its own
// data by document needs room for this many. It can be more than Len, because
// numbers whose documents were removed are not used again.
func (ix *Index) End() Doc { return Doc(ix.end) }

// Lookup returns the document with this key, or [ErrNoDocument].
func (ix *Index) Lookup(key string) (Doc, error) {
	if ix.key == nil {
		return 0, fmt.Errorf("a key: %w", ErrField)
	}
	if !ix.key.here {
		return 0, fieldError(ix.key, ErrOtherFile)
	}
	var e entry
	for _, s := range ix.parts() {
		ok, err := s.key.words.find(&e, []byte(key))
		if err != nil {
			return 0, fieldError(ix.key, err)
		}
		if ok && !s.deleted(e.doc) {
			return Doc(s.first + e.doc), nil
		}
	}
	return 0, ErrNoDocument
}
