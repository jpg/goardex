// SPDX-License-Identifier: Apache-2.0

package analysis

import (
	"iter"

	"github.com/jpg/goardex/analysis/internal/segment"
)

// Words finds the words of a text, for an [Analyzer] of your own. It gives where each
// starts and ends, in bytes, and leaves out what is between them, such as spaces and
// punctuation. The words are as they are written: small letters and endings are for the
// Analyzer.
//
// It follows the word boundaries of Unicode 17, in Annex 29, as the analysers for languages
// do. "don't", "3.5" and "node.js" are one word each, and so is each character of
// Chinese, and of Japanese in Hiragana. Those rules cannot find the words of Thai, Lao,
// Khmer and Burmese, which are written without spaces, so it leaves these out.
//
// From 1.0 on it gives the same words for the same text in every version, because
// indexes depend on that.
func Words(text []byte) iter.Seq2[int, int] {
	return func(yield func(start, end int) bool) {
		for at := 0; at < len(text); {
			size, isWord := segment.Next(text[at:])
			if isWord && !yield(at, at+size) {
				return
			}
			at += size
		}
	}
}
