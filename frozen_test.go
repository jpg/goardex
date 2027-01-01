// SPDX-License-Identifier: Apache-2.0
//go:build goardex_frozen

package goardex_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/rank"
)

type filterRunner interface {
	Search(context.Context, goardex.Request) (*goardex.Results, error)
}

func filterPlans(t testing.TB, ix *goardex.Index) []filterRunner {
	t.Helper()
	plans := []filterRunner{ix.NewSearcher()}
	for plan := goardex.CachedBitmaps; plan <= goardex.FrozenMasks; plan++ {
		p, err := ix.PrepareFilters(plan)
		if err != nil {
			t.Fatal(err)
		}
		plans = append(plans, p.NewSearcher())
	}
	return plans
}

func checkPlans(t *testing.T, plans []filterRunner, r goardex.Request) *goardex.Results {
	t.Helper()
	want, err := plans[0].Search(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	for i, plan := range plans[1:] {
		got, err := plan.Search(t.Context(), r)
		if err != nil {
			t.Fatalf("plan %d: %v", i, err)
		}
		if got.Total != want.Total || got.BestText != want.BestText || !slices.Equal(got.Hits, want.Hits) {
			t.Fatalf("plan %d: got %+v, want %+v", i, got, want)
		}
	}
	return want
}

// Reuse the scanner and corpus from TestSearchAgainstScan. Check the total
// against the documents themselves, then every score and hit against Search.
func TestFilterPlans(t *testing.T) {
	for seed, n := range []int{0, 1, 63, 64, 65, 513, 2107} {
		rng := rand.New(rand.NewPCG(uint64(seed), 42))
		c := newCorpus(t, rng, n)
		plans := filterPlans(t, c.ix)
		g := generator{rng, c, goardex.BM25{K1: 1.2, B: 0.75}}
		for i := range 80 {
			f := g.filter(2)
			q := scanQuery{match: func(*record) bool { return true }}
			if i%2 == 0 {
				q = g.words3()
			}
			r := goardex.Request{Query: q.q, Filter: f.f, Offset: g.IntN(9), Limit: g.IntN(40)}
			if i%3 == 0 {
				r.Sort = []goardex.Order{goardex.ByScore(), fTier.Descending()}
			}
			if i%5 == 0 {
				r.Rank = rank.TextOverBest(0)
			}
			want := 0
			for j := range c.docs {
				d := &c.docs[j]
				if q.match(d) && f.pass(d) {
					want++
				}
			}
			if got := checkPlans(t, plans, r); got.Total != want {
				t.Fatalf("seed %d search %d: got %d, want %d", seed, i, got.Total, want)
			}
			r.NoTotal = true
			checkPlans(t, plans, r)
		}
	}
}

func filterIndex(t testing.TB, n int) *goardex.Index {
	t.Helper()
	b, err := goardex.NewBuilder(fBrand, fTags, fTier, fTitle)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		values := []goardex.Value{fBrand.Value(fmt.Sprint(i % 5)), fTags.Value("all", fmt.Sprint(i%31))}
		if i%3 == 0 {
			values = append(values, fTitle.Value("one two"), fTier.Value(int64(i)))
		}
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if _, err = b.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	ix, err := goardex.Open(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestFilterBoundaries(t *testing.T) {
	for _, n := range []int{2561, 65536, 65537} {
		plans := filterPlans(t, filterIndex(t, n))
		for _, f := range []goardex.Filter{
			{}, goardex.And(), goardex.Or(), goardex.Not(goardex.Or()),
			goardex.And(fBrand.In("1"), fTags.In("all")),
			goardex.And(goardex.Docs(0, 1, 2), fBrand.In("1")),
			goardex.Or(fBrand.In("2", "3", "2"), fTags.In("1")),
			goardex.And(fTags.In("all"), goardex.Not(goardex.Docs(0, goardex.Doc(n-1)))),
			goardex.And(fTitle.Has(), fTier.From(-10), fTags.In("3", "8")),
			fTier.After(math.MaxInt64), fTier.Has(), fBrand.Has(),
			goardex.Or(goardex.Not(fBrand.In("missing")), goardex.Docs(0)),
		} {
			for _, q := range []goardex.Query{{}, fTitle.Match("one two"), goardex.Any(fTitle.Match("one").Weight(3), fTitle.Match("two"))} {
				checkPlans(t, plans, goardex.Request{Filter: f, Query: q, Offset: 3, Limit: 20})
			}
		}
	}
}

func TestFilterErrors(t *testing.T) {
	ix := filterIndex(t, 13)
	if _, err := ix.PrepareFilters(255); err == nil {
		t.Fatal("accepted unknown plan")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	missing := goardex.Keyword("other")
	for _, s := range filterPlans(t, ix) {
		for _, f := range []goardex.Filter{missing.Has(), goardex.Not(missing.In("x")), goardex.And(fBrand.In("0"), missing.In("x")), goardex.Or(fBrand.Has(), missing.In("x", "y")), goardex.Time("missing").Has()} {
			if _, err := s.Search(t.Context(), goardex.Request{Filter: f}); !errors.Is(err, goardex.ErrField) {
				t.Fatal(err)
			}
		}
		if _, err := s.Search(t.Context(), goardex.Request{Filter: goardex.Docs(13)}); !errors.Is(err, goardex.ErrNoDocument) {
			t.Fatal(err)
		}
		if _, err := s.Search(ctx, goardex.Request{}); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if _, err := s.Search(t.Context(), goardex.Request{Limit: -1}); err == nil {
			t.Fatal("accepted negative limit")
		}
	}
}

func TestSharePreparedFilters(t *testing.T) {
	p, err := filterIndex(t, 4097).PrepareFilters(goardex.FrozenMasks)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			s := p.NewSearcher()
			for i := range 50 {
				k := i % 5
				r, err := s.Search(t.Context(), goardex.Request{Filter: goardex.And(fBrand.In(fmt.Sprint(k)), fTags.In("all")), Limit: 3})
				if err != nil || r.Total != (4097+4-k)/5 {
					t.Errorf("result %+v, error %v", r, err)
					return
				}
			}
		})
	}
	group.Wait()
}

func BenchmarkFilterPlans(b *testing.B) {
	ix := filterIndex(b, 22500)
	queries := []goardex.Request{
		{Filter: goardex.And(fBrand.In("2"), fTags.In("1", "8")), Limit: 10},
		{Filter: goardex.And(fTags.In("all"), goardex.Not(fBrand.In("4"))), Limit: 10},
		{Filter: goardex.And(fBrand.In("2"), fTags.In("3")), Query: fTitle.Match("one two"), Limit: 10},
	}
	for i, s := range filterPlans(b, ix) {
		name := []string{"ordinary", "cached", "frozen", "bitsets", "frozen-bitsets", "frozen-masks"}[i]
		b.Run(name, func(b *testing.B) {
			ctx := b.Context()
			var sample [4096]time.Duration
			i := 0
			for b.Loop() {
				start := time.Now()
				for _, r := range queries {
					if _, err := s.Search(ctx, r); err != nil {
						b.Fatal(err)
					}
				}
				sample[i%len(sample)] = time.Since(start)
				i++
			}
			times := sample[:min(i, len(sample))]
			slices.Sort(times)
			b.ReportMetric(float64(times[len(times)/2]), "p50-ns/batch")
			b.ReportMetric(float64(times[len(times)*95/100]), "p95-ns/batch")
		})
	}
}

func TestFilterInterruptions(t *testing.T) {
	ix := filterIndex(t, 1027)
	plans := filterPlans(t, ix)
	for _, s := range plans {
		r := goardex.Request{Query: fTitle.Match("one two"), Filter: goardex.And(fBrand.Has(), fTags.In("all")), Limit: 5}
		for i := 0; i < 30; i++ {
			_, err := s.Search(&endsLater{Context: t.Context(), left: i}, r)
			if err == nil {
				break
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		for _, bad := range []goardex.Request{
			{Filter: goardex.And(goardex.Docs(2000))},
			{Filter: goardex.Int64("missing").From(1)},
			{Query: fTitle.Match("one").Weight(math.MaxFloat64).Weight(2)},
			{Rank: rank.Func(func(rank.Match) float64 { return math.Inf(1) }), Limit: 1},
		} {
			if _, err := s.Search(t.Context(), bad); err == nil {
				t.Fatal("expected search error")
			}
		}
	}
	checkPlans(t, plans, goardex.Request{Query: goardex.Any(fTitle.Match("two"), fTitle.Match("one").Fuzzy(1)), Limit: 5})
}
