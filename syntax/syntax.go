// SPDX-License-Identifier: Apache-2.0

// Package syntax reads what people type into a search box:
//
//	diving watch            both words
//	"diving watch"          the words side by side, in this order
//	-quartz                 not this word; also -"rose gold" and -brand:Rolex
//	steel OR gold           either; also steel | gold
//	div*                    words that begin like this
//	brand:Rolex             in one field; also brand:"Patek Philippe" and brand:Ro*
//
// No text is an error. What does not follow the syntax is words to look for.
//
// [Parse] splits a text into parts, and [Search.Query] joins what the program looks for
// in each. So the program decides which fields there are, where words are looked for and
// what they weigh. SYNTAX.md in this repository is a guide.
package syntax

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/inside"
)

// Search is a text that someone typed. A document needs one part of each group. Most
// groups have only one, and OR makes larger ones.
type Search [][]Part

// Part is one thing to look for, or to leave out.
type Part struct {
	// Text is what to look for, without its quotes, minus, star and field. It is never
	// empty.
	Text string
	// Field is the field to look in, spelt as Parse was given it, or empty.
	Field string
	// Quoted says that Text was in quotes. Without a field, that asks for a phrase.
	Quoted bool
	// Not says to leave out what has this. [Search.Query] sees to it.
	Not bool
	// Begins says that a star asks for everything that begins with Text. A phrase can have
	// one too, but no query does that, so it is best to ignore it there.
	Begins bool
	// Open says that the whole text ends here, so whoever typed it may not have
	// finished: a word without a space after it, or quotes that nothing closes. It is
	// never set with Not, which would leave out too much for a moment.
	Open bool
}

// Parse splits a text into its parts. fields are the names that can stand before a
// colon, in small or large letters. Any other name is part of the word, so "12:30" and
// "https://example.com" are safe. A name with a space or a colon in it never matches.
func Parse(text string, fields ...string) Search {
	var s Search
	either := false // whether an OR came just before
	capitals := inCapitals(text)
	for quoted := false; ; { // whether the text goes on right after a quotation
		next := strings.TrimLeftFunc(text, unicode.IsSpace)
		if next == "" {
			return s
		}
		glued := quoted && len(next) == len(text)
		text = next
		bar, isBar := cutSign(text, "|")
		or, isOr := cutSign(text, "OR")
		if isOr = isOr && !capitals && !glued; isBar || isOr {
			rest := cmp.Or(bar, or)
			between := len(s) > 0 && !either && strings.ContainsFunc(rest, func(r rune) bool { return !unicode.IsSpace(r) })
			if isBar || between {
				either, text, quoted = either || between, rest, false
				continue
			}
		}
		var p Part
		p, text = parsePart(text, glued, fields)
		if quoted = p.Quoted; p.Text == "" {
			continue
		}
		if either {
			s[len(s)-1] = append(s[len(s)-1], p)
		} else {
			s = append(s, []Part{p})
		}
		either = false
	}
}

// inCapitals reports whether all of a text is in capitals, not only its ORs. Then an OR
// is a word like the others, such as gold in "BAGUE OR ROSE".
func inCapitals(text string) bool {
	others := strings.Join(slices.DeleteFunc(strings.Fields(text), func(w string) bool { return w == "OR" }), "")
	return strings.ContainsFunc(others, unicode.IsUpper) && !strings.ContainsFunc(others, unicode.IsLower)
}

// cutSign returns what follows a sign that is a word of its own at the beginning of a text.
func cutSign(text, sign string) (rest string, ok bool) {
	rest, ok = strings.CutPrefix(text, sign)
	if !ok || !beforeSpace(rest) {
		return "", false
	}
	return rest, true
}

// beforeSpace reports whether a text begins with a space, or is empty.
func beforeSpace(text string) bool {
	r, _ := utf8.DecodeRuneInString(text)
	return text == "" || unicode.IsSpace(r)
}

// parsePart reads the part that a text begins with, and returns the rest. The part has
// no Text if there is nothing in its quotes. glued says that there is no space before it.
func parsePart(text string, glued bool, fields []string) (p Part, rest string) {
	// "--flag" is a word, and so are a minus on its own and the end of "steel"-grey.
	if text[0] == '-' && !glued && !beforeSpace(text[1:]) && text[1] != '-' {
		p.Not, text = true, text[1:]
	}
	first, size := utf8.DecodeRuneInString(text)
	if closing(first) == "" { // or it could be a very long text, looked through for each quotation
		at := strings.IndexFunc(text, func(r rune) bool { return r == ':' || unicode.IsSpace(r) })
		if at >= 0 && text[at] == ':' && !beforeSpace(text[at+1:]) {
			for _, f := range fields {
				if strings.EqualFold(f, text[:at]) {
					p.Field, text = f, text[at+1:]
					first, size = utf8.DecodeRuneInString(text)
					break
				}
			}
		}
	}
	if closing(first) != "" {
		p.Quoted, text = true, text[size:]
		end := strings.IndexAny(text, closing(first))
		if end < 0 {
			p.Text, p.Open = strings.TrimSpace(text), !p.Not
			return p, ""
		}
		_, size := utf8.DecodeRuneInString(text[end:])
		p.Text, rest = strings.TrimSpace(text[:end]), text[end+size:]
		rest, p.Begins = strings.CutPrefix(rest, "*")
		return p, rest
	}
	word := text
	if at := strings.IndexFunc(text, unicode.IsSpace); at >= 0 {
		word, rest = text[:at], text[at:]
	}
	p.Text, p.Open = word, rest == "" && !p.Not
	if stem := strings.TrimRight(word, "*"); stem != "" && stem != word {
		p.Text, p.Begins, p.Open = stem, true, false
	}
	return p, rest
}

// closing returns what can close a quotation that begins with r, or nothing if none
// does. Phones and word processors turn plain quotes into others.
func closing(r rune) string {
	switch r {
	case '"', '“', '”', '„':
		return `"“”`
	case '«':
		return "»"
	}
	return ""
}

// Query joins what ask returns for each part. Documents need every group, and scores add
// up. Query leaves out what the parts with Not find, so ask can treat them as any other.
//
// A part whose text comes to no words, such as "the" in English, asks for nothing, and so
// does -the. If the search has nothing else, or only parts to leave out, it finds nothing, as
// in [goardex.TextField.Match]. A search without parts matches everything, and a group without
// any is passed over.
func (s Search) Query(ask func(Part) goardex.Query) goardex.Query {
	var all, without []goardex.Query
	var wordless, unwanted []goardex.Query // what comes to no words, and that with a Not
	for _, group := range s {
		var either []goardex.Query
		wanted := false // whether some part has words and no Not
		for _, p := range group {
			q := ask(p)
			switch {
			case inside.Wordless(q) && p.Not:
				unwanted = append(unwanted, q)
			case inside.Wordless(q):
				wordless = append(wordless, q)
			case p.Not:
				either = append(either, goardex.Not(q.Filter()).Score(0))
			default:
				either, wanted = append(either, q), true
			}
		}
		if len(either) == 0 {
			continue
		}
		q := either[0]
		if len(either) > 1 {
			q = goardex.Any(either...)
		}
		if wanted || len(either) > 1 {
			all = append(all, q)
		} else {
			without = append(without, q)
		}
	}
	if len(all) == 0 {
		all = wordless
	}
	if len(all)+len(without) == 0 {
		all = unwanted
	}
	return goardex.All(append(all, without...)...)
}
