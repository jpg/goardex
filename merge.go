// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"context"
	"encoding/binary"
	"hash/crc32"
	"io"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/internal/inside"
)

func init() {
	inside.FormatVersion = formatVersion
	inside.Identity = func(index any) [16]byte { return index.(*Index).identity }
	inside.Compose = func(files []any, dead []*goaring.Bitmap) (any, error) {
		all := make([]*Index, len(files))
		for i, f := range files {
			all[i] = f.(*Index)
		}
		return compose(all, dead)
	}
	inside.Declared = func(fields any) (any, error) {
		each, err := single(fields.([]Field))
		for i, f := range each {
			each[i] = declared(f.spec())
		}
		return each, err
	}
	inside.Whole = func(index any) bool {
		ix := index.(*Index)
		return ix.key != nil && !slices.ContainsFunc(ix.fields, func(fd *fieldData) bool { return !fd.here })
	}
	inside.Sound = func(index any) error { return index.(*Index).sound() }
	inside.Merge = func(ctx context.Context, w io.Writer, index any) error { return merge(ctx, w, index.(*Index)) }
}

// declared is a field that nobody can change.
type declared spec

func (d declared) Name() string { return d.name }
func (d declared) spec() spec   { return spec(d) }

// sound finds sections that are not what was written.
func (ix *Index) sound() error {
	for _, f := range ix.files {
		for i, s := range f.sections {
			if crc32.Checksum(s.data, castagnoli) != s.crc {
				return damaged("wrong checksum of section %d, type %d", i, s.kind)
			}
		}
	}
	return nil
}

// merge writes the documents of an index that are not deleted as one file. It needs no
// analyser and no original text. The file is the one that a Builder would write, if it
// were given the same documents in the same order, except perhaps for vectors: if only
// some of the files have them in 16 bits, those come from the rounded numbers. It never
// rounds a vector more than a file has it.
func merge(ctx context.Context, w io.Writer, ix *Index) error {
	files := ix.parts()
	numbers := make([][]uint32, len(files)) // of each file's documents in the new one
	n := uint32(0)
	for i, s := range files {
		numbers[i] = make([]uint32, s.n)
		for d := range s.live.All() {
			numbers[i][d] = n
			n++
		}
	}
	fields := make([]Field, len(ix.fields))
	for i, fd := range ix.fields {
		has := func(s *Index) bool { return s.fields[i].parts != nil }
		fields[i] = again{fd, slices.ContainsFunc(files, has)}
	}
	b, err := NewBuilder(fields...)
	if err != nil {
		return err
	}
	b.n = ix.docs
	for i, f := range b.fields {
		if f.kind == vectorKind {
			f.halves, f.compact = true, true
			for _, s := range files {
				v := s.fields[i].vectors
				f.halves = f.halves && (v.n == 0 || v.form == 1)
				f.compact = f.compact && v.n == 0
			}
			f.compact = f.compact && slices.ContainsFunc(files, func(s *Index) bool { return s.fields[i].vectors.form == 1 })
		}
		for j, s := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := f.merge(s, s.fields[i], numbers[j]); err != nil {
				return fieldError(s.fields[i], err)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = b.WriteTo(w)
	return err
}

// again declares a field as a file has it.
type again struct {
	fd    *fieldData
	parts bool // whether any of the files can look inside words quickly
}

func (a again) Name() string { return a.fd.name }

func (a again) spec() spec {
	fd := a.fd
	s := spec{name: fd.name, kind: fd.kind, dims: fd.dims, places: fd.places, parts: a.parts}
	if fd.kind == textKind {
		s.analyzer = named{fd.analyzer, fd.version}
	}
	return s
}

// named stands for an analyser of which only the name is known.
type named struct {
	name    string
	version uint32
}

func (n named) Name() string    { return n.name }
func (n named) Version() uint32 { return n.version }

// Analyze is never called, since a merge adds words and not texts.
func (n named) Analyze(dst []analysis.Token, _ []byte) []analysis.Token { return dst }

// merge adds a field of a file's documents, given their new numbers.
func (f *fieldBuilder) merge(ix *Index, fd *fieldData, numbers []uint32) error {
	for d := range ix.live.All() {
		if fd.present == nil || fd.present.Contains(d) {
			f.present = append(f.present, numbers[d])
		}
	}
	if fd.kind == textKind {
		for d := range ix.live.All() {
			f.lengths = append(f.lengths, uint32(fd.lengths.at(int(d))))
		}
		return f.mergeWords(ix, fd, numbers)
	}
	if fd.column != nil {
		if err := fd.column.ready(); err != nil {
			return err
		}
	}
	var words []string
	if fd.words != nil {
		err := fd.words.inOrder(func(e *entry) error {
			words = append(words, string(e.word))
			return nil
		})
		if err != nil {
			return err
		}
	}
	for d := range ix.live.All() {
		value, before := uint64(0), len(f.values)
		switch fd.kind {
		case vectorKind:
			if i, ok := fd.vectors.index(d); ok && f.halves {
				lo := i * f.dims
				f.half = append(f.half, fd.vectors.half[lo:lo+f.dims]...)
				f.scales = append(f.scales, fd.vectors.scales[i])
			} else if ok {
				f.vectors = append(f.vectors, fd.vectors.read(i)...)
			}
		case storedKind:
			f.bytes = append(f.bytes, fd.stored.read(int(d))...)
			f.ends = append(f.ends, uint64(len(f.bytes)))
		default:
			for lo, hi := fd.column.find(d); lo < hi; lo++ {
				v := fd.column.values.at(lo)
				if words == nil {
					f.numbers = append(f.numbers, fd.column.number(v))
					continue
				}
				if len(f.values) > before && v <= value {
					return damaged("the values of document %d are out of order", d)
				}
				value = v
				if f.lists.full(1, 0, len(words[v])) {
					return errFull
				}
				id := f.id([]byte(words[v]))
				f.values = append(f.values, id)
				f.lists.put(id, numbers[d], 1, nil)
			}
			f.ends = append(f.ends, uint64(max(len(f.numbers), len(f.values))))
		}
	}
	return nil
}

// mergeWords adds the words of a text field, one after another.
func (f *fieldBuilder) mergeWords(ix *Index, fd *fieldData, numbers []uint32) error {
	var set goaring.Bitmap
	var where placeReader
	var places []uint32
	var record []byte
	return fd.words.inOrder(func(e *entry) error {
		l := list{doc: e.doc, count: e.count, df: e.df, number: e.number, places: e.places}
		if e.df > 1 {
			l.set = &set
			var err error
			if l.counts, err = fd.words.open(e, l.set); err != nil {
				return err
			}
		}
		where.reset(l)
		id, known := f.lists.find(e.word, hashWord(e.word))
		put := func(d uint32, count uint32) error {
			record = record[:0]
			if fd.places {
				var err error
				if places, err = where.verify(places[:0]); err != nil {
					return err
				}
				last := uint32(0)
				for _, at := range places {
					record = binary.AppendUvarint(record, uint64(at-last))
					last = at
				}
			}
			if ix.deleted(d) {
				return nil
			}
			if f.lists.full(1, len(record), len(e.word)) {
				return errFull
			}
			if !known {
				id, known = f.id(e.word), true
			}
			f.lists.put(id, numbers[d], count, record)
			return nil
		}
		if l.set == nil {
			return put(e.doc, e.count)
		}
		i := 0
		for d := range l.set.All() {
			if err := put(d, uint32(l.counts.at(i))+1); err != nil {
				return err
			}
			i++
		}
		return nil
	})
}
