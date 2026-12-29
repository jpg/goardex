// SPDX-License-Identifier: Apache-2.0

// Package catalan splits Catalan text into words, in lower case and with common endings
// removed. It leaves no word out.
//
// Endings go by the rules of Snowball 3.2. Accents are removed after that. A short word
// before an apostrophe is cut off, as in "l'home", and so are the pronouns after a verb, as
// in "dóna-me'l".
package catalan

import (
	"strings"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball"
	rules "github.com/jpg/goardex/analysis/internal/snowball/catalan"
	"github.com/jpg/goardex/analysis/internal/words"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = snowball.New(snowball.Language{
	Name:     "catalan",
	Stem:     rules.Stem,
	Endings:  rules.Endings,
	Articles: words.Set("d", "l", "m", "n", "s", "t"),
	Join:     join,
})

// pronouns are what can follow a verb and a hyphen, in one or two parts.
var pronouns = words.Set("me", "te", "se", "nos", "vos", "us", "lo", "la", "los", "les", "li", "ne", "ho", "hi",
	"m", "t", "s", "l", "ls", "n", "ns")

// join leaves the pronouns off a verb, if nothing else follows a hyphen.
func join(parts [][]byte) (n int, word []byte) {
	if len(parts[0]) < 2 {
		return 1, nil
	}
	for _, part := range parts[1:] {
		for p := range strings.SplitSeq(string(part), "'") {
			if _, ok := pronouns[p]; !ok {
				return 1, nil
			}
		}
	}
	return len(parts), parts[0]
}
