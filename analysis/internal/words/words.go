// SPDX-License-Identifier: Apache-2.0

// Package words has what the analysers for languages share. It is written
// after Bleve 2.6.1, Copyright (c) 2014 Couchbase, Inc., Apache License 2.0.
package words

import (
	"bytes"
	"unicode/utf8"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/segment"
	"github.com/jpg/goardex/internal/letters"
)

// Language says what to do with each word once Small has spelled it. Parts that are nil do
// nothing.
type Language struct {
	// Articles are cut off with the apostrophe after them, as in "l'or".
	Articles map[string]struct{}
	// Endings are cut off with the dot before them, as in "conseiller·ère" and
	// "employé.e.s", if nothing else follows a dot in the word.
	Endings map[string]struct{}
	// Stopwords are left out.
	Stopwords map[string]struct{}
	// Join is for two words or more that hyphens hold together, such as "t-athair" in Irish. It
	// says how many of them are one, and what that is. Any others stay words of their own.
	Join func(parts [][]byte) (n int, word []byte)
	// Turkish has a small letter of its own for I.
	Turkish bool
	// Stem removes endings. It may change its argument.
	Stem func([]rune) []rune
	// Change does the same to a word as a whole. A language has one of the two.
	Change func(string) string
}

// Set is for a Language's Articles and Stopwords.
func Set(words ...string) map[string]struct{} {
	out := make(map[string]struct{}, len(words))
	for _, w := range words {
		out[w] = struct{}{}
	}
	return out
}

// Analyze appends the words of text to dst.
func (l *Language) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	var room [64]rune
	runes := room[:0]
	var buf []byte // what differs from the text
	small := func(word []byte) []byte {
		if letters.IsSmall(word) {
			return word
		}
		if buf == nil {
			buf = make([]byte, 0, len(text)+utf8.UTFMax)
		}
		start := len(buf)
		buf = letters.Small(buf, word, l.Turkish)
		return buf[start:len(buf):len(buf)]
	}
	position := 0
	for at := 0; at < len(text); {
		size, isWord := segment.Next(text[at:])
		from, to := at, at+size
		at = to
		if !isWord {
			continue
		}
		word := small(text[from:to:to])
		if l.Join != nil && hyphen(text[to:]) > 0 {
			parts, ends := [][]byte{word}, []int{to}
			for next := to; ; {
				h := hyphen(text[next:])
				if h == 0 {
					break
				}
				size, isWord := segment.Next(text[next+h:])
				if !isWord {
					break
				}
				start := next + h
				next = start + size
				parts, ends = append(parts, small(text[start:next:next])), append(ends, next)
			}
			if len(parts) > 1 {
				if n, joined := l.Join(parts); n > 1 {
					word, to = joined, ends[n-1]
					at = to
				}
			}
		}
		word = l.withoutEndings(l.withoutArticle(word))
		position++
		if _, ok := l.Stopwords[string(word)]; ok {
			continue
		}
		if l.Stem != nil {
			runes = runes[:0]
			for i := 0; i < len(word); {
				r, n := utf8.DecodeRune(word[i:])
				runes = append(runes, r)
				i += n
			}
			if buf == nil {
				buf = make([]byte, 0, len(text)+utf8.UTFMax)
			}
			start := len(buf)
			for _, r := range l.Stem(runes) {
				buf = utf8.AppendRune(buf, r)
			}
			word = buf[start:len(buf):len(buf)]
		}
		if l.Change != nil {
			word = []byte(l.Change(string(word)))
		}
		if len(word) > 0 {
			dst = append(dst, analysis.Token{Word: word, Start: from, End: to, Position: position - 1})
		}
	}
	return dst
}

// hyphen returns the size of the hyphen that a text begins with, or 0.
func hyphen(text []byte) int {
	for _, h := range []string{"-", "‐", "‑"} {
		if len(text) >= len(h) && string(text[:len(h)]) == h {
			return len(h)
		}
	}
	return 0
}

func (l *Language) withoutArticle(word []byte) []byte {
	if l.Articles == nil {
		return word
	}
	for i, c := range word {
		if c == '\'' {
			if _, ok := l.Articles[string(word[:i])]; ok {
				return word[i+1:]
			}
		}
	}
	return word
}

// withoutEndings leaves a word alone unless it starts with two letters or more
// and has only Endings after its dots.
func (l *Language) withoutEndings(word []byte) []byte {
	if l.Endings == nil || !bytes.ContainsAny(word, ".·‧") {
		return word
	}
	base, from := 0, 0 // where the first part ends, and the current ending starts
	for i := 0; i <= len(word); {
		r, size := rune('.'), 1
		if i < len(word) {
			r, size = utf8.DecodeRune(word[i:])
		}
		switch {
		case r != '.' && r != '·' && r != '‧':
			if base == 0 && !letters.IsLetter(r) && !letters.IsMark(r) {
				return word
			}
		case base == 0:
			if utf8.RuneCount(word[:i]) < 2 {
				return word
			}
			base, from = i, i+size
		default:
			if _, ok := l.Endings[string(word[from:i])]; !ok {
				return word
			}
			from = i + size
		}
		i += size
	}
	return word[:base]
}

// Fold removes the accents of a word from Small, and writes œ as oe, ø as o and the like.
func Fold(word []rune) []rune {
	plain := true
	for _, r := range word {
		plain = plain && r < utf8.RuneSelf
	}
	if plain {
		return word
	}
	out := make([]rune, 0, len(word)+4)
	for _, r := range word {
		if letters.IsSound(r) {
			continue
		}
		first, second := letters.Plain(r)
		if out = append(out, first); second != 0 {
			out = append(out, second)
		}
	}
	return out
}

// HasSuffix reports whether word ends in suffix.
func HasSuffix(word []rune, suffix string) bool {
	i := len(word)
	for len(suffix) > 0 {
		r, size := utf8.DecodeLastRuneInString(suffix)
		suffix = suffix[:len(suffix)-size]
		if i--; i < 0 || word[i] != r {
			return false
		}
	}
	return true
}
