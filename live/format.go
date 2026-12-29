// SPDX-License-Identifier: Apache-2.0

package live

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/inside"
)

// FORMAT.md in the module's root describes the folder and the generation's file.

const (
	magic         = "goarlive"
	headerSize    = 64
	rowSize       = 40
	generationEnd = ".live"
	segmentEnd    = ".goardex"
	unfinishedEnd = ".new" // a file that does not have its name yet
	lockName      = "lock"
)

var (
	le         = binary.LittleEndian
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
)

func generationName(number uint64) string { return fmt.Sprintf("%020d%s", number, generationEnd) }

func generationNumber(name string) (uint64, bool) {
	digits, ok := strings.CutSuffix(name, generationEnd)
	if !ok || len(digits) != 20 {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	return n, err == nil
}

// ours reports whether a file can be one that a Writer made, so that it may remove it.
func ours(name string) bool {
	name = strings.TrimSuffix(name, unfinishedEnd)
	if _, ok := generationNumber(name); ok {
		return true
	}
	digits, ok := strings.CutSuffix(name, segmentEnd)
	b, err := hex.DecodeString(digits)
	return ok && err == nil && len(b) == 16 && digits == strings.ToLower(digits)
}

// row is what a generation says of one segment.
type row struct {
	identity [16]byte
	size     uint64
	docs     uint32
	dead     *goaring.Bitmap
}

func (r *row) name() string { return fmt.Sprintf("%x%s", r.identity, segmentEnd) }

func (g *generation) encode() (out []byte, err error) {
	out = make([]byte, headerSize+rowSize*len(g.segments))
	copy(out, magic)
	le.PutUint32(out[8:], inside.FormatVersion)
	le.PutUint32(out[12:], uint32(len(g.segments)))
	le.PutUint64(out[16:], g.number)
	for i, s := range g.segments {
		id, start := inside.Identity(s.ix), len(out)
		if s.dead != nil && err == nil {
			out, err = s.dead.Clone().AppendBinary(out)
		}
		b := out[headerSize+rowSize*i:]
		copy(b, id[:])
		le.PutUint64(b[16:], uint64(len(s.file.data)))
		le.PutUint32(b[24:], uint32(s.ix.End()))
		le.PutUint32(b[28:], uint32(s.deleted()))
		le.PutUint64(b[32:], uint64(len(out)-start))
	}
	le.PutUint64(out[24:], uint64(len(out)))
	le.PutUint32(out[32:], checksum(out))
	return out, err
}

// checksum is that of the file with its own place as 0.
func checksum(data []byte) uint32 {
	crc := crc32.Update(crc32.Checksum(data[:32], castagnoli), castagnoli, make([]byte, 4))
	return crc32.Update(crc, castagnoli, data[36:])
}

func damaged(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{goardex.ErrDamaged}, args...)...)
}

func decode(data []byte, number uint64) ([]row, error) {
	if len(data) < headerSize || string(data[:8]) != magic {
		return nil, goardex.ErrFormat
	}
	if v := le.Uint32(data[8:]); v > inside.FormatVersion {
		return nil, fmt.Errorf("%w: format %d", goardex.ErrVersion, v)
	}
	if size := le.Uint64(data[24:]); size != uint64(len(data)) {
		return nil, damaged("%d bytes of %d", len(data), size)
	}
	if checksum(data) != le.Uint32(data[32:]) {
		return nil, damaged("wrong checksum")
	}
	if slices.ContainsFunc(data[36:headerSize], func(b byte) bool { return b != 0 }) {
		return nil, damaged("the header's spare bytes")
	}
	if n := le.Uint64(data[16:]); n != number {
		return nil, damaged("it is number %d", n)
	}
	count := uint64(le.Uint32(data[12:]))
	if count == 0 || count > uint64(len(data)-headerSize)/rowSize {
		return nil, damaged("%d files", count)
	}
	rows, rest, docs := make([]row, count), data[headerSize+rowSize*count:], uint64(0)
	for i := range rows {
		b, r := data[headerSize+rowSize*i:], &rows[i]
		r.identity, r.size, r.docs = [16]byte(b), le.Uint64(b[16:]), le.Uint32(b[24:])
		dead, size := le.Uint32(b[28:]), le.Uint64(b[32:])
		docs += uint64(r.docs)
		if size > uint64(len(rest)) || docs > math.MaxUint32 || (dead == 0) != (size == 0) ||
			dead > 0 && dead >= r.docs || r.docs == 0 && count > 1 {
			return nil, damaged("file %d", i)
		}
		if dead == 0 {
			continue
		}
		var err error
		if r.dead, err = goaring.Open(rest[:size:size]); err != nil {
			return nil, damaged("deleted documents of file %d: %v", i, err)
		}
		if top, _ := r.dead.Max(); r.dead.Count() != uint64(dead) || top >= r.docs {
			return nil, damaged("deleted documents of file %d", i)
		}
		rest = rest[size:]
	}
	if len(rest) != 0 {
		return nil, damaged("%d bytes too many", len(rest))
	}
	return rows, nil
}
