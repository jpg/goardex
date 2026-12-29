// SPDX-License-Identifier: Apache-2.0

// Package spanish splits Spanish text into words, in lower case, without stopwords and
// with common endings removed.
//
// It gives the words that Bleve 2.6.1 gives, but takes words that look the same for the
// same word, such as "O'Neill" with a straight and with a curly apostrophe. SPEC.md says
// what else differs.
package spanish

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/words"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "spanish" }
func (analyzer) Version() uint32 { return 2 }

func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return language.Analyze(dst, text)
}

var language = words.Language{Stopwords: stopwords, Stem: stem}

// What follows is ported from Bleve 2.6.1, Copyright (c) 2015 Couchbase, Inc.,
// Apache License 2.0. See NOTICE.

func stem(input []rune) []rune {
	normalize(input)
	l := len(input)
	if l < 5 {
		return input
	}

	switch input[l-1] {
	case 'o', 'a', 'e':
		return input[:l-1]
	case 's':
		if input[l-2] == 'e' && input[l-3] == 's' && input[l-4] == 'e' {
			return input[:l-2]
		}
		if input[l-2] == 'e' && input[l-3] == 'c' {
			input[l-3] = 'z'
			return input[:l-2]
		}
		if input[l-2] == 'o' || input[l-2] == 'a' || input[l-2] == 'e' {
			return input[:l-2]
		}
	}

	return input
}

func normalize(runes []rune) {
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case 'à', 'á', 'â', 'ä':
			runes[i] = 'a'
		case 'ò', 'ó', 'ô', 'ö':
			runes[i] = 'o'
		case 'è', 'é', 'ê', 'ë':
			runes[i] = 'e'
		case 'ù', 'ú', 'û', 'ü':
			runes[i] = 'u'
		case 'ì', 'í', 'î', 'ï':
			runes[i] = 'i'
		}
	}
}
