// SPDX-License-Identifier: Apache-2.0

// Package plain makes one word of a whole text, unchanged.
package plain

import "github.com/jpg/goardex/analysis"

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "plain" }
func (analyzer) Version() uint32 { return 1 }

// Analyze finds one word, or none if the text is empty.
func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	if len(text) == 0 {
		return dst
	}
	return append(dst, analysis.Token{Word: text, End: len(text)})
}
