// SPDX-License-Identifier: Apache-2.0

// Package english is package standard, with common endings removed. So "watches"
// finds "watch", and "limited" finds "limits".
//
// A word gives the same with its accents as without them, and "watchmaker's" the
// same as "watchmaker". A word with anything but the letters a to z in it, such as
// "node.js", keeps its ending.
package english

import (
	"bytes"
	"slices"
	"strings"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/words"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "english" }
func (analyzer) Version() uint32 { return 3 }

func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return language.Analyze(dst, text)
}

var language = words.Language{Stopwords: stopwords, Stem: foldAndStem}

// Complete says how the words that begin with this one are in an index, while it
// is still being typed. A word loses its ending there, so "running" is "run", which
// does not begin with "runn".
func (analyzer) Complete(word []byte) (prefix []byte, others [][]byte) {
	for _, t := range unfinished.Analyze(nil, word) {
		prefix = t.Word
	}
	typed := string(prefix)
	add := func(whole string) {
		stemmed := []byte(string(foldAndStem([]rune(whole))))
		if !bytes.HasPrefix(stemmed, prefix) && !slices.ContainsFunc(others, func(o []byte) bool { return bytes.Equal(o, stemmed) }) {
			others = append(others, stemmed)
		}
	}
	add(typed)
	if n := len(typed); n > 2 && typed[n-1] == typed[n-2] { // "runn"
		add(typed + "ing")
	}
	for _, ending := range lost {
		for n := 1; n < len(ending); n++ {
			if strings.HasSuffix(typed, ending[:n]) {
				add(typed + ending[n:])
			}
		}
	}
	return prefix, others
}

// lost are endings that stem takes off or changes.
var lost = strings.Fields(`ing ed y ies ization izational ational ationally ation ative atively ator atory ating ated ate ately
	tion tional tionally ion ional iveness ively ivity ive fulness fully ful ousness ously ous ility ilities ability ibility ably ibly
	able ible lessly less ness ently ent ency encies ence antly ant ancy ancies ance ality alism alize ally al ical ically icity icate ic
	li ly izer ize ement ment mental er ity ities ism ist ogist ogy ogies`)

// unfinished finds a word without taking off its ending or leaving it out.
var unfinished = words.Language{Stem: withoutPossessive}

func withoutPossessive(word []rune) []rune {
	word = words.Fold(word)
	if words.HasSuffix(word, "'s") {
		word = word[:len(word)-2]
	}
	return word
}

func foldAndStem(word []rune) []rune {
	word = withoutPossessive(word)
	for _, r := range word {
		if r < 'a' || r > 'z' {
			return word
		}
	}
	return stem(word)
}
