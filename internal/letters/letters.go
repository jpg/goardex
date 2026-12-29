// SPDX-License-Identifier: Apache-2.0

// Package letters makes one of the different ways to write a word.
//
// What it does with a letter comes from the version of Unicode in its tables, and not from
// package unicode, which is newer in every Go. An index has the words that it was built with,
// so they must not change.
package letters

import (
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

//go:generate python3.15 generate.py

// Small appends a word to dst in small letters, spelled in the one way that Unicode prefers.
// So an accent after its letter becomes part of it. It leaves out what nobody sees, such as
// a soft hyphen, and makes the apostrophes ’ and ʼ straight, and the wide letters and digits
// of Japanese and Chinese narrow.
//
// In Turkish the small letter of I is ı. That of İ is i in every language, and that of Î is î.
func Small(dst, word []byte, turkish bool) []byte {
	from := len(dst)
	capital := false // whether the last letter is a Σ
	for i := 0; i < len(word); {
		if c := word[i]; c < utf8.RuneSelf && !(turkish && c == 'I') {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			dst, capital = append(dst, c), false
			i++
			continue
		}
		r, size := utf8.DecodeRune(word[i:])
		i += size
		l := small(r)
		switch {
		case r == '’' || r == 'ʼ':
			dst, capital = append(dst, '\''), false
		case r == 0xad:
		case turkish && r == 'I' || changes(l) || r > 0xff00 || isMark(r):
			return compose(dst[:from], word, turkish)
		default:
			dst, capital = utf8.AppendRune(dst, l), r == 'Σ'
		}
	}
	return endSigma(dst, capital)
}

// endSigma writes the σ that ends a Greek word as ς.
func endSigma(dst []byte, capital bool) []byte {
	if capital {
		dst = append(dst[:len(dst)-len("σ")], "ς"...)
	}
	return dst
}

// IsSmall reports whether Small leaves a word as it is. For a few words with marks that do
// not belong to a letter it says no though Small does.
func IsSmall(word []byte) bool {
	marks := false // whether the last character is a mark
	for i := 0; i < len(word); {
		if c := word[i]; c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				return false
			}
			marks = false
			i++
			continue
		}
		r, size := utf8.DecodeRune(word[i:])
		i += size
		if changes(r) || marks && isMark(r) {
			return false
		}
		marks = isMark(r)
	}
	return true
}

// changes reports whether Small changes a character, or joins it to the one before it.
func changes(r rune) bool {
	if r < low {
		return lowChanging[r/64]>>(r%64)&1 != 0
	}
	return in(changing[:], r)
}

// isMark reports whether a character has a place in the order of the marks of a letter, and
// changes does not know it already.
func isMark(r rune) bool {
	return r < low && lowMarks[r/64]>>(r%64)&1 != 0
}

// IsLetter and IsMark are for the few places that ask no more than that.
func IsLetter(r rune) bool { return in(letterRanges[:], r) }
func IsMark(r rune) bool   { return in(markRanges[:], r) }

func in(ranges [][2]rune, r rune) bool {
	i, found := slices.BinarySearchFunc(ranges, r, func(row [2]rune, r rune) int { return int(row[0] - r) })
	return found || i > 0 && r <= ranges[i-1][1]
}

func small(r rune) rune {
	switch {
	case r < utf8.RuneSelf:
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	case !changes(r):
		return r
	}
	i, found := slices.BinarySearchFunc(capitals[:], r, func(row [4]rune, r rune) int { return int(row[0] - r) })
	if !found {
		i--
	}
	if i >= 0 {
		if row := capitals[i]; r <= row[1] && (r-row[0])%row[2] == 0 {
			return r + row[3]
		}
	}
	return r
}

// compose is Small for a word whose letters have to be taken apart and put together again,
// as Unicode says in Annex 15.
func compose(dst, word []byte, turkish bool) []byte {
	var room [64]rune
	runes := room[:0]
	for i := 0; i < len(word); {
		r, size := utf8.DecodeRune(word[i:])
		i += size
		switch {
		case r == 'ʼ' || r == '’':
			r = '\''
		case 0xff00 < r && r < 0xff5f && changes(r):
			r -= 0xfee0
		case r >= 0xad && in(hidden[:], r):
			continue
		}
		runes = apart(runes, r)
	}
	// The marks of each letter go in the order of their places.
	for from := 0; from < len(runes); {
		to := from + 1
		if class(runes[from]) > 0 {
			for to < len(runes) && class(runes[to]) > 0 {
				to++
			}
			slices.SortStableFunc(runes[from:to], func(a, b rune) int { return class(a) - class(b) })
		}
		from = to
	}
	last := rune(0)
	if len(runes) > 0 {
		last = runes[len(runes)-1]
	}
	out := runes[:0]
	letter, before := -1, 0 // where the letter is, and the place of the mark before this one
	dotted := false         // whether a dot is what an i has anyway
	for i, r := range runes {
		if r == 0x307 && dotted {
			continue
		}
		if turkish && r == 'I' && (i+1 == len(runes) || class(runes[i+1]) == 0) {
			r = 'ı'
		}
		r = small(r)
		place := class(r)
		dotted = r == 'i' || dotted && place > 0 && place < 230
		if letter >= 0 && (letter == len(out)-1 || before < place) {
			if whole := together(out[letter], r); whole != 0 {
				out[letter] = whole
				continue
			}
		}
		if before = place; place == 0 {
			letter = len(out)
		}
		out = append(out, r)
	}
	for _, r := range out {
		dst = utf8.AppendRune(dst, r)
	}
	return endSigma(dst, last == 'Σ')
}

// apart appends a letter without its accents, and then those.
func apart(dst []rune, r rune) []rune {
	if i, ok := slices.BinarySearchFunc(decomposed[:], r, func(row [4]rune, r rune) int { return int(row[0] - r) }); ok {
		dst = apart(dst, decomposed[i][1])
		if r = decomposed[i][2]; r == 0 {
			return dst
		}
	}
	return append(dst, r)
}

// class says in which place of a letter a mark goes. A letter has none.
func class(r rune) int {
	if r < 0x300 {
		return 0
	}
	i, found := slices.BinarySearchFunc(classes[:], r, func(row [3]rune, r rune) int { return int(row[0] - r) })
	if !found {
		i--
	}
	if i < 0 || r > classes[i][1] {
		return 0
	}
	return int(classes[i][2])
}

// together returns the letter that two characters make, or 0.
func together(a, b rune) rune {
	switch {
	case 0x1100 <= a && a < 0x1113 && 0x1161 <= b && b < 0x1176: // a Korean consonant and vowel
		return 0xac00 + ((a-0x1100)*21+b-0x1161)*28
	case 0xac00 <= a && a < 0xd7a4 && (a-0xac00)%28 == 0 && 0x11a7 < b && b < 0x11c3: // and the end
		return a + b - 0x11a7
	}
	return composed()[[2]rune{a, b}]
}

// composed has a letter for each letter and accent.
var composed = sync.OnceValue(func() map[[2]rune]rune {
	all := make(map[[2]rune]rune, len(decomposed)/2)
	for _, d := range decomposed {
		if d[3] != 0 {
			all[[2]rune{d[1], d[2]}] = d[0]
		}
	}
	return all
})

// Bare leaves out of a word from Small what only changes how it sounds: accents that are not
// part of a letter, and the marks for vowels in Arabic and Hebrew.
func Bare(word string) string {
	if !strings.ContainsFunc(word, IsSound) {
		return word
	}
	return strings.Map(func(r rune) rune {
		if IsSound(r) {
			return -1
		}
		return r
	}, word)
}

// IsSound reports whether Bare leaves out a mark, because the letter is the same without it.
// The vowels of Indian scripts and the marks of Japanese can not.
func IsSound(r rune) bool {
	switch {
	case r < 0x300:
		return false
	case r <= 0x36f, // accents
		0x591 <= r && r <= 0x5bd, r == 0x5bf, r == 0x5c1, r == 0x5c2, r == 0x5c4, r == 0x5c5, r == 0x5c7, // Hebrew
		0x64b <= r && r <= 0x65f, r == 0x670: // Arabic
		return true
	}
	return false
}

// Fold removes the accents of a word from Small, but not from the letters in native. Those
// are letters of their own in a language, such as å in Swedish. It also writes ł as l, ø as
// o, œ as oe and the like. The Cyrillic й, ї and ў are never anything else.
func Fold(word, native string) string {
	if plain(word) {
		return word
	}
	var out strings.Builder
	for _, r := range word {
		if strings.ContainsRune(native, r) {
			out.WriteRune(r)
			continue
		}
		first, second := Plain(r)
		out.WriteRune(first)
		if second != 0 {
			out.WriteRune(second)
		}
	}
	return out.String()
}

// Plain is Fold for one letter. It returns the second letter if there are two, or else 0.
func Plain(r rune) (first, second rune) {
	if r < utf8.RuneSelf {
		return r, 0
	}
	switch r {
	case 'й', 'ї', 'ў':
		return r, 0
	case 'ł':
		return 'l', 0
	case 'đ':
		return 'd', 0
	case 'ı':
		return 'i', 0
	case 'ø', 'ǿ':
		return 'o', 0
	case 'œ':
		return 'o', 'e'
	case 'æ', 'ǽ', 'ǣ':
		return 'a', 'e'
	case 'ß':
		return 's', 's'
	}
	if i, ok := slices.BinarySearchFunc(accented[:], r, func(a [4]rune, r rune) int { return int(a[0] - r) }); ok {
		return accented[i][3], 0
	}
	return r, 0
}

func plain(word string) bool {
	for i := range len(word) {
		if word[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}
