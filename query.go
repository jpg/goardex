// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/phrase"
)

// Query says which documents match and how well. The zero Query matches every
// document, with a score of 0.
type Query struct{ node *queryNode }

type queryOp uint8

const (
	matchOp queryOp = iota
	phraseOp
	anyOp
	allOp
	optionalOp // the first of kids must match
	scoreOp    // filter, with a score
)

type queryNode struct {
	op      queryOp
	weight  float64
	field   TextField
	text    string
	atLeast int  // of the different words; everyWord for all
	typing  bool // whether the last word can be the beginning of one
	inside  bool // whether each word can be a part of one
	fuzzy   int  // how many mistakes a word can have
	near    int  // how many more words a phrase can have among its own
	// own, if set, is the analyser of the text's own language, which is not the
	// field's. Words that it leaves out are not looked for.
	own    analysis.Analyzer
	inTurn []TextField // if set, a document needs the kid of the first of these that it has
	kids   []Query
	filter Filter
	score  float64
	err    error
}

const everyWord = -1 // which nobody can ask for as a number

// Filter says which documents to admit. It scores nothing. The zero Filter
// admits every document.
type Filter struct{ node *filterNode }

type filterOp uint8

const (
	inOp filterOp = iota
	prefixOp
	rangeOp
	oneOfOp // of numbers
	areaOp
	hasOp
	andOp
	orOp
	notOp
	docsOp
	bitmapOp
	asFilterOp
)

type filterNode struct {
	op        filterOp
	field     Field
	values    []string
	low, high limit
	numbers   []number
	err       error // of numbers
	area      *globe.Area
	kids      []Filter
	docs      []Doc
	bitmap    *goaring.Bitmap
	query     Query
}

// Match finds the documents with any of the text's words, and scores them with
// BM25. Text without words matches nothing. A word that the text repeats counts
// each time.
func (f TextField) Match(text string) Query { return f.MatchAtLeast(1, text) }

// MatchAll is Match for documents with every one of the words.
func (f TextField) MatchAll(text string) Query { return f.match(everyWord, text) }

// MatchAtLeast is Match for documents with at least n different words of the
// text. If the text has fewer than that, nothing matches. An n below 1 means 1.
func (f TextField) MatchAtLeast(n int, text string) Query {
	return f.match(max(n, 1), text)
}

func (f TextField) match(atLeast int, text string) Query {
	return Query{&queryNode{op: matchOp, weight: 1, field: f, text: text, atLeast: atLeast}}
}

// MatchPrefix is MatchAll for a text that someone is still typing. If the text
// ends in the middle of a word, or just after it, every word that begins like
// that will do. So "diving wat" finds what has "diving" and "watch", or "diving"
// and "water".
//
// The words that begin alike score as if they were one word. To favour
// documents with the very word, add f.Match(text) with [Query.Optional].
func (f TextField) MatchPrefix(text string) Query {
	q := f.MatchAll(text)
	q.node.typing = true
	return q
}

// MatchInside is MatchAll for parts of words: every word that has one of the text's
// words anywhere in it will do for that one. So "leph" finds what has "elephant".
// [Query.Fuzzy] does not change it.
//
// The words that have the same part score as if they were one word. The text goes
// through the analyser, so this suits a field whose analyser leaves endings alone.
//
// It reads every word of the field, unless the field has [TextField.WithParts]. For one
// letter alone it always does.
func (f TextField) MatchInside(text string) Query {
	q := f.MatchAll(text)
	q.node.inside = true
	return q
}

// Phrase finds the documents with the text's words side by side and in this order.
// The field needs positions: see [TextField.WithPositions]. Otherwise a search
// returns [ErrNoPositions].
//
// The words go through the analyser, as in Match (see [analysis.Phraser] for one that
// splits phrases in another way), so "diving watches" can find
// "diving watch". A word that the analyser leaves out keeps its place: any one word
// can be there. A phrase never goes from one value of the field to the next. Text
// without words matches nothing.
//
// A phrase scores as if it were one word, as rare as its words are together. To
// favour documents with the phrase and still find the others, use
// f.Match(text).Optional(f.Phrase(text)).
func (f TextField) Phrase(text string) Query {
	return Query{&queryNode{op: phraseOp, weight: 1, field: f, text: text}}
}

// Near returns q in which phrases can have up to this many more words among their
// own, which is from 0 to 1,000. The order stays. If the analyser leaves out many words
// in a row, there is less room: those, the next word and the words among them come to
// at most 1,023.
func (q Query) Near(words int) Query {
	return q.each(func(n *queryNode) {
		if words < 0 || words > phrase.MostNear {
			n.err = fmt.Errorf("goardex: a phrase can allow from 0 to %d more words", phrase.MostNear)
		}
		n.near = words
	})
}

// each returns q with a change to it and to every query in it.
func (q Query) each(change func(*queryNode)) Query {
	if q.node == nil {
		return q
	}
	n := *q.node
	change(&n)
	n.kids = nil
	for _, k := range q.node.kids {
		n.kids = append(n.kids, k.each(change))
	}
	return Query{&n}
}

// Fuzzy returns q in which the words can have typing errors: up to this many
// each, which is 0, 1 or 2, and no more than one for every four characters. So
// f.Match("kuberentes").Fuzzy(2) finds what has "kubernetes".
//
// An added, dropped or changed character is one mistake, and so are two neighbours
// that changed places. With an analyser that takes off endings, the words are
// compared without them, and one mistake in an ending is forgiven too. All the words
// that are alike score as if they were one word, whether they are spelt right or not.
// So it is best for words that no document has.
//
// Phrases stay as they are. It passes over words that cannot be alike, but still reads
// many, so it takes longer than other queries, above all with two mistakes.
func (q Query) Fuzzy(mistakes int) Query {
	return q.each(func(n *queryNode) {
		if mistakes < 0 || mistakes > 2 {
			n.err = errors.New("goardex: a query can forgive 0, 1 or 2 mistakes")
		}
		n.fuzzy = mistakes
	})
}

// Match finds the documents with any of the text's words, looking at each
// document in one language: the first of these that it has a text in. So
//
//	title.Match("directeur de boutique", french, english)
//
// looks in the French title of the documents that have one, and in the English
// title of the others.
//
// The text itself is in the first language. A word that this language leaves
// out, such as "de" in French, is left out of the others too, where it may be
// rare and so score highly. If that leaves nothing, the others look for every
// word. A language that the field does not have is passed over, but the first
// still says which words to leave out.
//
// To look at every language of a document, join the queries of [MultilingualField.In]
// with [Any].
func (f MultilingualField) Match(text string, first Language, then ...Language) Query {
	return f.MatchAtLeast(1, text, first, then...)
}

// MatchAll is Match for documents with every one of the words.
func (f MultilingualField) MatchAll(text string, first Language, then ...Language) Query {
	return f.match(func(in TextField) Query { return in.MatchAll(text) }, first, then)
}

// MatchAtLeast is Match for documents with at least n different words of the
// text. If the text has fewer than that, nothing matches. An n below 1 means 1.
func (f MultilingualField) MatchAtLeast(n int, text string, first Language, then ...Language) Query {
	return f.match(func(in TextField) Query { return in.MatchAtLeast(n, text) }, first, then)
}

// MatchPrefix is MatchAll for a text that someone is still typing, whose last word
// can be the beginning of one. See [TextField.MatchPrefix].
func (f MultilingualField) MatchPrefix(text string, first Language, then ...Language) Query {
	return f.match(func(in TextField) Query { return in.MatchPrefix(text) }, first, then)
}

// MatchInside is MatchAll for parts of words. See [TextField.MatchInside].
func (f MultilingualField) MatchInside(text string, first Language, then ...Language) Query {
	return f.match(func(in TextField) Query { return in.MatchInside(text) }, first, then)
}

// Phrase is Match for documents with the text's words side by side and in this
// order. See [TextField.Phrase].
func (f MultilingualField) Phrase(text string, first Language, then ...Language) Query {
	return f.match(func(in TextField) Query { return in.Phrase(text) }, first, then)
}

func (f MultilingualField) match(match func(TextField) Query, first Language, then []Language) Query {
	var each []Query
	var earlier []Filter
	var fields []TextField
	for i, l := range append([]Language{first}, then...) {
		if !slices.ContainsFunc(f.languages, func(has Language) bool { return has.Name == l.Name }) {
			continue
		}
		in := f.In(l)
		q := match(in)
		if i > 0 {
			q.node.own = first.Analyzer
		}
		if len(earlier) > 0 {
			q = All(q, Not(Or(earlier...)).Score(0))
		}
		each = append(each, q)
		fields = append(fields, in)
		earlier = append(earlier, in.Has())
	}
	if len(each) == 1 {
		return each[0]
	}
	q := Any(each...)
	q.node.inTurn = fields
	return q
}

// Weight returns q with its score multiplied by w, which is finite and not
// negative.
func (q Query) Weight(w float64) Query {
	if q.node == nil {
		q = Everything(0)
	}
	n := *q.node
	if !(w >= 0) || math.IsInf(w, 0) {
		n.err = errors.New("goardex: a query's weight is finite and not negative")
	}
	n.weight *= w
	return Query{&n}
}

// Optional returns q with more ways to score. They add to the score of a
// document that matches q, and do not change which documents match.
func (q Query) Optional(more ...Query) Query {
	return Query{&queryNode{op: optionalOp, weight: 1, kids: append([]Query{q}, more...)}}
}

// Filter admits what q matches, ignoring its score.
func (q Query) Filter() Filter { return Filter{&filterNode{op: asFilterOp, query: q}} }

// Any matches what at least one of the queries matches, and adds the scores of
// those that do. Any of nothing matches nothing.
func Any(queries ...Query) Query {
	return Query{&queryNode{op: anyOp, weight: 1, kids: append([]Query(nil), queries...)}}
}

// All matches what every one of the queries matches, and adds their scores.
// All of nothing matches everything, with a score of 0.
func All(queries ...Query) Query {
	return Query{&queryNode{op: allOp, weight: 1, kids: append([]Query(nil), queries...)}}
}

// Everything matches every document, with this score.
func Everything(score float64) Query { return Filter{}.Score(score) }

// Score matches what f admits, with this score, which is finite and not
// negative.
func (f Filter) Score(score float64) Query {
	n := &queryNode{op: scoreOp, weight: 1, filter: f, score: score}
	if !(score >= 0) || math.IsInf(score, 0) {
		n.err = errors.New("goardex: a query's score is finite and not negative")
	}
	return Query{n}
}

func inFilter(f Field, values []string) Filter {
	return Filter{&filterNode{op: inOp, field: f, values: append([]string(nil), values...)}}
}

func rangeFilter(f Field, low, high limit) Filter {
	return Filter{&filterNode{op: rangeOp, field: f, low: low, high: high}}
}

func hasFilter(f Field) Filter { return Filter{&filterNode{op: hasOp, field: f}} }

// And admits what every one of the filters admits. And of nothing admits
// everything.
func And(filters ...Filter) Filter {
	return Filter{&filterNode{op: andOp, kids: append([]Filter(nil), filters...)}}
}

// Or admits what at least one of the filters admits. Or of nothing admits
// nothing.
func Or(filters ...Filter) Filter {
	return Filter{&filterNode{op: orOp, kids: append([]Filter(nil), filters...)}}
}

// Not admits what f does not.
func Not(f Filter) Filter { return Filter{&filterNode{op: notOp, kids: []Filter{f}}} }

// Docs admits these documents.
func Docs(docs ...Doc) Filter {
	return Filter{&filterNode{op: docsOp, docs: append([]Doc(nil), docs...)}}
}

// Bitmap admits the documents in b, which must not change while the filter is
// in use. Its numbers belong to one index.
func Bitmap(b *goaring.Bitmap) Filter { return Filter{&filterNode{op: bitmapOp, bitmap: b}} }
