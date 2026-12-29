// SPDX-License-Identifier: Apache-2.0

// Package segment finds the boundaries of words.
package segment

import (
	"slices"
	"unicode/utf8"
)

const (
	noMatch = iota
	word
	skip
)

// Next finds the longest word that text starts with, or how much of it is
// no word. It follows the word boundaries of Unicode, in Annex 29.
func Next(text []byte) (size int, isWord bool) {
	state := uint8(start)
	kind := uint8(noMatch)
	for i := 0; i < len(text); {
		c, n := uint8(0), 1
		if b := text[i]; b < utf8.RuneSelf {
			c = low[b]
		} else {
			var r rune
			if r, n = utf8.DecodeRune(text[i:]); r != utf8.RuneError {
				c = class(r)
			}
		}
		i += n
		if size == 0 {
			size = i // at least one character
		}
		if state = next[state][c]; state == 0 {
			break
		}
		if k := kinds[state]; k != noMatch {
			size, kind = i, k
		}
	}
	return size, kind == word
}

func class(r rune) uint8 {
	if r < lowest {
		return low[r]
	}
	i, found := slices.BinarySearch(starts[:], uint32(r)<<8)
	if found || i < len(starts) && starts[i]>>8 == uint32(r) {
		return uint8(starts[i])
	}
	return uint8(starts[i-1])
}
