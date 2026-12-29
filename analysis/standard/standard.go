// SPDX-License-Identifier: Apache-2.0

// Package standard splits text into words by the rules of Unicode, in lower case, without
// English stopwords.
//
// It gives the words that Bleve 2.6.1 gives, but takes words that look the same for the
// same word, such as "O'Neill" with a straight and with a curly apostrophe. SPEC.md says
// what else differs.
//
// It is for a language that has no analyser here. Words keep their endings and accents. It
// finds none in Thai, Lao, Khmer and Burmese, which are written without spaces between
// words. See [analysis.Words].
package standard

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/words"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "standard" }
func (analyzer) Version() uint32 { return 2 }

func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return language.Analyze(dst, text)
}

var language = words.Language{Stopwords: stopwords}
