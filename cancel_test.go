// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/rank"
)

// endsLater is a context that ends once it has been asked so many times.
type endsLater struct {
	context.Context
	left int
}

func (c *endsLater) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

// Wherever a search is when its context ends, it must stop and say so, and the
// Searcher must work as before.
func TestCancel(t *testing.T) {
	t.Parallel()
	data := skipCorpus(t, 40000) // several windows
	always, never := open(t, data), open(t, data)
	goardex.SkipFrom(always, 0)
	goardex.SkipFrom(never, math.MaxUint64)
	recency := rank.Gauss(fWhen, epoch, 100*time.Hour)
	for name, test := range map[string]struct {
		r     goardex.Request
		least int // how often it must look, at the least
	}{
		"words":           {goardex.Request{Query: fBody.Match("w0 w1"), Limit: 5}, 3},
		"typing":          {goardex.Request{Query: fBody.MatchPrefix("w0 w"), Limit: 5}, 3},
		"typing errors":   {goardex.Request{Query: fBody.Match("w100").Fuzzy(1), Limit: 5}, 3},
		"words, ranked":   {goardex.Request{Query: fBody.Match("w0 w1"), Limit: 5, Rank: rank.Product(rank.TextOverBest(0), recency)}, 4},
		"every word":      {goardex.Request{Query: goardex.Any(fBody.MatchAll("w0 w1"), fTitle.MatchAll("w2 w3")), Limit: 5}, 4},
		"nested":          {goardex.Request{Query: goardex.All(fBody.Match("w0"), goardex.Any(fTitle.Match("w1"), fTitle.MatchAll("w0 w2"))), Limit: 5}, 5},
		"sorted by tier":  {goardex.Request{Sort: []goardex.Order{fTier.Ascending()}, Limit: 5}, 10},
		"few, sorted":     {goardex.Request{Filter: fTitle.Match("w5").Filter(), Sort: []goardex.Order{fTier.Ascending()}, Limit: 5}, 4},
		"every document":  {goardex.Request{Rank: recency, Limit: 5}, 100},
		"counts":          {goardex.Request{Filter: fTier.From(1), Tally: []goardex.Tally{fTier.Tally(0), fWhen.Tally(epoch)}}, 100},
		"phrase":          {goardex.Request{Query: fBody.Phrase("w0 w1").Near(3), Limit: 5}, 3},
		"nearest":         {goardex.Request{Filter: fAt.Within(5e6, geneva), Sort: []goardex.Order{fAt.Nearest(geneva)}, Limit: 5}, 3},
		"words, filtered": {goardex.Request{Query: fBody.Match("w0 w1"), Filter: fTier.From(1), Limit: 5}, 3},
	} {
		for mode, ix := range map[string]*goardex.Index{"skipping": always, "not skipping": never} {
			s := ix.NewSearcher()
			for what, call := range map[string]func(context.Context) error{
				"Search":  func(ctx context.Context) error { _, err := s.Search(ctx, test.r); return err },
				"Explain": func(ctx context.Context) error { _, err := s.Explain(ctx, test.r, 3); return err },
				"Count":   func(ctx context.Context) error { _, err := s.Count(ctx, test.r.Query, test.r.Filter); return err },
				"Matches": func(ctx context.Context) error {
					_, err := s.Matches(ctx, nil, test.r.Query, test.r.Filter)
					return err
				},
			} {
				looks := 0
				for ; ; looks++ {
					err := call(&endsLater{t.Context(), looks})
					if err == nil {
						break
					}
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("%s, %s, %s: %v", what, name, mode, err)
					}
				}
				if looks == 0 || what == "Search" && looks < test.least {
					t.Errorf("%s, %s, %s: looked at the context %d times", what, name, mode, looks)
				}
			}
		}
	}
}
