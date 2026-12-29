// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"maps"
	"math"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
)

// FORMAT.md says what these are for.
const (
	magic         = "goarbell"
	formatVersion = 1 // Open reads version 0 too, which differs in nothing else
	headerSize    = 64
	rowSize       = 32
	sectionAlign  = 64
	noField       = 65535
	required      = 1
	boundsSize    = 16 // of bounds, and of an area
)

type sectionType uint16

// Another type can come after these. Open passes over a section of a type that it does not
// know, unless the section is required.
const (
	fieldsSection sectionType = iota + 1
	wishesSection
	layersSection
)

var sectionTypes = []sectionType{fieldsSection, wishesSection, layersSection}

var (
	le         = binary.LittleEndian
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

func damaged(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrDamaged, fmt.Sprintf(format, args...))
}

func alignUp(n, to int) int { return (n + to - 1) / to * to }

// headerSum is the checksum of the header and section table, without itself.
func headerSum(head []byte) uint32 {
	sum := crc32.Update(0, castagnoli, head[:20])
	sum = crc32.Update(sum, castagnoli, make([]byte, 4))
	return crc32.Update(sum, castagnoli, head[24:])
}

// encode returns the file for x.
func (x *Index) encode() []byte {
	table := headerSize + len(sectionTypes)*rowSize
	data := make([]byte, table)
	copy(data, magic)
	le.PutUint32(data[8:], formatVersion)
	le.PutUint32(data[12:], uint32(len(sectionTypes)))
	le.PutUint32(data[16:], x.End())
	for i, t := range sectionTypes {
		data = append(data, make([]byte, alignUp(len(data), sectionAlign)-len(data))...)
		start := len(data)
		switch t {
		case fieldsSection:
			data = x.appendFields(data)
		case wishesSection:
			data = appendSet(data, x.ids)
			for _, key := range x.keys {
				data = appendString(data, key)
			}
		case layersSection:
			data = x.appendLayers(data)
		}
		row := data[headerSize+i*rowSize:]
		le.PutUint16(row, uint16(t))
		le.PutUint16(row[2:], noField)
		le.PutUint32(row[4:], required)
		le.PutUint64(row[8:], uint64(start))
		le.PutUint64(row[16:], uint64(len(data)-start))
		le.PutUint32(row[24:], crc32.Checksum(data[start:], castagnoli))
	}
	le.PutUint64(data[24:], uint64(len(data)))
	le.PutUint32(data[20:], headerSum(data[:table]))
	return data
}

func appendString(b []byte, s string) []byte {
	return append(binary.AppendUvarint(b, uint64(len(s))), s...)
}

func appendSet(b []byte, set *goaring.Bitmap) []byte {
	b, _ = set.AppendBinary(b) // which never fails
	return b
}

func (x *Index) appendFields(b []byte) []byte {
	b = binary.AppendUvarint(b, uint64(len(x.fields)))
	for _, f := range x.fields {
		b = append(appendString(b, f.name), byte(f.kind))
		if f.kind == inside.Text {
			b = binary.AppendUvarint(appendString(b, f.analyzer), uint64(f.analyzerVersion))
		}
	}
	return b
}

func (x *Index) appendLayers(b []byte) []byte {
	b = binary.AppendUvarint(b, uint64(len(x.layers)))
	for _, l := range x.layers {
		slots := l.slots()
		b = binary.AppendUvarint(b, uint64(l.nth))
		b = binary.AppendUvarint(b, uint64(len(slots)))
		for _, s := range slots {
			b = append(binary.AppendUvarint(b, uint64(s.field)), s.code())
		}
		b = appendSet(b, l.asks)
		for i, s := range slots {
			b = appendPart(b, s, l.parts[i])
		}
	}
	return b
}

func appendPart(b []byte, s slot, p part) []byte {
	if s.op == inside.In {
		b = binary.AppendUvarint(b, uint64(len(p.values)))
		for _, v := range slices.Sorted(maps.Keys(p.values)) {
			b = appendSet(appendString(b, v), p.values[v])
		}
	}
	for _, r := range p.bounds {
		b = le.AppendUint64(le.AppendUint64(b, uint64(r.low)), uint64(r.high))
	}
	for _, w := range p.phrases {
		b = binary.AppendUvarint(b, uint64(w.near))
		b = binary.AppendUvarint(b, uint64(len(w.texts)))
		for i, text := range w.texts {
			b = appendString(binary.AppendUvarint(b, uint64(w.order[i].Gap)), text)
		}
	}
	for _, a := range p.areas {
		if a.Circle {
			b = le.AppendUint64(b, a.Center.Pack())
			b = le.AppendUint64(b, math.Float64bits(a.Within))
		} else {
			b = le.AppendUint64(b, globe.Place{Lat: a.South, Lon: a.West}.Pack())
			b = le.AppendUint64(b, globe.Place{Lat: a.North, Lon: a.East}.Pack())
		}
	}
	return b
}
