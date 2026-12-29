// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/whitespace"
)

// scanChoice is an entry of Refine, with the fields that it asks about and the
// values that it wants there.
type scanChoice struct {
	scanFilter
	wants map[string][]string // by field
}

func (g *generator) choice() scanChoice {
	tags := some(g.Rand, append(g.words[:len(g.words):len(g.words)], "absent"), 3)
	hasTag := func(d *record) bool {
		return anyOf(d.tags, func(x string) bool { return slices.Contains(tags, x) })
	}
	isBrand := func(d *record) bool { return d.brand != nil && d.brand[0] == "b2" }
	isSize := func(d *record) bool { return anyOf(d.sizes, func(x int64) bool { return x >= 100 }) }
	switch g.IntN(7) {
	case 0:
		return scanChoice{scanFilter{fBrand.In("b2", "b9"), isBrand, "brand b2"}, map[string][]string{"brand": {"b2", "b9"}}}
	case 1:
		return scanChoice{scanFilter{fTags.In(tags...), hasTag, fmt.Sprintf("tags %q", tags)}, map[string][]string{"tags": tags}}
	case 2:
		return scanChoice{scanFilter{goardex.Or(fTags.In(tags...), fBrand.In("b2")),
			func(d *record) bool { return hasTag(d) || isBrand(d) }, fmt.Sprintf("brand b2 or tags %q", tags)},
			map[string][]string{"tags": tags, "brand": {"b2"}}}
	case 3:
		return scanChoice{scanFilter{goardex.Not(fBrand.In("b2")), func(d *record) bool { return !isBrand(d) }, "not b2"},
			map[string][]string{"brand": nil}}
	case 4:
		return scanChoice{scanFilter{fSizes.From(100), isSize, "sizes from 100"}, map[string][]string{"sizes": nil}}
	case 5:
		return scanChoice{scanFilter{goardex.All(fSizes.From(100).Score(1), fBrand.In("b2").Score(2)).Filter(),
			func(d *record) bool { return isSize(d) && isBrand(d) }, "query for sizes and b2"},
			map[string][]string{"sizes": nil, "brand": {"b2"}}}
	}
	return scanChoice{scanFilter{goardex.Filter{}, func(*record) bool { return true }, "nothing"}, nil}
}

// scanTally is a tally, and what the scanner needs to count the same.
type scanTally struct {
	t      goardex.Tally
	field  string
	most   int
	values func(d *record) []string // of a keyword field
	ranges int
	in     func(d *record) (ranges []int, ok bool) // of another
	name   string
}

// within lists the ranges that values are in, given a way to compare a start and a value.
func within[T any](starts, values []T, compare func(a, b T) int) (in []int, ok bool) {
	for i, from := range starts {
		if anyOf(values, func(v T) bool {
			return compare(v, from) >= 0 && (i == len(starts)-1 || compare(v, starts[i+1]) < 0)
		}) {
			in = append(in, i)
		}
	}
	return in, len(values) > 0
}

func (g *generator) tally() scanTally {
	most := g.IntN(8)
	switch g.IntN(6) {
	case 0:
		return scanTally{t: fBrand.Tally(most), field: "brand", most: most, values: func(d *record) []string { return d.brand }, name: fmt.Sprint("tally brand ", most)}
	case 1, 2:
		return scanTally{t: fTags.Tally(most), field: "tags", most: most, values: func(d *record) []string { return d.tags }, name: fmt.Sprint("tally tags ", most)}
	case 3:
		starts := []int64{math.MinInt64, -500, 0, 1, 700}[g.IntN(5):]
		return scanTally{t: fSizes.Tally(starts...), field: "sizes", ranges: len(starts), name: fmt.Sprint("tally sizes ", starts),
			in: func(d *record) ([]int, bool) { return within(starts, d.sizes, cmp.Compare[int64]) }}
	case 4:
		starts := []float64{math.Inf(-1), -3.5, math.Copysign(0, -1), 7}[g.IntN(4):]
		return scanTally{t: fPrice.Tally(starts...), field: "price", ranges: len(starts), name: fmt.Sprint("tally price ", starts),
			in: func(d *record) ([]int, bool) { return within(starts, d.price, cmp.Compare[float64]) }}
	}
	starts := []time.Time{epoch.Add(-20 * 24 * time.Hour), epoch.Add(-time.Hour)}
	return scanTally{t: fWhen.Tally(starts...), field: "when", ranges: 2, name: "tally when",
		in: func(d *record) ([]int, bool) {
			var when []time.Time
			for _, w := range d.when {
				when = append(when, time.UnixMilli(w.UnixMilli())) // rounded down, as it is kept
			}
			return within(starts, when, time.Time.Compare)
		}}
}

func (g *generator) count(k scanTally, q scanQuery, before scanFilter, choices []scanChoice) goardex.Tallied {
	var out goardex.Tallied
	if k.in != nil {
		out.Ranges = make([]int, k.ranges)
	}
	counts := map[string]int{}
	for i := range g.docs {
		d := &g.docs[i]
		if d.gone || !q.match(d) || !before.pass(d) || anyOf(choices, func(c scanChoice) bool {
			_, own := c.wants[k.field]
			return !own && !c.pass(d)
		}) {
			continue
		}
		if k.in != nil {
			in, ok := k.in(d)
			for _, j := range in {
				out.Ranges[j]++
			}
			if !ok {
				out.Missing++
			}
			continue
		}
		values := slices.Compact(slices.Sorted(slices.Values(k.values(d))))
		for _, v := range values {
			counts[v]++
		}
		if len(values) == 0 {
			out.Missing++
		}
	}
	if k.in != nil {
		return out
	}
	byCount := func(a, b goardex.Count) int {
		return cmp.Or(cmp.Compare(b.Docs, a.Docs), cmp.Compare(a.Value, b.Value))
	}
	for v, n := range counts {
		out.Values = append(out.Values, goardex.Count{Value: v, Docs: n})
	}
	slices.SortFunc(out.Values, byCount)
	if k.most > 0 {
		out.Values = out.Values[:min(k.most, len(out.Values))]
	}
	for _, c := range choices {
		for _, v := range c.wants[k.field] {
			if !anyOf(out.Values, func(c goardex.Count) bool { return c.Value == v }) {
				out.Values = append(out.Values, goardex.Count{Value: v, Docs: counts[v]})
			}
		}
	}
	slices.SortFunc(out.Values, byCount)
	return out
}

// The numbers do not depend on how they were counted.
func TestTallyBothWays(t *testing.T) {
	c := newCorpus(t, rand.New(rand.NewPCG(5, 5)), 900)
	for _, r := range []goardex.Request{
		{Tally: []goardex.Tally{fTags.Tally(0), fBrand.Tally(0)}},
		{Filter: fTier.From(1), Tally: []goardex.Tally{fTags.Tally(0), fBrand.Tally(0)}},
		{Filter: fTags.Has(), Tally: []goardex.Tally{fTags.Tally(0), fBrand.Tally(0)}},
	} {
		var both [2]string
		for i, cost := range []uint32{0, math.MaxUint32} {
			goardex.SetCost(c.ix, cost)
			res, err := c.ix.Search(t.Context(), r)
			if err != nil {
				t.Fatal(err)
			}
			both[i] = fmt.Sprint(res.Tallies)
		}
		if both[0] != both[1] {
			t.Errorf("%s\n%s", both[0], both[1])
		}
	}
}

func TestTallyErrors(t *testing.T) {
	c := newCorpus(t, rand.New(rand.NewPCG(9, 9)), 60)
	absent := goardex.Keyword("x")
	for name, test := range map[string]struct {
		r    goardex.Request
		want error
	}{
		"no field":      {goardex.Request{Tally: []goardex.Tally{{}}}, nil},
		"field":         {goardex.Request{Tally: []goardex.Tally{absent.Tally(0)}}, goardex.ErrField},
		"type":          {goardex.Request{Tally: []goardex.Tally{goardex.Keyword("tier").Tally(0)}}, goardex.ErrFieldType},
		"negative":      {goardex.Request{Tally: []goardex.Tally{fTags.Tally(-1)}}, nil},
		"no ranges":     {goardex.Request{Tally: []goardex.Tally{fTier.Tally()}}, nil},
		"order":         {goardex.Request{Tally: []goardex.Tally{fTier.Tally(1, 1, 3)}}, nil},
		"NaN":           {goardex.Request{Tally: []goardex.Tally{fPrice.Tally(math.NaN(), 1)}}, nil},
		"chosen field":  {goardex.Request{Refine: []goardex.Filter{absent.In("a")}}, goardex.ErrField},
		"chosen number": {goardex.Request{Refine: []goardex.Filter{goardex.Docs(60)}, Tally: []goardex.Tally{fTags.Tally(0)}}, goardex.ErrNoDocument},
	} {
		if _, err := c.ix.Search(t.Context(), test.r); err == nil || test.want != nil && !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
	}
}

// What a search returned stays as it was, though the Searcher is used again.
func TestTalliesAreKept(t *testing.T) {
	c := newCorpus(t, rand.New(rand.NewPCG(5, 6)), 300)
	s := c.ix.NewSearcher()
	r := goardex.Request{Tally: []goardex.Tally{fTags.Tally(0), fSizes.Tally(-500, 0)}}
	res, err := s.Search(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	kept, before := res.Tallies, fmt.Sprint(res.Tallies)
	r.Filter = fBrand.In("b1")
	if _, err := s.Search(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if after := fmt.Sprint(kept); after != before {
		t.Errorf("%s\n%s", before, after)
	}
	if res, err := s.Search(t.Context(), goardex.Request{Limit: 1}); err != nil || res.Tallies != nil {
		t.Errorf("%v, %v without a tally", res.Tallies, err)
	}
}

func BenchmarkTally(b *testing.B) {
	ctx := context.Background()
	c := newCorpus(b, rand.New(rand.NewPCG(5, 7)), 20000)
	title := goardex.Text("title", whitespace.Analyzer)
	refine := []goardex.Filter{fBrand.In("b1"), fTags.In("w1")}
	for name, r := range map[string]goardex.Request{
		"none":  {Query: title.Match("w4"), Refine: refine, Limit: 10},
		"three": {Query: title.Match("w4"), Refine: refine, Limit: 10, Tally: []goardex.Tally{fBrand.Tally(10), fTags.Tally(10), fPrice.Tally(0, 10)}},
		"all":   {Tally: []goardex.Tally{fBrand.Tally(10), fTags.Tally(10)}},
	} {
		b.Run(name, func(b *testing.B) {
			s := c.ix.NewSearcher()
			b.ReportAllocs()
			for b.Loop() {
				if _, err := s.Search(ctx, r); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
