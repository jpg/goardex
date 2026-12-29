// SPDX-License-Identifier: Apache-2.0

// Package irish splits Irish text into words, in lower case and with common endings
// removed. It leaves no word out.
//
// Endings go by the rules of Snowball 3.2. Accents are removed after that. A short word
// before an apostrophe is cut off, as in "d'ól", and so is a letter that the words around it
// put before a vowel, as in "t-athair".
package irish

import (
	"slices"
	"strings"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball"
	rules "github.com/jpg/goardex/analysis/internal/snowball/irish"
	"github.com/jpg/goardex/analysis/internal/words"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = snowball.New(snowball.Language{
	Name:     "irish",
	Stem:     rules.Stem,
	Endings:  rules.Endings,
	Articles: words.Set("b", "d", "m"),
	Join:     join,
})

// join makes one word of "t-athair", for the rules to cut the t off.
func join(parts [][]byte) (n int, word []byte) {
	first, next := string(parts[0]), []rune(string(parts[1]))
	if first != "t" && first != "n" && first != "h" || !strings.ContainsRune("aeiouáéíóú", next[0]) {
		return 1, nil
	}
	return 2, slices.Concat(parts[0], []byte("-"), parts[1])
}
