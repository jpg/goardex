// SPDX-License-Identifier: Apache-2.0

// Package italian splits Italian text into words, in lower case, without stopwords and
// with common endings removed.
//
// It gives the words that Bleve 2.6.1 gives, but takes words that look the same for the
// same word, such as "O'Neill" with a straight and with a curly apostrophe. SPEC.md says
// what else differs.
package italian

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/words"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "italian" }
func (analyzer) Version() uint32 { return 2 }

func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return language.Analyze(dst, text)
}

var language = words.Language{Articles: articles, Stopwords: stopwords, Stem: stem}

// What follows is ported from Bleve 2.6.1, Copyright (c) 2015 Couchbase, Inc.,
// Apache License 2.0. See NOTICE.

func stem(input []rune) []rune {

	inputLen := len(input)

	if inputLen < 6 {
		return input
	}

	for i := 0; i < inputLen; i++ {
		switch input[i] {
		case 'à', 'á', 'â', 'ä':
			input[i] = 'a'
		case 'ò', 'ó', 'ô', 'ö':
			input[i] = 'o'
		case 'è', 'é', 'ê', 'ë':
			input[i] = 'e'
		case 'ù', 'ú', 'û', 'ü':
			input[i] = 'u'
		case 'ì', 'í', 'î', 'ï':
			input[i] = 'i'
		}
	}

	switch input[inputLen-1] {
	case 'e':
		if input[inputLen-2] == 'i' || input[inputLen-2] == 'h' {
			return input[0 : inputLen-2]
		} else {
			return input[0 : inputLen-1]
		}
	case 'i':
		if input[inputLen-2] == 'h' || input[inputLen-2] == 'i' {
			return input[0 : inputLen-2]
		} else {
			return input[0 : inputLen-1]
		}
	case 'a':
		if input[inputLen-2] == 'i' {
			return input[0 : inputLen-2]
		} else {
			return input[0 : inputLen-1]
		}
	case 'o':
		if input[inputLen-2] == 'i' {
			return input[0 : inputLen-2]
		} else {
			return input[0 : inputLen-1]
		}
	}

	return input
}

var articles = words.Set("c", "l", "all", "dall", "dell", "nell", "sull", "coll", "pell", "gl", "agl", "dagl", "degl", "negl", "sugl", "un", "m", "t", "s", "v", "d")
