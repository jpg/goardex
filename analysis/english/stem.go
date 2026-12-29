// SPDX-License-Identifier: Apache-2.0

package english

import (
	"strings"

	"github.com/jpg/goardex/analysis/internal/words"
)

// The rules are those of the English stemmer of Snowball 3.1, Copyright (c) 2001,
// Dr Martin Porter, and (c) 2002, Richard Boulton, under the 3-clause BSD licence. See
// NOTICE and https://snowballstem.org/algorithms/english/stemmer.html.

// whole are words that the rules would get wrong.
var whole = map[string]string{
	"skis": "ski", "skies": "sky", "idly": "idl", "gently": "gentl", "ugly": "ugli", "early": "earli",
	"only": "onli", "singly": "singl", "sky": "sky", "news": "news", "howe": "howe", "atlas": "atlas",
	"cosmos": "cosmos", "bias": "bias", "andes": "andes",
}

// beginnings are where the first region of a word ends, if it begins so.
var beginnings = []string{"arsen", "commun", "emerg", "gener", "inter", "later", "organ", "past", "univers"}

// ending is what takes the place of an ending.
type ending struct{ from, to string }

// In each list, an ending comes before those that it ends in.
var (
	derived = []ending{
		{"ational", "ate"}, {"ization", "ize"}, {"iveness", "ive"}, {"fulness", "ful"}, {"ousness", "ous"},
		{"biliti", "ble"}, {"lessli", "less"}, {"tional", "tion"},
		{"fulli", "ful"}, {"ousli", "ous"}, {"entli", "ent"}, {"aliti", "al"}, {"iviti", "ive"}, {"alism", "al"}, {"ation", "ate"}, {"ogist", "og"},
		{"anci", "ance"}, {"enci", "ence"}, {"abli", "able"}, {"alli", "al"}, {"izer", "ize"}, {"ator", "ate"},
		{"bli", "ble"}, {"ogi", "og"}, {"li", ""},
	}
	more = []ending{
		{"ational", "ate"}, {"tional", "tion"}, {"icate", "ic"}, {"ative", ""}, {"alize", "al"}, {"iciti", "ic"},
		{"ical", "ic"}, {"ness", ""}, {"ful", ""},
	}
	last = []string{
		"ement", "ment", "ance", "ence", "able", "ible", "ant", "ent", "ism", "ate", "iti", "ous", "ive", "ize", "ion", "al", "er", "ic",
	}
)

func stem(word []rune) []rune {
	if s, ok := whole[string(word)]; ok {
		return []rune(s)
	}
	if len(word) < 3 {
		return word
	}
	// A y that is a consonant is written Y until the end.
	for i, r := range word {
		if r == 'y' && (i == 0 || vowel(word[i-1])) {
			word[i] = 'Y'
		}
	}
	// Most endings are only taken off in one of two regions: r1 is what follows the
	// first consonant after a vowel, and r2 is the same again in r1.
	r1 := region(word, 0)
	for _, b := range beginnings {
		if strings.HasPrefix(string(word), b) {
			r1 = len(b)
		}
	}
	r2 := region(word, r1)

	word = plural(word)
	word = past(word, r1)
	if n := len(word); n > 2 && (word[n-1] == 'y' || word[n-1] == 'Y') && !vowel(word[n-2]) {
		word[n-1] = 'i'
	}
	word = change(word, derived, r1, r2)
	word = change(word, more, r1, r2)
	for _, end := range last {
		if words.HasSuffix(word, end) {
			n := len(word) - len(end)
			if n >= r2 && (end != "ion" || word[n-1] == 's' || word[n-1] == 't') {
				word = word[:n]
			}
			break
		}
	}
	switch n := len(word) - 1; {
	case word[n] == 'e' && (n >= r2 || n >= r1 && !short(word[:n])),
		word[n] == 'l' && n >= r2 && word[n-1] == 'l':
		word = word[:n]
	}

	for i, r := range word {
		if r == 'Y' {
			word[i] = 'y'
		}
	}
	return word
}

func vowel(r rune) bool { return strings.ContainsRune("aeiouy", r) }

func hasVowel(word []rune) bool {
	for _, r := range word {
		if vowel(r) {
			return true
		}
	}
	return false
}

// region is what follows the first consonant after a vowel.
func region(word []rune, from int) int {
	for i := from + 1; i < len(word); i++ {
		if vowel(word[i-1]) && !vowel(word[i]) {
			return i + 1
		}
	}
	return len(word)
}

// short says whether a word ends in a short syllable, as "hop" and "at" do.
func short(word []rune) bool {
	n := len(word)
	switch {
	case words.HasSuffix(word, "past"): // so that "pasting" is not "past"
		return true
	case n < 2 || vowel(word[n-1]) || !vowel(word[n-2]):
		return false
	case n == 2:
		return true
	}
	return !vowel(word[n-3]) && !strings.ContainsRune("wxY", word[n-1])
}

func plural(word []rune) []rune {
	n := len(word)
	switch {
	case words.HasSuffix(word, "sses"):
		return word[:n-2]
	case words.HasSuffix(word, "ied"), words.HasSuffix(word, "ies"):
		if n > 4 {
			return word[:n-2]
		}
		return word[:n-1]
	case words.HasSuffix(word, "ss"), words.HasSuffix(word, "us"):
		return word
	case word[n-1] == 's' && hasVowel(word[:n-2]):
		return word[:n-1]
	}
	return word
}

func past(word []rune, r1 int) []rune {
	var before []rune
	for _, end := range []string{"eedly", "ingly", "edly", "eed", "ing", "ed"} {
		if !words.HasSuffix(word, end) {
			continue
		}
		before = word[:len(word)-len(end)]
		switch end {
		case "eed", "eedly":
			switch string(before) {
			case "succ", "proc", "exc":
				return word
			}
			if len(before) >= r1 {
				return word[:len(before)+2]
			}
			return word
		case "ing":
			if len(before) == 2 && before[1] == 'y' && !vowel(before[0]) { // "dying"
				return append(before[:1], 'i', 'e')
			}
			switch string(before) {
			case "even", "cann", "inn", "earr", "herr", "out":
				return word
			}
		}
		break
	}
	if !hasVowel(before) {
		return word
	}
	n := len(before)
	switch {
	case words.HasSuffix(before, "at"), words.HasSuffix(before, "bl"), words.HasSuffix(before, "iz"):
		return append(before, 'e')
	case n > 1 && before[n-1] == before[n-2] && strings.ContainsRune("bdfgmnprt", before[n-1]):
		if n == 3 && strings.ContainsRune("aeo", before[0]) { // "adding"
			return before
		}
		return before[:n-1]
	case n == r1 && short(before):
		return append(before, 'e')
	}
	return before
}

// change replaces the longest ending there is, if it is in r1.
func change(word []rune, list []ending, r1, r2 int) []rune {
	for _, e := range list {
		if !words.HasSuffix(word, e.from) {
			continue
		}
		n := len(word) - len(e.from)
		switch {
		case n < r1,
			e.from == "ative" && n < r2,
			e.from == "ogi" && word[n-1] != 'l',
			e.from == "li" && !strings.ContainsRune("cdeghkmnrt", word[n-1]):
			return word
		}
		return append(word[:n], []rune(e.to)...)
	}
	return word
}
