// SPDX-License-Identifier: Apache-2.0

// Package french splits French text into words, in lower case, without stopwords and
// with common endings removed.
//
// A word gives the same with its accents as without them, however long it is,
// and œ the same as oe. So "bijoutiere" finds "bijoutière", and "cle" finds
// "clé". The rest is as in Bleve 2.6.1, which looks at the accents of an ending
// before it removes them, and keeps those of a short word.
//
// A word written for both genders, such as "conseiller·ère" or "employé.e.s",
// gives the same as "conseiller" or "employé". A word with a digit in it, such as "100mm",
// keeps its ending.
package french

import (
	"bytes"
	"maps"
	"slices"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/words"
	"github.com/jpg/goardex/internal/letters"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = analyzer{}

type analyzer struct{}

func (analyzer) Name() string    { return "french" }
func (analyzer) Version() uint32 { return 4 }

func (analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return language.Analyze(dst, text)
}

var language = words.Language{
	Articles:  articles,
	Endings:   withoutAccents(endings),
	Stopwords: withoutAccents(stopwords),
	Stem:      foldAndStem,
}

// Complete says how the words that begin with this one are in an index, while it
// is still being typed: which words they begin with, and which others they can
// be. A word loses its ending there, so "engagement" is "engag", which does not
// begin with "engagem".
func (analyzer) Complete(word []byte) (prefix []byte, others [][]byte) {
	for _, t := range unfinished.Analyze(nil, word) {
		prefix = t.Word // the last, without an article before it
	}
	typed := []rune(string(prefix))
	addWord := func(stemmed []byte) {
		if !slices.ContainsFunc(others, func(o []byte) bool { return bytes.Equal(o, stemmed) }) {
			others = append(others, stemmed)
		}
	}
	add := func(rest string) {
		addWord([]byte(string(foldAndStem([]rune(string(typed) + rest)))))
	}
	add("")
	for _, t := range language.Analyze(nil, word) {
		addWord(t.Word) // "conseiller·ère" is a whole word already
	}
	for _, ending := range lost {
		for n := 1; n < len(ending); n++ {
			if words.HasSuffix(typed, ending[:n]) {
				add(ending[n:])
			}
		}
	}
	return []byte(string(once(typed))), others
}

// lost are the endings that stem takes off or changes.
var lost = []string{
	"issement", "issant", "ement", "ivement", "ficatrice", "ficateur", "catrice", "cateur", "atrice", "ateur", "trice",
	"ieme", "teuse", "teur", "euse", "ere", "ive", "nnelle", "ete", "ique", "esse", "inage", "isation", "ualisation",
	"ation", "ition", "ie", "ier", "er", "aux",
}

// unfinished finds a word without taking off its ending or leaving it out.
var unfinished = words.Language{Articles: articles, Stem: words.Fold}

func foldAndStem(word []rune) []rune {
	word = words.Fold(word)
	if slices.ContainsFunc(word, isDigit) {
		return word // "100mm" and "100ms" are not "100m"
	}
	switch string(word) {
	case "ideaux": // the plural of "idéal", unlike "beaux"
		return []rune("ideal")
	case "hotesse", "hotesses": // so that it finds "hôte", and "hôte.sse"
		return []rune("hote")
	}
	return stem(word)
}

func isDigit(r rune) bool { return '0' <= r && r <= '9' }

// endings are what follows the dot in a word written for both genders, or for
// one person or several.
var endings = words.Set("e", "es", "s", "x", "se", "ses", "euse", "euses", "eure", "eures",
	"ère", "ères", "ière", "ières", "rice", "rices", "ice", "ices", "trice", "trices", "atrice", "atrices",
	"fe", "fes", "ète", "ètes", "drice", "drices", "ve", "ves", "ive", "ives", "ne", "nes", "enne", "ennes", "ienne", "iennes",
	"le", "les", "elle", "elles", "te", "tes", "tte", "ttes", "sse", "sses", "esse", "esses",
	"ale", "ales", "aux", "eur", "eurs", "er", "ers")

// withoutAccents adds each word's spelling without accents. The words of a text
// are looked up as they are written, so that "sur" is left out and "sûr" is not.
func withoutAccents(list map[string]struct{}) map[string]struct{} {
	all := maps.Clone(list)
	for w := range list {
		all[string(words.Fold([]rune(w)))] = struct{}{}
	}
	return all
}

// What follows is ported from Bleve 2.6.1, Copyright (c) 2015 Couchbase, Inc.,
// Apache License 2.0. See NOTICE. It takes words without accents, and
// leaves out three branches that can never run: "isateur" ends in "ateur", which comes
// first, and after norm's loop no letter follows itself.

func stem(input []rune) []rune {

	inputLen := len(input)

	if inputLen > 5 && input[inputLen-1] == 'x' {
		if input[inputLen-3] == 'a' && input[inputLen-2] == 'u' && input[inputLen-4] != 'e' {
			input[inputLen-2] = 'l'
		}
		input = input[0 : inputLen-1]
		inputLen = len(input)
	}

	if inputLen > 3 && input[inputLen-1] == 'x' {
		input = input[0 : inputLen-1]
		inputLen = len(input)
	}

	if inputLen > 3 && input[inputLen-1] == 's' {
		input = input[0 : inputLen-1]
		inputLen = len(input)
	}

	if inputLen > 9 && words.HasSuffix(input, "issement") {
		input = input[0 : inputLen-6]
		inputLen = len(input)
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 8 && words.HasSuffix(input, "issant") {
		input = input[0 : inputLen-4]
		inputLen = len(input)
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 6 && words.HasSuffix(input, "ement") {
		input = input[0 : inputLen-4]
		inputLen = len(input)
		if inputLen > 3 && words.HasSuffix(input, "ive") {
			input = input[0 : inputLen-1]
			inputLen = len(input)
			input[inputLen-1] = 'f'
		}
		return norm(input)
	}

	if inputLen > 11 && words.HasSuffix(input, "ficatrice") {
		input = input[0 : inputLen-5]
		inputLen = len(input)
		input[inputLen-2] = 'e'
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 10 && words.HasSuffix(input, "ficateur") {
		input = input[0 : inputLen-4]
		inputLen = len(input)
		input[inputLen-2] = 'e'
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 9 && words.HasSuffix(input, "catrice") {
		input = input[0 : inputLen-3]
		inputLen = len(input)
		input[inputLen-4] = 'q'
		input[inputLen-3] = 'u'
		input[inputLen-2] = 'e'
		//s[len-1] = 'r' <-- unnecessary, already 'r'.
		return norm(input)
	}

	if inputLen > 8 && words.HasSuffix(input, "cateur") {
		input = input[0 : inputLen-2]
		inputLen = len(input)
		input[inputLen-4] = 'q'
		input[inputLen-3] = 'u'
		input[inputLen-2] = 'e'
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 8 && words.HasSuffix(input, "atrice") {
		input = input[0 : inputLen-4]
		inputLen = len(input)
		input[inputLen-2] = 'e'
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 7 && words.HasSuffix(input, "ateur") {
		input = input[0 : inputLen-3]
		inputLen = len(input)
		input[inputLen-2] = 'e'
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 6 && words.HasSuffix(input, "trice") {
		input = input[0 : inputLen-1]
		inputLen = len(input)
		input[inputLen-3] = 'e'
		input[inputLen-2] = 'u'
		input[inputLen-1] = 'r'
	}

	if inputLen > 5 && words.HasSuffix(input, "ieme") {
		return norm(input[0 : inputLen-4])
	}

	if inputLen > 7 && words.HasSuffix(input, "teuse") {
		input = input[0 : inputLen-2]
		inputLen = len(input)
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 6 && words.HasSuffix(input, "teur") {
		input = input[0 : inputLen-1]
		inputLen = len(input)
		input[inputLen-1] = 'r'
		return norm(input)
	}

	if inputLen > 5 && words.HasSuffix(input, "euse") {
		return norm(input[0 : inputLen-2])
	}

	if inputLen > 8 && words.HasSuffix(input, "ere") {
		return norm(input[0 : inputLen-1])
	}

	if inputLen > 7 && words.HasSuffix(input, "ive") {
		input = input[0 : inputLen-1]
		inputLen = len(input)
		input[inputLen-1] = 'f'
		return norm(input)
	}

	if inputLen > 4 &&
		(words.HasSuffix(input, "folle") ||
			words.HasSuffix(input, "molle")) {
		input = input[0 : inputLen-2]
		inputLen = len(input)
		input[inputLen-1] = 'u'
		return norm(input)
	}

	if inputLen > 9 && words.HasSuffix(input, "nnelle") {
		return norm(input[0 : inputLen-5])
	}

	if inputLen > 9 && words.HasSuffix(input, "nnel") {
		return norm(input[0 : inputLen-3])
	}

	if inputLen > 4 && words.HasSuffix(input, "ete") {
		input = input[0 : inputLen-1]
		inputLen = len(input)
	}

	if inputLen > 8 && words.HasSuffix(input, "ique") {
		input = input[0 : inputLen-4]
		inputLen = len(input)
	}

	if inputLen > 8 && words.HasSuffix(input, "esse") {
		return norm(input[0 : inputLen-3])
	}

	if inputLen > 7 && words.HasSuffix(input, "inage") {
		return norm(input[0 : inputLen-3])
	}

	if inputLen > 9 && words.HasSuffix(input, "isation") {
		input = input[0 : inputLen-7]
		inputLen = len(input)
		if inputLen > 5 && words.HasSuffix(input, "ual") {
			input[inputLen-2] = 'e'
		}
		return norm(input)
	}

	if inputLen > 8 && words.HasSuffix(input, "ation") {
		return norm(input[0 : inputLen-5])
	}

	if inputLen > 8 && words.HasSuffix(input, "ition") {
		return norm(input[0 : inputLen-5])
	}

	return norm(input)

}

// once leaves one of each letter that follows itself.
func once(input []rune) []rune {
	return slices.CompactFunc(input, func(a, b rune) bool { return a == b && letters.IsLetter(a) })
}

func norm(input []rune) []rune {

	if len(input) > 4 {
		input = once(input)
	}

	if len(input) > 4 && words.HasSuffix(input, "ie") {
		input = input[0 : len(input)-2]
	}

	if len(input) > 4 {
		if input[len(input)-1] == 'r' {
			input = input[0 : len(input)-1]
		}
		if input[len(input)-1] == 'e' {
			input = input[0 : len(input)-1]
		}
	}

	return input
}

var articles = words.Set("l", "m", "t", "qu", "n", "s", "j", "d", "c", "jusqu", "quoiqu", "lorsqu", "puisqu")
