// SPDX-License-Identifier: Apache-2.0

// Package german splits German text into words, in lower case, without stopwords and
// with common endings removed.
//
// It gives the words that Bleve 2.6.1 gives, but takes words that look the same for the
// same word, such as "O'Neill" with a straight and with a curly apostrophe. SPEC.md says
// what else differs.
package german

import (
	"slices"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/words"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "german" }
func (analyzer) Version() uint32 { return 2 }

func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return language.Analyze(dst, text)
}

var language = words.Language{Stopwords: stopwords, Stem: stem}

// What follows is ported from Bleve 2.6.1, Copyright (c) 2015 Couchbase, Inc.,
// Apache License 2.0. See NOTICE.

func stem(input []rune) []rune {
	input = normalize(input)
	for i, r := range input {
		switch r {
		case 'ä', 'à', 'á', 'â':
			input[i] = 'a'
		case 'ö', 'ò', 'ó', 'ô':
			input[i] = 'o'
		case 'ï', 'ì', 'í', 'î':
			input[i] = 'i'
		case 'ü', 'ù', 'ú', 'û':
			input[i] = 'u'
		}
	}

	input = step1(input)
	return step2(input)
}

func stEnding(ch rune) bool {
	switch ch {
	case 'b', 'd', 'f', 'g', 'h', 'k', 'l', 'm', 'n', 't':
		return true
	}
	return false
}

func step1(s []rune) []rune {
	l := len(s)
	if l > 5 && s[l-3] == 'e' && s[l-2] == 'r' && s[l-1] == 'n' {
		return s[:l-3]
	}

	if l > 4 && s[l-2] == 'e' {
		switch s[l-1] {
		case 'm', 'n', 'r', 's':
			return s[:l-2]
		}
	}

	if l > 3 && s[l-1] == 'e' {
		return s[:l-1]
	}

	if l > 3 && s[l-1] == 's' && stEnding(s[l-2]) {
		return s[:l-1]
	}

	return s
}

func step2(s []rune) []rune {
	l := len(s)
	if l > 5 && s[l-3] == 'e' && s[l-2] == 's' && s[l-1] == 't' {
		return s[:l-3]
	}

	if l > 4 && s[l-2] == 'e' && (s[l-1] == 'r' || s[l-1] == 'n') {
		return s[:l-2]
	}

	if l > 4 && s[l-2] == 's' && s[l-1] == 't' && stEnding(s[l-3]) {
		return s[:l-2]
	}

	return s
}

const (
	ordinary = iota
	noUmlaut // a "u" here does not begin an umlaut
	umlaut   // an "e" here is part of the umlaut before it
)

func normalize(runes []rune) []rune {
	state := ordinary
	out := runes[:0] // which is never longer than what was read, but for "ß"
	if slices.Contains(runes, 'ß') {
		out = make([]rune, 0, 2*len(runes))
	}
	for _, r := range runes {
		switch r {
		case 'a', 'o':
			state = umlaut
		case 'u':
			if state == ordinary {
				state = umlaut
			} else {
				state = noUmlaut
			}
		case 'e':
			skip := state == umlaut
			state = noUmlaut
			if skip {
				continue
			}
		case 'i', 'q', 'y':
			state = noUmlaut
		case 'ä':
			r = 'a'
			state = noUmlaut
		case 'ö':
			r = 'o'
			state = noUmlaut
		case 'ü':
			r = 'u'
			state = noUmlaut
		case 'ß':
			out = append(out, 's')
			r = 's'
			state = ordinary
		default:
			state = ordinary
		}
		out = append(out, r)
	}
	return out
}
