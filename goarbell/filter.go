// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/internal/phrase"
)

// An index holds each wish as clauses. An item meets the wish if it meets every
// clause, and it meets a clause if at least one of its terms holds.
type clause []term

func (c clause) slots() []slot {
	out := make([]slot, len(c))
	for i, t := range c {
		out[i] = t.slot
	}
	return out
}

// term is a question about one field, or its opposite.
type term struct {
	slot
	values []string
	bounds bounds
	phrase words
	area   globe.Area
}

// bounds are the least and the greatest number that will do. If low is above
// high, none will.
type bounds struct{ low, high inside.Number }

func (b bounds) admit(numbers []inside.Number) bool {
	for _, n := range numbers {
		if b.low <= n && n <= b.high {
			return true
		}
	}
	return false
}

// words are a phrase.
type words struct {
	texts []string
	order []phrase.Word // of each of texts
	near  uint32
}

// slot is what terms that can be answered together have in common.
type slot struct {
	field uint16 // its number in the index
	op    inside.Op
	not   bool
}

func (s slot) compare(t slot) int {
	return cmp.Or(cmp.Compare(s.field, t.field), cmp.Compare(s.op, t.op), cmp.Compare(s.code(), t.code()))
}

// maxClauses is how many one wish can have. Only ors of long ands come near it.
const maxClauses = 1000

// clausesOf turns a wish into clauses. field finds the number of a field.
func clausesOf(f goardex.Filter, field func(spec) (uint16, error)) ([]clause, error) {
	all, err := expand(inside.Wish(f), false, field)
	if err != nil {
		return nil, err
	}

	// None of these and none of those is one question. Everybody's exclusions in a
	// field then take one step to look up.
	var out []clause
	refused := map[slot]int{}
	for _, c := range all {
		if len(c) == 1 && c[0].op == inside.In && c[0].not {
			if i, ok := refused[c[0].slot]; ok {
				out[i][0].values = union(out[i][0].values, c[0].values)
				continue
			}
			refused[c[0].slot] = len(out)
		}
		slices.SortStableFunc(c, func(a, b term) int { return a.compare(b.slot) })
		out = append(out, c)
	}
	return out, nil
}

var (
	everything = []clause{}   // no clauses admit everything
	nothing    = []clause{{}} // and one without terms admits nothing
)

// expand returns the clauses of a filter, or of its opposite.
func expand(f inside.Filter, not bool, field func(spec) (uint16, error)) ([]clause, error) {
	if f.Err != nil {
		if f.Field.Name != "" {
			return nil, fmt.Errorf("field %q: %w", f.Field.Name, f.Err)
		}
		return nil, f.Err
	}
	switch f.Op {
	case inside.Not:
		return expand(f.Kids[0], !not, field)
	case inside.AtLeast:
		if f.Field.Kind != 0 { // the words of a text, and there may be none
			if _, err := field(specOf(f.Field)); err != nil {
				return nil, fmt.Errorf("field %q: %w", f.Field.Name, err)
			}
		}
		kids := make([][]clause, len(f.Kids))
		for i, k := range f.Kids {
			var err error
			if kids[i], err = expand(k, not, field); err != nil {
				return nil, err
			}
		}
		if not { // so many are missing that the others are too few
			return atLeast(len(kids)-f.Least+1, kids)
		}
		return atLeast(f.Least, kids)
	}

	number, err := field(specOf(f.Field))
	if skipped(f.Field.Kind) {
		err = errors.New("a wish cannot ask about a field of this type")
	}
	for _, v := range f.Values {
		if err == nil && len(v) > maxWord {
			err = fmt.Errorf("a value of %d bytes; at most %d", len(v), maxWord)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("field %q: %w", f.Field.Name, err)
	}
	if f.Op == inside.In && len(f.Values) == 0 {
		if not {
			return everything, nil
		}
		return nothing, nil
	}
	t := term{slot: slot{number, f.Op, not}}
	switch f.Op {
	case inside.In:
		t.values = union(nil, f.Values)
	case inside.Range:
		t.bounds = bounds{f.Low, f.High}
	case inside.Phrase:
		t.phrase = words{f.Values, f.Words, f.Near}
	case inside.Box, inside.Circle:
		t.area = f.Area
	}
	return []clause{{t}}, nil
}

// atLeast returns the clauses that all hold if at least n of the kids do.
func atLeast(n int, kids [][]clause) ([]clause, error) {
	switch {
	case n <= 0:
		return everything, nil
	case n > len(kids):
		return nothing, nil
	}
	var all []clause
	if n == len(kids) {
		for _, k := range kids {
			if all = append(all, k...); len(all) > maxClauses {
				return nil, errTooComplex
			}
		}
		return all, nil
	}
	if n == 1 { // in halves, since there can be thousands of numbers
		first, err := atLeast(1, kids[:len(kids)/2])
		if err != nil {
			return nil, err
		}
		second, err := atLeast(1, kids[len(kids)/2:])
		if err != nil {
			return nil, err
		}
		return eitherOf(first, second)
	}
	// At least n-1 of the others hold, and either the first does or n of them.
	without, err := atLeast(n, kids[1:])
	if err != nil {
		return nil, err
	}
	with, err := atLeast(n-1, kids[1:])
	if err != nil {
		return nil, err
	}
	if all, err = eitherOf(kids[0], without); err != nil {
		return nil, err
	}
	if len(all)+len(with) > maxClauses {
		return nil, errTooComplex
	}
	return append(all, with...), nil
}

// eitherOf returns the clauses that all hold if all of a do, or all of b.
func eitherOf(a, b []clause) ([]clause, error) {
	if len(a)*len(b) > maxClauses {
		return nil, errTooComplex
	}
	var all []clause
	for _, a := range a {
		for _, b := range b {
			all = append(all, a.or(b))
		}
	}
	return all, nil
}

var errTooComplex = fmt.Errorf("the filter comes to more than %d conditions; make it several wishes", maxClauses)

// or returns a clause that holds if either does.
func (c clause) or(d clause) clause {
	out := slices.Clone(c)
next:
	for _, t := range d {
		for i, u := range out {
			if t.slot == u.slot && t.op == inside.Has {
				continue next
			}
			if t.slot == u.slot && t.op == inside.In && !t.not {
				out[i].values = union(u.values, t.values)
				continue next
			}
		}
		out = append(out, t)
	}
	return out
}

// union returns the different values of both, in a new slice.
func union(a, b []string) []string {
	all := slices.Concat(a, b)
	slices.Sort(all)
	return slices.Compact(all)
}
