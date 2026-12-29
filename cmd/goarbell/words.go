// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/cmd/internal/lang"
	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/syntax"
)

// The words of a page go into one of the text fields, by its language. What finds them is as
// in goardex build, so a page matches the wishes whose search would find it.

// otherWords has the words of pages in the languages without an analyser of their own.
const otherWords = "other"

// wordings are the languages that have text fields.
var wordings = append(slices.DeleteFunc(lang.Names(), func(name string) bool { return wordingOf(name) != name }), otherWords)

// wordingOf returns the language whose text fields have the words of a page. The three names
// of Norwegian share theirs.
func wordingOf(tag string) string {
	switch base := lang.Base(tag); {
	case base == "nb" || base == "nn":
		return "no"
	case slices.Contains(lang.Names(), base):
		return base
	}
	return otherWords
}

// textField is a field for the words of pages, and asks says whether it is for those of a
// query.
func textField(prefix, wording string, asks bool) goardex.TextField {
	l := lang.Of(wording)
	if asks {
		l = lang.Asking(l)
	} else {
		l = lang.WithLetters(l)
	}
	return goardex.Text(prefix+wording, l.Analyzer)
}

// A page in fr-CH is for those who want French, and a page that says only French is for
// those who want fr-CH. A page in fr-FR is not. So a page has every language that its own is a
// form of, and what it says itself also with a star, which stands for all of its forms.

func languagesOfPage(tag string) []string {
	out := []string{tag + "-*"}
	for ; tag != ""; tag = shorter(tag) {
		out = append(out, tag)
	}
	return out
}

func languagesOfWish(tag string) []string {
	out := []string{tag}
	for tag = shorter(tag); tag != ""; tag = shorter(tag) {
		out = append(out, tag+"-*")
	}
	return out
}

// shorter is "zh-hant" for "zh-hant-hk", and nothing for "zh".
func shorter(tag string) string { return tag[:max(strings.LastIndexByte(tag, '-'), 0)] }

// titleName can stand before a colon in a query, like the names of facets.
const titleName = "title"

// isFacet reports whether a part asks for a value of a facet. As in goardex, one that is
// called title has its name to itself only in filters.
func isFacet(p syntax.Part) bool { return p.Field != "" && p.Field != titleName }

// search turns the query of a wish into filters, all of which a page needs.
func (p *plan) search(query, tag string) ([]goardex.Filter, error) {
	// Parts that ask only for facets are the same in every language, so they are asked once.
	var facets, words syntax.Search
	needsWords := false
	for _, group := range syntax.Parse(query, append([]string{titleName}, p.facets...)...) {
		for _, part := range group {
			if part.Begins && (isFacet(part) || !part.Quoted) {
				return nil, fmt.Errorf("%q: a wish cannot have a word that is not finished, so leave out the star", part.Text+"*")
			}
			p.noteName(part)
		}
		if slices.ContainsFunc(group, func(part syntax.Part) bool { return !isFacet(part) }) {
			needsWords = true
		} else {
			facets = append(facets, group)
			group = []syntax.Part{{Field: asked, Not: len(group) == 1 && group[0].Not}}
		}
		words = append(words, group)
	}
	var all []goardex.Filter
	if len(facets) > 0 {
		all = append(all, facets.Query(p.ofFacet).Filter())
	}
	if !needsWords {
		return all, nil
	}

	in := p.wordings
	if tag != "" {
		in = []string{wordingOf(tag)}
	} else if len(p.languages) > 0 {
		all = append(all, language.In(p.languages...))
	}
	found := false
	for _, wording := range in {
		text := textField(textPrefix, wording, true)
		p.declare(text)
		q := words.Query(func(part syntax.Part) goardex.Query { return p.ofWords(wording, part) })
		found = found || !inside.Wordless(q)
		filter := q.Filter()
		if tag == "" { // a page has words in one language, and needs these only there
			filter = goardex.Or(filter, goardex.Not(text.Has()))
		}
		all = append(all, filter)
	}
	if !found {
		return nil, fmt.Errorf("%q has no words to look for, only very common or very long ones", query)
	}
	return all, nil
}

// asked is in place of the facets that search has asked for already. Without them, a query
// such as "tags:steel the" would seem to have no more than a very common word.
const asked = ":"

// ofFacet asks for a value of a facet, in small or large letters.
func (p *plan) ofFacet(part syntax.Part) goardex.Query {
	f := goardex.Keyword(lowerPrefix + part.Field)
	p.declare(f)
	return f.In(strings.ToLower(part.Text)).Score(0)
}

// ofWords asks for a part of a query in the pages of one language. It does what part does in
// goardex, where a page has its title, description and content in fields of their own.
func (p *plan) ofWords(wording string, part syntax.Part) goardex.Query {
	switch {
	case part.Field == asked && part.Not:
		return language.In().Score(0) // which no page has, so all do without
	case part.Field == asked:
		return goardex.Everything(0)
	case isFacet(part):
		return p.ofFacet(part)
	}
	f := textField(textPrefix, wording, true)
	if part.Field == titleName {
		f = textField(titlePrefix, wording, true)
		p.declare(f)
	}
	if part.Quoted && !part.Open {
		return f.Phrase(part.Text)
	}
	return f.MatchAll(part.Text)
}

// noteName says so if a word looks like a facet that nobody has named, because goardex may
// know that facet from its pages.
func (p *plan) noteName(part syntax.Part) {
	name, value, ok := strings.Cut(part.Text, ":")
	if !ok || part.Field != "" || part.Quoted || value == "" || strings.HasPrefix(value, "//") || p.noted[name] {
		return
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r < 'A' || r > 'z' }) || name == "" {
		return
	}
	if p.noted == nil {
		p.noted = map[string]bool{}
	}
	p.noted[name] = true
	p.notes = append(p.notes, fmt.Sprintf("%q is taken for words. If %s is a facet, say -facets %[2]s", part.Text, name))
}
