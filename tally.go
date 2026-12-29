// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jpg/goaring"
)

// Tally asks for the numbers beside a list of filters: how many matches have
// each value of a field. Fields make them.
type Tally struct {
	field  Field
	most   int
	starts []number
	err    error
}

// Tallied answers a [Tally]. Each document counts once for each value or range.
type Tallied struct {
	// Values are a keyword field's values that matches have, those that most
	// have first, and then in order of the values. The values that
	// [KeywordField.In] names in Refine are always here, even with 0.
	Values []Count
	// Ranges has a number for each range of a field of numbers or times.
	Ranges []int
	// Missing is how many matches have no value.
	Missing int
}

// Tally counts matches by value. It lists at most this many values, besides those
// that are chosen, or all if most is 0.
func (f KeywordField) Tally(most int) Tally {
	t := Tally{field: f, most: most}
	if most < 0 {
		t.err = errors.New("goardex: a Tally of fewer than 0 values")
	}
	return t
}

// Tally counts matches in ranges. Each range is from one of starts, which are in
// increasing order, up to the next, without that. The last one has no end.
func (f OrderedField[T, S]) Tally(starts ...T) Tally {
	t := Tally{field: f}
	for i, v := range starts {
		n, err := toNumber(v)
		if err == nil && i > 0 && f.kind.compare(t.starts[i-1], n) >= 0 {
			err = errors.New("goardex: a Tally of ranges that are not in increasing order")
		}
		t.err = cmp.Or(t.err, err)
		t.starts = append(t.starts, n)
	}
	if len(starts) == 0 {
		t.err = errors.New("goardex: a Tally without ranges")
	}
	return t
}

// asks reports whether a filter asks about a field, and adds to chosen the
// values that it wants there.
func (f Filter) asks(field string, chosen *[]string) bool {
	n := f.node
	if n == nil {
		return false
	}
	asks := n.field != nil && n.field.Name() == field
	if asks && n.op == inOp {
		*chosen = append(*chosen, n.values...)
	}
	if n.op == notOp {
		chosen = new([]string)
	}
	for _, k := range n.kids {
		asks = k.asks(field, chosen) || asks
	}
	return n.query.asks(field, chosen) || asks
}

func (q Query) asks(field string, chosen *[]string) bool {
	n := q.node
	if n == nil {
		return false
	}
	asks := n.filter.asks(field, chosen)
	kids := n.kids
	if n.op == optionalOp {
		kids = kids[:1] // the others admit nothing more, and nothing less
	}
	for _, k := range kids {
		asks = k.asks(field, chosen) || asks
	}
	return asks
}

// refined returns a request whose filter has the choices too.
func (r Request) refined() Request {
	if len(r.Refine) > 0 {
		r.Filter = And(append([]Filter{r.Filter}, r.Refine...)...)
	}
	return r
}

// tally answers r.Tally after a search. matches is what the search found, or nil if
// it did not have to know.
func (s *Searcher) tally(ctx context.Context, r Request, matches *goaring.Bitmap) ([]Tallied, error) {
	var before *goaring.Bitmap // the matches before any choice
	choices := make([]*goaring.Bitmap, len(r.Refine))
	type part struct {
		out []bool
		set *goaring.Bitmap
	}
	var parts []part
	if matches != nil {
		parts = append(parts, part{make([]bool, len(r.Refine)), matches})
	}
	all := make([]Tallied, len(r.Tally))
	for i, t := range r.Tally {
		if t.err != nil {
			return nil, t.err
		}
		if t.field == nil {
			return nil, errors.New("goardex: a Tally without a field")
		}
		fd, err := s.scorer.ix.use(t.field.spec())
		if err != nil {
			return nil, err
		}
		var chosen []string
		out := make([]bool, len(r.Refine))
		for j, f := range r.Refine {
			out[j] = f.asks(fd.name, &chosen)
		}
		at := slices.IndexFunc(parts, func(p part) bool { return slices.Equal(p.out, out) })
		if at < 0 {
			if before == nil {
				before, err = s.unrefined(r)
			}
			set := before
			for j, f := range r.Refine {
				if out[j] {
					continue
				}
				if choices[j] == nil && err == nil {
					choices[j], err = s.filter(f, before)
				}
				if err == nil {
					set = s.and(set, choices[j])
				}
			}
			at, parts = len(parts), append(parts, part{out, set})
		}
		switch {
		case err != nil: // but the search has read all of this
		case fd.kind == keywordKind:
			most := t.most
			if s.scorer.ix.whole != s.scorer.ix {
				most = 0 // until the files' are joined
			}
			all[i], err = s.tallyValues(ctx, fd, parts[at].set, most, chosen)
		default:
			all[i], err = s.tallyRanges(ctx, fd, parts[at].set, t.starts)
		}
		if err != nil {
			return nil, err
		}
	}
	return all, nil
}

// unrefined finds the matches without the choices, from the words that the search
// has looked up.
func (s *Searcher) unrefined(r Request) (*goaring.Bitmap, error) {
	if r.Query.flat() {
		s.lists = s.lists[:s.looked] // a query in a filter adds its own
		return s.join(nil, r.Filter)
	}
	admitted, err := s.filter(r.Filter, s.asked)
	if err == nil {
		admitted = s.and(s.and(s.asked, admitted), s.scorer.ix.live)
	}
	return admitted, err
}

// setCost is about how many documents can be looked at in the time that it takes to
// combine a value's set with the matches. An Index has a copy for tests to change.
const setCost = 128

func (s *Searcher) tallyValues(ctx context.Context, fd *fieldData, set *goaring.Bitmap, most int, chosen []string) (Tallied, error) {
	w := fd.words
	s.tallied = slices.Grow(s.tallied[:0], int(w.n))[:w.n]
	clear(s.tallied)
	out := Tallied{}
	var err error
	if all := s.scorer.ix.all; set == all || set.Count() > s.scorer.ix.setCost*uint64(w.n) {
		out.Missing = int(set.Count())
		if fd.present == nil {
			out.Missing = 0
		} else {
			out.Missing -= int(goaring.AndCount(set, fd.present))
		}
		err = s.countBySets(ctx, fd, set)
	} else {
		out.Missing, err = s.countByColumn(ctx, fd, set)
	}
	if err != nil {
		return Tallied{}, err
	}

	var numbers []uint32
	for i, n := range s.tallied {
		if n > 0 {
			numbers = append(numbers, uint32(i))
		}
	}
	if most > 0 && len(numbers) > most {
		slices.SortFunc(numbers, func(a, b uint32) int {
			return cmp.Or(cmp.Compare(s.tallied[b], s.tallied[a]), cmp.Compare(a, b))
		})
		numbers = numbers[:most]
	}
	slices.Sort(chosen)
	for _, v := range slices.Compact(chosen) {
		s.matcher.text = append(s.matcher.text[:0], v...)
		ok := false
		switch ok, err = w.find(&s.entry, s.matcher.text); {
		case ok:
			numbers = append(numbers, s.entry.number)
		case err == nil:
			out.Values = append(out.Values, Count{Value: v})
		}
	}
	slices.Sort(numbers)
	numbers = slices.Compact(numbers)
	for i := 0; i < len(numbers); {
		at := numbers[i] / wordsPerBlock
		for b := w.block(int(at)); i < len(numbers) && numbers[i]/wordsPerBlock == at; {
			if err = cmp.Or(err, b.next(&s.entry)); err != nil {
				return Tallied{}, fieldError(fd, err)
			}
			if n := numbers[i]; s.entry.number == n {
				out.Values = append(out.Values, Count{string(s.entry.word), int(s.tallied[n])})
				i++
			}
		}
	}
	slices.SortFunc(out.Values, func(a, b Count) int {
		return cmp.Or(cmp.Compare(b.Docs, a.Docs), strings.Compare(a.Value, b.Value))
	})
	return out, nil
}

// countBySets counts how many of set each value has, by the value's own set.
func (s *Searcher) countBySets(ctx context.Context, fd *fieldData, set *goaring.Bitmap) error {
	view := &s.views.next().set
	err := fd.words.each(func(e *entry) error {
		switch {
		case set == s.scorer.ix.all:
			s.tallied[e.number] = e.df
		case e.df == 1:
			if set.Contains(e.doc) {
				s.tallied[e.number] = 1
			}
		default:
			if _, err := fd.words.open(e, view); err != nil {
				return err
			}
			s.tallied[e.number] = uint32(goaring.AndCount(view, set))
		}
		return nil
	})
	if err != nil {
		return fieldError(fd, err)
	}
	return ctx.Err()
}

// countByColumn counts the same by looking at each document of set.
func (s *Searcher) countByColumn(ctx context.Context, fd *fieldData, set *goaring.Bitmap) (missing int, err error) {
	if err := fd.column.ready(); err != nil {
		return 0, fieldError(fd, err)
	}
	c := fd.column
	return s.eachValue(ctx, c, set, func(lo, hi int) {
		for ; lo < hi; lo++ {
			s.tallied[c.values.at(lo)]++
		}
	})
}

// eachValue calls f with the place of each document's values, and counts the
// documents without any.
func (s *Searcher) eachValue(ctx context.Context, c *column, set *goaring.Bitmap, f func(lo, hi int)) (missing int, err error) {
	for at := set.Cursor(); ; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n := at.Fill(s.docs[:])
		for _, d := range s.docs[:n] {
			lo, hi := c.find(d)
			if lo == hi {
				missing++
				continue
			}
			f(lo, hi)
		}
		if n < len(s.docs) {
			return missing, nil
		}
	}
}

func (s *Searcher) tallyRanges(ctx context.Context, fd *fieldData, set *goaring.Bitmap, starts []number) (Tallied, error) {
	c := fd.column
	out := Tallied{Ranges: make([]int, len(starts))}
	var err error
	out.Missing, err = s.eachValue(ctx, c, set, func(lo, hi int) {
		for at := 0; lo < hi; lo++ { // the values are in order, and so are the ranges
			v := c.number(c.values.at(lo))
			from := at
			for at < len(starts) && c.kind.compare(starts[at], v) <= 0 {
				at++
			}
			if at > from {
				out.Ranges[at-1]++
			}
		}
	})
	return out, err
}
