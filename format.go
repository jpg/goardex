// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"math/bits"
	"unsafe"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/inside"
)

// FORMAT.md says what these are for.
const (
	magic         = "goardex\x00"
	formatVersion = 1 // Open reads version 0 too, which differs in nothing else
	headerSize    = 64
	rowSize       = 32
	sectionAlign  = 64
	noField       = math.MaxUint16
	required      = 1

	wordsPerBlock  = 16
	wordsHeader    = 24
	wordsRow       = 24
	lengthsHeader  = 8
	columnHeader   = 32
	vectorsHeader  = 64
	storedHeader   = 8
	maxWord        = inside.MostWord
	maxFields      = math.MaxUint16
	keepsPositions = 1
)

type sectionType uint16

const (
	fieldsSection sectionType = iota + 1
	wordsSection
	matchesSection
	lengthsSection
	positionsSection
	columnSection
	vectorsSection
	storedSection
	unusedSection // it was kept for something that never came
	peaksSection
	partsSection
	lastSection = partsSection
)

// known reports whether this version of Goardex has a use for a section.
func (t sectionType) known() bool {
	return t >= fieldsSection && t <= lastSection && t != unusedSection
}

// optional reports whether a search gives the same results without a section.
func (t sectionType) optional() bool { return t == peaksSection || t == partsSection }

// sections are what a field of each kind has.
func (k kind) sections() []sectionType {
	switch k {
	case keyKind:
		return []sectionType{wordsSection, columnSection}
	case textKind:
		return []sectionType{wordsSection, matchesSection, lengthsSection}
	case keywordKind:
		return []sectionType{wordsSection, matchesSection, columnSection}
	case int64Kind, float64Kind, timeKind, boolKind, pointKind:
		return []sectionType{columnSection}
	case vectorKind:
		return []sectionType{vectorsSection}
	case storedKind:
		return []sectionType{storedSection}
	}
	return nil
}

// placesEach is how many documents of a word have one place to jump to.
const placesEach = 128

var (
	le         = binary.LittleEndian
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

var littleEndian = func() bool {
	x := uint16(1)
	return *(*byte)(unsafe.Pointer(&x)) == 1
}()

func damaged(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDamaged, fmt.Sprintf(format, args...))
}

// array holds unsigned integers of w bytes each. Width 0 means that all are 0.
type array struct {
	b []byte
	w uint8
}

func (a array) at(i int) uint64 {
	switch a.w {
	case 1:
		return uint64(a.b[i])
	case 2:
		return uint64(le.Uint16(a.b[2*i:]))
	case 4:
		return uint64(le.Uint32(a.b[4*i:]))
	case 8:
		return le.Uint64(a.b[8*i:])
	}
	return 0
}

// width is the smallest that holds v.
func width(v uint64) uint8 {
	switch n := bits.Len64(v); {
	case n == 0:
		return 0
	case n <= 8:
		return 1
	case n <= 16:
		return 2
	case n <= 32:
		return 4
	}
	return 8
}

// offsetWidth is that of offsets up to top.
func offsetWidth(top uint64) uint8 { return max(4, width(top)) }

func appendInt(b []byte, v uint64, w uint8) []byte {
	switch w {
	case 1:
		return append(b, byte(v))
	case 2:
		return le.AppendUint16(b, uint16(v))
	case 4:
		return le.AppendUint32(b, uint32(v))
	case 8:
		return le.AppendUint64(b, v)
	}
	return b
}

// takeArray cuts n integers of width w from the front of b.
func takeArray(b []byte, n uint64, w uint8) (a array, rest []byte, ok bool) {
	hi, size := bits.Mul64(n, uint64(w))
	if hi != 0 || size > uint64(len(b)) {
		return array{}, nil, false
	}
	return array{b[:size:size], w}, b[size:], true
}

// uvarint reads a number in its shortest form. It returns a length of 0 if
// there is none.
func uvarint(b []byte) (uint64, int) {
	if len(b) > 0 && b[0] < 0x80 {
		return uint64(b[0]), 1
	}
	v, n := binary.Uvarint(b)
	if n <= 0 || b[n-1] == 0 {
		return 0, 0
	}
	return v, n
}

func alignUp(n, to int) int { return (n + to - 1) / to * to }

func appendZeros(b []byte, align int) []byte {
	return append(b, make([]byte, alignUp(len(b), align)-len(b))...)
}

// openPresent reads the documents that have a field, which docs counts. It
// returns nil if all n do.
func openPresent(b []byte, docs, n uint32) (*goaring.Bitmap, error) {
	if docs == n {
		if len(b) != 0 {
			return nil, damaged("%d bytes too many", len(b))
		}
		return nil, nil
	}
	if docs > n {
		return nil, damaged("%d documents of %d", docs, n)
	}
	set, err := goaring.Open(b)
	if err != nil {
		return nil, damaged("documents with the field: %v", err)
	}
	if err := checkSet(set, docs, n); err != nil {
		return nil, err
	}
	return set, nil
}

func checkSet(set *goaring.Bitmap, count, n uint32) error {
	if set.Count() != uint64(count) {
		return damaged("a set of %d documents, not %d", set.Count(), count)
	}
	if top, ok := set.Max(); ok && top >= n {
		return damaged("document %d of %d", top, n)
	}
	return nil
}
