// SPDX-License-Identifier: Apache-2.0

// Package whitespace splits text at white space and changes nothing else.
package whitespace

import (
	"encoding/binary"
	"math/bits"
	"unicode/utf8"

	"github.com/jpg/goardex/analysis"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "whitespace" }
func (analyzer) Version() uint32 { return 1 }

// Analyze finds the runs of anything but white space, as Unicode defines it. A processor
// cannot guess where each word ends, so this takes 64 bytes at a time, with a bit for each
// that says whether it is white space.
func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	start, position := 0, 0
	before, after := uint64(1), uint64(0) // the white space just before these 64 bytes, and into the next
	for at := 0; at <= len(text); at += 64 {
		var white, first uint64
		if at+64 <= len(text) {
			white, first = look((*[64]byte)(text[at:]))
		} else {
			end := [64]byte{}
			for i := copy(end[:], text[at:]); i < 64; i++ {
				end[i] = ' '
			}
			white, first = look(&end)
		}
		white |= after
		after = 0
		for ; first != 0; first &= first - 1 {
			i := bits.TrailingZeros64(first)
			if r, size := utf8.DecodeRune(text[at+i:]); isSpace(r) {
				white |= (1<<size - 1) << i
				after = (1<<size - 1) >> (64 - i)
			}
		}
		starts, ends := ^white&(white<<1|before), white&^(white<<1|before)
		if before != 0 {
			start = at + bits.TrailingZeros64(starts)
			starts &= starts - 1
		}
		before = white >> 63
		for ; ends != 0; ends &= ends - 1 {
			end := at + bits.TrailingZeros64(ends)
			dst = append(dst, analysis.Token{Word: text[start:end:end], Start: start, End: end, Position: position})
			position++
			start = at + bits.TrailingZeros64(starts)
			starts &= starts - 1
		}
	}
	return dst
}

// look finds the white space of ASCII in 64 bytes, and the bytes that any other can begin
// with. It counts each byte's low 7 bits up to where the highest shows which side of a
// limit they are.
func look(text *[64]byte) (white, first uint64) {
	const each = 0x0101010101010101 // a byte in each of the 8
	for i := 0; i < 64; i += 8 {
		b := binary.LittleEndian.Uint64(text[i:])
		low := b & (0x7f * each)
		blank := ^((low ^ ' '*each) + 0x7f*each)
		control := (low + (0x80-'\t')*each) &^ (low + (0x80-'\r'-1)*each)
		c2 := ^((low ^ 0x42*each) + 0x7f*each)
		e1to3 := (low + (0x80-0x61)*each) &^ (low + (0x80-0x64)*each)
		white |= gather((blank|control)&^b) << i
		first |= gather((c2|e1to3)&b) << i
	}
	return white, first
}

// gather puts the highest bit of each byte together.
func gather(b uint64) uint64 { return b >> 7 & 0x0101010101010101 * 0x0102040810204080 >> 56 }

// isSpace knows the white space of Unicode 17. The list is here, and not that of package
// unicode, because it decides what is in an index.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x85, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000:
		return true
	}
	return 0x2000 <= r && r <= 0x200a
}
