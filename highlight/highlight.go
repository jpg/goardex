// SPDX-License-Identifier: Apache-2.0

// Package highlight shows where a text has what a query looked for.
//
// An index does not have the texts, so the program supplies them, from wherever it
// keeps them. Each is turned into words again, as when it was added. So what is marked
// is what the search looks for: words with other endings, words that begin like an
// unfinished one, and words that are like one with typing errors. If the query needs
// several words, each is marked, also in a text that does not have them all.
package highlight

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/internal/phrase"
)

// Piece is a part of a text. To show pieces on a web page, escape the text of each.
type Piece struct {
	Text  string `json:"text"`
	Match bool   `json:"match,omitempty"` // whether the query looked for it
}

// Highlighter knows what one query looks for. It is for one goroutine at a time.
type Highlighter struct {
	looks  []inside.Look
	ids    [][]int // of the terms of each look; a word has the same one in all but phrases
	next   int     // how many ids there are
	tokens []analysis.Token
	finder phrase.Finder
}

// New prepares to mark what q looks for. That is the words of its texts, but not what
// its filters ask for or it excludes. A part of a query that a search would refuse marks
// nothing.
func New(q goardex.Query) *Highlighter {
	h := &Highlighter{looks: inside.Looks(q)}
	words := map[string]int{}
	for _, l := range h.looks {
		ids := make([]int, len(l.Terms))
		for i, t := range l.Terms {
			id, ok := words[t.Word]
			if own := t.Like != nil || len(l.Order) > 0; own || !ok {
				id, h.next = h.next, h.next+1
				if !own {
					words[t.Word] = id
				}
			}
			ids[i] = id
		}
		h.ids = append(h.ids, ids)
	}
	return h
}

// Mark returns the whole of a text of this field, in pieces. It suits a title.
//
// Of a phrase, it marks only words that are in one. Fields of a
// [goardex.MultilingualField] come from its In.
func (h *Highlighter) Mark(field goardex.TextField, text string) []Piece {
	return pieces(text, h.find(field, text), 0, len(text))
}

// Option changes what Extract does.
type Option func(*options)

type options struct{ length int }

// Length says about how many bytes of the text an extract has. Without it there are
// 200.
func Length(bytes int) Option { return func(o *options) { o.length = max(bytes, 1) } }

// Extract returns a part of a text of this field, in pieces: the part that has the most
// different words that the query looks for, and the first of those. If it has none, that
// is the beginning.
//
// It cuts between words, unless one alone is too long, and begins with a sentence if one
// is near. Where it leaves something out, there is a piece with "…".
func (h *Highlighter) Extract(field goardex.TextField, text string, opts ...Option) []Piece {
	o := options{length: 200}
	for _, set := range opts {
		if set != nil {
			set(&o)
		}
	}
	found := h.find(field, text)
	from, to := h.best(text, found, o.length)
	return pieces(text, found, from, to)
}

// place is where a term is in a text.
type place struct{ from, to, id int }

// find returns every place of every term, in the text's order. A word can be there for
// several terms.
func (h *Highlighter) find(field goardex.TextField, text string) []place {
	fields, _ := inside.Fields(field) // which never fails for a text field
	analyzer := fields[0].Analyzer
	asked := func(l inside.Look) bool { // a search refuses a field with another analyser
		return l.Field == field.Name() && l.Analyzer.Name() == analyzer.Name() && l.Analyzer.Version() == analyzer.Version()
	}
	if analyzer == nil || !slices.ContainsFunc(h.looks, asked) {
		return nil
	}
	h.tokens = analyzer.Analyze(h.tokens[:0], []byte(text))
	defer func() { clear(h.tokens) }() // which would hold on to a long text
	h.tokens = slices.DeleteFunc(h.tokens, func(t analysis.Token) bool { return len(t.Word) > inside.MostWord })
	slices.SortStableFunc(h.tokens, func(a, b analysis.Token) int { return cmp.Compare(a.Position, b.Position) })
	var found []place
	for i, l := range h.looks {
		if !asked(l) {
			continue
		}
		in := make([][]int, len(l.Terms)) // which tokens each term is
		for n, t := range h.tokens {
			for j, term := range l.Terms {
				if term.Like != nil && term.Like(t.Word) || term.Like == nil && term.Word == string(t.Word) {
					in[j] = append(in[j], n)
				}
			}
		}
		if len(l.Order) > 0 {
			in = h.phrases(l, in)
		}
		for j, tokens := range in {
			for _, n := range tokens {
				found = append(found, place{h.tokens[n].Start, h.tokens[n].End, h.ids[i][j]})
			}
		}
	}
	slices.SortFunc(found, func(a, b place) int {
		return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(b.to, a.to), cmp.Compare(a.id, b.id))
	})
	return found
}

// phrases leaves only the tokens that are in a phrase.
func (h *Highlighter) phrases(l inside.Look, in [][]int) [][]int {
	at := make([][]uint32, len(in))
	for j, tokens := range in {
		for _, n := range tokens {
			at[j] = append(at[j], uint32(h.tokens[n].Position))
		}
	}
	has := make([][]bool, len(in)) // a token can be in many phrases, if words repeat
	for j, tokens := range in {
		has[j] = make([]bool, len(tokens))
	}
	h.finder.Each(l.Order, at, l.Near, func(places []int) {
		for i, w := range l.Order {
			has[w.List][places[i]] = true
		}
	})
	out := make([][]int, len(in))
	for j, tokens := range in {
		for i, n := range tokens {
			if has[j][i] {
				out[j] = append(out[j], n)
			}
		}
	}
	return out
}

// best chooses the part of a text with the most different terms, and the first of those.
func (h *Highlighter) best(text string, found []place, long int) (from, to int) {
	if len(text) <= long {
		return 0, len(text)
	}
	before := long / 5
	most, last := 0, 0 // how many different terms the best part has, and where the last ends
	counts, different := make([]int, h.next), 0
	next := 0 // found[i:next] fit into one part
	for i, first := range found {
		for room := max(0, first.from-before) + long; next < len(found) && found[next].to <= room; next++ {
			if counts[found[next].id]++; counts[found[next].id] == 1 {
				different++
			}
		}
		if next == i { // it does not fit alone
			next++
			continue
		}
		if different > most {
			most, from, last = different, first.from, 0
			for _, f := range found[i:next] {
				last = max(last, f.to)
			}
		}
		if counts[first.id]--; counts[first.id] == 0 {
			different--
		}
	}
	if most == 0 && len(found) > 0 { // a word that is longer than the extract
		from = found[0].from
	}
	start := begin(text, from, before)
	return start, end(text, from, last, start+long)
}

// begin is where to begin, up to before in front of from: with a sentence if one is near,
// or with a word.
func begin(text string, from, before int) int {
	at := max(0, from-before)
	if at == 0 {
		return 0
	}
	if i := strings.LastIndex(text[at:from], ". "); i >= 0 {
		return at + i + 2
	}
	if i := strings.IndexFunc(text[at:from], unicode.IsSpace); i >= 0 {
		_, size := utf8.DecodeRuneInString(text[at+i:])
		return at + i + size
	}
	for ; at < from; at++ {
		if r, _ := utf8.DecodeRuneInString(text[at:]); between(text, at) && inWord(r) {
			break
		}
	}
	return at
}

// end is where to stop, not after to: between words, but not before last, where the last
// match ends.
func end(text string, from, last, to int) int {
	if to >= len(text) {
		return len(text)
	}
	from = max(from, last)
	for at := to; at > from; at-- {
		if !between(text, at) {
			continue
		}
		// Without the space, and a dash or bracket that nothing follows.
		if s := strings.TrimRightFunc(text[from:at], func(r rune) bool { return unicode.In(r, unicode.White_Space, unicode.Pd, unicode.Ps, unicode.Pi) }); s != "" {
			return from + len(s)
		}
	}
	if last > 0 {
		return last
	}
	for to < len(text) && !utf8.RuneStart(text[to]) {
		to++
	}
	return to
}

// between reports whether a text can be cut at a place that is not one of its ends. That
// is not between two letters, but some languages write their words without spaces.
func between(text string, at int) bool {
	if !utf8.RuneStart(text[at]) {
		return false
	}
	before, _ := utf8.DecodeLastRuneInString(text[:at])
	after, _ := utf8.DecodeRuneInString(text[at:])
	const joiner = '\u200d'
	if unicode.IsMark(after) || after == joiner || before == joiner {
		return false
	}
	return !inWord(before) || !inWord(after) || unicode.In(before, unspaced...) || unicode.In(after, unspaced...)
}

var unspaced = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana}

func inWord(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '\'' || r == '’'
}

// pieces cuts a part of a text where the words begin and end.
func pieces(text string, found []place, from, to int) []Piece {
	var out []Piece
	add := func(s string, match bool) {
		if s != "" {
			out = append(out, Piece{s, match})
		}
	}
	if from > 0 {
		add("… ", false)
	}
	at, begin, end := from, from, from // the text up to at is in out, and begin to end is a match that is not
	for _, f := range found {
		if f.from < from || f.to > to {
			continue
		}
		if f.from >= end { // or it shares letters with the last one
			add(text[at:begin], false)
			add(text[begin:end], true)
			at, begin = end, f.from
		}
		end = max(end, f.to)
	}
	add(text[at:begin], false)
	add(text[begin:end], true)
	add(text[end:to], false)
	if to < len(text) {
		add(" …", false)
	}
	return out
}
