// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"context"
	"hash/crc32"
	"io"

	"github.com/jpg/goaring"
)

// Reseal puts a changed file's length, checksums and identity right, as far as
// its section table can be followed.
func Reseal(data []byte) {
	if len(data) < headerSize {
		return
	}
	le.PutUint64(data[24:], uint64(len(data)))
	count := uint64(le.Uint32(data[12:]))
	head := headerSize + rowSize*count
	if head > uint64(len(data)) {
		return
	}
	var sections []section
	for i := range int(count) {
		row := data[headerSize+rowSize*i:]
		at, size := le.Uint64(row[8:]), le.Uint64(row[16:])
		if at > uint64(len(data)) || size > uint64(len(data))-at {
			continue
		}
		s := newSection(sectionType(le.Uint16(row)), le.Uint16(row[2:]), data[at:at+size])
		le.PutUint32(row[24:], s.crc)
		sections = append(sections, s)
	}
	id := identify(le.Uint32(data[16:]), sections)
	if le.Uint32(data[8:]) == 0 {
		id = identifyOld(sections)
	}
	copy(data[32:], id[:])
	clear(data[20:24])
	le.PutUint32(data[20:], crc32.Checksum(data[:head], castagnoli))
}

// SkipFrom sets the least matches for which a search of ix skips. With 0 it does
// whenever that is possible, and with the largest number never.
func SkipFrom(ix *Index, n uint64) {
	for _, s := range ix.parts() {
		s.skipFrom = n
	}
}

// SetCost makes a search of ix count values by their sets if n is 0, and by looking at
// each document if it is the largest 32-bit number.
func SetCost(ix *Index, n uint32) {
	for _, s := range ix.parts() {
		s.setCost = uint64(n)
	}
}

// Skips returns how many searches s has answered by skipping.
func Skips(s *Searcher) (n int) {
	for _, p := range s.parts {
		if p.skip != nil {
			n += p.skip.searches
		}
	}
	return n
}

// PeaksOf returns the place and size of a file's first Peaks section.
func PeaksOf(data []byte) (at, size int) {
	for i := range int(le.Uint32(data[12:])) {
		row := data[headerSize+rowSize*i:]
		if sectionType(le.Uint16(row)) == peaksSection {
			return int(le.Uint64(row[8:])), int(le.Uint64(row[16:]))
		}
	}
	return 0, 0
}

// WithoutPeaks writes a file again without its Peaks sections.
func WithoutPeaks(data []byte) []byte {
	ix, err := Open(data)
	if err != nil {
		panic(err)
	}
	var sections []section
	for _, s := range ix.files[0].sections {
		if s.kind != peaksSection {
			sections = append(sections, newSection(s.kind, s.field, s.data))
		}
	}
	var out bytes.Buffer
	if _, err := writeFile(&out, ix.n, identify(ix.n, sections), sections); err != nil {
		panic(err)
	}
	return out.Bytes()
}

// PeakHolds reports whether a word's score is below what its peak allows.
func PeakHolds(count, length uint64, average, scale float64) bool {
	one, f := defaultBM25.factors(1, average), defaultBM25.factors(scale, average)
	return f.score(count, length) <= scale*float64(one.peak(count, length)+1)/peakTop
}

// Compose makes one index of several files, without their documents in dead.
func Compose(files []*Index, dead []*goaring.Bitmap) (*Index, error) { return compose(files, dead) }

// Merge writes an index as one file.
func Merge(w io.Writer, ix *Index) error { return merge(context.Background(), w, ix) }
