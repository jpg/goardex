// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"errors"
	"slices"
	"strconv"

	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/internal/phrase"
)

func init() {
	inside.Wordless = func(query any) bool { return query.(Query).wordless() }
	inside.Fields = func(field any) ([]inside.Field, error) {
		fields, err := single([]Field{field.(Field)})
		out := make([]inside.Field, len(fields))
		for i, f := range fields {
			out[i] = f.spec().inside()
		}
		return out, err
	}
	inside.Values = func(dst []inside.Value, values any) []inside.Value {
		for _, v := range values.([]Value) {
			dst = append(dst, v.inside())
		}
		return dst
	}
	inside.Wish = func(filter any) inside.Filter { return filter.(Filter).inside() }
}

func (s spec) inside() inside.Field {
	return inside.Field{Name: s.name, Kind: inside.Kind(s.kind), Analyzer: s.analyzer}
}

func (v Value) inside() inside.Value {
	out := inside.Value{Field: v.spec.inside(), Strings: v.strings, Set: v.set, Err: v.err}
	switch {
	case v.spec.kind == boolKind && v.set:
		out.Strings = []string{strconv.FormatBool(v.numbers[0].i != 0)}
	case len(v.numbers) > 0:
		out.Numbers = make([]inside.Number, len(v.numbers))
		for i, n := range v.numbers {
			out.Numbers[i] = n.inside(v.spec.kind)
		}
	}
	return out
}

func (n number) inside(k kind) inside.Number {
	if k == float64Kind {
		return inside.OfFloat(n.f)
	}
	return inside.OfInt(n.i)
}

func refused(why string) inside.Filter { return inside.Filter{Err: errors.New("a wish cannot " + why)} }

func all(kids ...inside.Filter) inside.Filter {
	return inside.Filter{Op: inside.AtLeast, Least: len(kids), Kids: kids}
}

func either(kids ...inside.Filter) inside.Filter {
	return inside.Filter{Op: inside.AtLeast, Least: 1, Kids: kids}
}

func not(f inside.Filter) inside.Filter {
	return inside.Filter{Op: inside.Not, Kids: []inside.Filter{f}}
}

func (f Filter) inside() inside.Filter {
	n := f.node
	if n == nil {
		return all()
	}
	var kids []inside.Filter
	for _, k := range n.kids {
		kids = append(kids, k.inside())
	}
	switch n.op {
	case inOp:
		return inside.Filter{Op: inside.In, Field: n.field.spec().inside(), Values: n.values}
	case prefixOp:
		return refused("ask how a value begins")
	case rangeOp:
		return n.between()
	case oneOfOp:
		return n.oneOf()
	case areaOp:
		op := inside.Box
		if n.area.Circle {
			op = inside.Circle
		}
		return inside.Filter{Op: op, Field: n.field.spec().inside(), Area: *n.area, Err: n.low.err}
	case hasOp:
		return inside.Filter{Op: inside.Has, Field: n.field.spec().inside()}
	case andOp:
		return all(kids...)
	case orOp:
		return either(kids...)
	case notOp:
		return not(kids[0])
	case asFilterOp:
		return n.query.inside()
	}
	return refused("name documents")
}

func (n *filterNode) oneOf() inside.Filter {
	spec := n.field.spec()
	field := spec.inside()
	if n.err != nil || len(n.numbers) == 0 {
		return inside.Filter{Op: inside.Range, Field: field, Low: 1, High: 0, Err: n.err}
	}
	wanted := make([]inside.Number, len(n.numbers))
	for i, x := range n.numbers {
		wanted[i] = x.inside(spec.kind)
	}
	slices.Sort(wanted)
	var kids []inside.Filter // one for all that follow each other
	for _, v := range wanted {
		if last := len(kids) - 1; last >= 0 && v-kids[last].High <= 1 {
			kids[last].High = v
		} else {
			kids = append(kids, inside.Filter{Op: inside.Range, Field: field, Low: v, High: v})
		}
	}
	return either(kids...)
}

func (n *filterNode) between() inside.Filter {
	field := n.field.spec().inside()
	if field.Kind == inside.Bool {
		return inside.Filter{Op: inside.In, Field: field, Values: []string{strconv.FormatBool(n.low.value.i != 0)}}
	}
	out := inside.Filter{Op: inside.Range, Field: field, High: ^inside.Number(0), Err: errors.Join(n.low.err, n.high.err)}
	if n.low.set {
		out.Low = n.low.value.inside(n.field.spec().kind)
	}
	if n.high.set {
		out.High = n.high.value.inside(n.field.spec().kind)
	}
	if n.low.open && out.Low == ^inside.Number(0) || n.high.open && out.High == 0 {
		out.Low, out.High = 1, 0 // nothing is beyond these
		return out
	}
	if n.low.open {
		out.Low++
	}
	if n.high.open {
		out.High--
	}
	return out
}

// inside leaves out the scores.
func (q Query) inside() inside.Filter {
	n := q.node
	switch {
	case n == nil:
		return all()
	case n.err != nil:
		return inside.Filter{Err: n.err}
	}
	var kids []inside.Filter
	for _, k := range n.kids {
		kids = append(kids, k.inside())
	}
	switch n.op {
	case matchOp:
		return n.words()
	case phraseOp:
		return n.phrase()
	case anyOp:
		if n.inTurn != nil {
			return n.first()
		}
		return either(kids...)
	case optionalOp:
		return kids[0]
	case scoreOp:
		return n.filter.inside()
	}
	return all(kids...)
}

// wordless reports whether q matches nothing because the analysers leave no word of
// its texts.
func (q Query) wordless() bool {
	n := q.node
	if n == nil || n.err != nil {
		return false
	}
	switch n.op {
	case matchOp, phraseOp:
		if n.field.analyzer == nil {
			return false // a search says that this is an error
		}
		var m matcher
		m.findTerms(n)
		// Without words in its own language, it does not matter what others make of it.
		return len(m.terms) == 0 || n.own != nil && len(m.own) == 0
	case anyOp:
		return len(n.kids) > 0 && !slices.ContainsFunc(n.kids, func(k Query) bool { return !k.wordless() })
	case allOp:
		return slices.ContainsFunc(n.kids, Query.wordless)
	case optionalOp:
		return n.kids[0].wordless()
	}
	return false
}

func (n *queryNode) words() inside.Filter {
	switch {
	case n.typing:
		return refused("have words that are not finished")
	case n.inside:
		return refused("look inside words")
	case n.fuzzy > 0:
		return refused("forgive typing errors")
	}
	field := n.field.spec().inside()
	if field.Analyzer == nil {
		return inside.Filter{Op: inside.Has, Field: field} // whoever takes the wish says that this is an error
	}
	var m matcher
	m.findTerms(n)
	out := inside.Filter{Op: inside.AtLeast, Field: field, Least: n.atLeast}
	for _, t := range m.terms {
		out.Kids = append(out.Kids, inside.Filter{Op: inside.In, Field: field, Values: []string{string(t.word)}})
	}
	if out.Least == everyWord {
		out.Least = max(len(out.Kids), 1) // so that no words match nothing
	}
	return out
}

// phrase asks for each word as well as for their order. The words are quick to look
// up, so few phrases are left to check.
func (n *queryNode) phrase() inside.Filter {
	field := n.field.spec().inside()
	if field.Analyzer == nil {
		return inside.Filter{Op: inside.Has, Field: field} // as in words
	}
	var m matcher
	near, ok := m.findPhrase(n)
	if !ok || len(m.terms) == 0 {
		return inside.Filter{Op: inside.AtLeast, Field: field, Least: 1}
	}
	var kids []inside.Filter
	for _, t := range m.terms {
		kids = append(kids, inside.Filter{Op: inside.In, Field: field, Values: []string{string(t.word)}})
	}
	if words := m.phrases.words; len(words) > 1 {
		order := inside.Filter{Op: inside.Phrase, Field: field, Near: near}
		for i, w := range words {
			order.Values = append(order.Values, string(m.terms[w.List].word))
			order.Words = append(order.Words, phrase.Word{List: i, Gap: w.Gap})
		}
		kids = append(kids, order)
	}
	return all(kids...)
}

// first is the query of a [MultilingualField]. Its kids say of each language that
// the document has none before it. Saying it once, as here, gives a wish fewer
// conditions: the document has one of the languages, and if it has one and none
// before it, that one matches.
func (n *queryNode) first() inside.Filter {
	var before, out []inside.Filter
	for i, f := range n.inTurn {
		has := f.Has().inside()
		q := n.kids[i]
		if i > 0 {
			q = q.node.kids[0]
		}
		out = append(out, either(append(before[:i:i], not(has), q.inside())...))
		before = append(before, has)
	}
	return all(append(out, either(before...))...)
}
