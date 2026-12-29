// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/rank"
)

// skipCorpus has enough documents for several windows, and words from ones in
// most documents to ones in a few. The words p0 to p9 are each in one part of the documents.
func skipCorpus(t testing.TB, docs int) (data []byte) {
	r, far := rand.New(rand.NewPCG(1, 21)), rand.New(rand.NewPCG(1, 22))
	b, err := goardex.NewBuilder(fTitle, fBody, fTier, fWhen, fAt)
	if err != nil {
		t.Fatal(err)
	}
	text := func(most int) string {
		var out []string
		for range 1 + r.IntN(most) {
			out = append(out, fmt.Sprint("w", int(3000*math.Pow(r.Float64(), 4))))
		}
		return strings.Join(out, " ")
	}
	for i := range docs {
		values := []goardex.Value{fTitle.Value(text(4)), fTier.Value(int64(r.IntN(4))), fAt.Value(randomPlace(far))}
		if i/5000%3 != 1 { // some windows have few words
			body := text(60)
			if r.IntN(10) == 0 {
				body += fmt.Sprint(" p", min(10*i/docs+r.IntN(2), 9))
			}
			values = append(values, fBody.Value(body))
		}
		if r.IntN(8) > 0 {
			values = append(values, fWhen.Value(epoch.Add(-time.Duration(r.IntN(1000))*time.Hour)))
		}
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if _, err := b.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A search that skips must give what one that scores every match does.
func TestSkip(t *testing.T) {
	ctx := context.Background()
	docs, searches := 50000, 1200
	if testing.Short() || raceDetector {
		docs, searches = 20000, 200
	}
	data := skipCorpus(t, docs)
	always, often, never := open(t, data), open(t, data), open(t, data)
	goardex.SkipFrom(always, 0)
	goardex.SkipFrom(often, 1) // but not where a filter leaves few matches
	goardex.SkipFrom(never, math.MaxUint64)
	words := func(r *rand.Rand) string {
		var out []string
		for range 1 + r.IntN(6) {
			if r.IntN(10) == 0 {
				out = append(out, fmt.Sprint("p", r.IntN(10)))
				continue
			}
			out = append(out, fmt.Sprint("w", int(3000*math.Pow(r.Float64(), 1+4*r.Float64()))))
		}
		return strings.Join(out, " ")
	}
	recency := rank.Gauss(fWhen, epoch, 100*time.Hour).Missing(0.3)
	tier := rank.Lookup(fTier, map[int64]float64{0: 0, 1: 1.25, 2: 1.1}, 1)
	hours := rank.Lookup(fWhen, map[time.Time]float64{epoch.Add(-time.Hour): 3, epoch.Add(-2 * time.Hour): 0.5}, 1)
	ranks := []rank.Signal{nil, nil, rank.Text(), rank.Product(rank.Text(), recency, tier).Weight(3),
		rank.Sum(rank.TextOverBest(0).Weight(0.6), rank.Product(recency, tier).Weight(0.4)),
		rank.Sum(rank.Text(), rank.Product(tier, rank.Text())), rank.Product(rank.TextOverBest(20), rank.TextOverBest(0)),
		rank.Sum(rank.Text(), tier.Weight(-1)), recency,
		rank.Sum(rank.Text(), hours), rank.Product(rank.Text(), hours.Weight(2)),
		// Signals that can be below 0, which a search does not skip for.
		rank.Sum(rank.Text(), recency.Missing(-1)), rank.Sum(rank.Text(), rank.Lookup(fTier, nil, -1)),
		rank.Sum(rank.Text(), rank.Lookup(fTier, map[int64]float64{2: -1}, 1)),
		rank.Sum(rank.Text(), rank.Lookup(fWhen, map[time.Time]float64{epoch.Add(-time.Hour): -1}, 1))}
	filters := []goardex.Filter{{}, {}, fTier.From(1), fTier.From(3), fWhen.From(epoch.Add(-20 * time.Hour)),
		goardex.And(fTitle.Match("w0 w1 w2").Filter(), fWhen.From(epoch.Add(-500*time.Hour))), goardex.Not(fTitle.Match("w0").Filter())}
	var some, every atomic.Int64 // searches that skipped, by kind
	t.Run("searches", func(t *testing.T) {
		inParts(t, 2*searches, func(t *testing.T, r *rand.Rand, from, to int) {
			s := always.NewSearcher()
			for i := from; i < to; i++ {
				req := goardex.Request{Query: fBody.Match(words(r)), Limit: 1 + r.IntN(12), Filter: filters[r.IntN(len(filters))], NoTotal: r.IntN(3) == 0}
				if r.IntN(2) == 0 {
					req.Query = goardex.Any(req.Query.Weight(0.5), fTitle.Match(words(r)).Weight(2), fBody.Match(words(r)))
				}
				if i%2 == 1 { // every word, of few enough that there are matches
					few := func() string {
						w := strings.Fields(words(r))
						return strings.Join(w[:min(len(w), 1+r.IntN(3))], " ")
					}
					req.Query = fBody.MatchAll(few())
					if r.IntN(3) > 0 {
						req.Query = goardex.Any(req.Query.Weight(0.5), fTitle.MatchAll(few()).Weight(2), fBody.MatchAll(few()))
					}
				}
				if r.IntN(5) == 0 {
					req.Offset, req.Limit = r.IntN(100), r.IntN(200)
				}
				req.Rank = ranks[r.IntN(len(ranks))]
				want, err := never.Search(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				before := goardex.Skips(s)
				got, err := s.Search(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				if goardex.Skips(s) != before {
					if i%2 == 1 {
						every.Add(1)
					} else {
						some.Add(1)
					}
				}
				other, err := often.Search(ctx, req)
				if err != nil || other.Total != want.Total || other.BestText != want.BestText || !slices.Equal(other.Hits, want.Hits) {
					t.Fatalf("search %d, %+v:\n%+v, %v, want\n%+v", i, req, other, err, want)
				}
				if got.Total != want.Total || got.BestText != want.BestText || !slices.Equal(got.Hits, want.Hits) {
					t.Fatalf("search %d, %+v:\n%+v, want\n%+v", i, req, got, want)
				}
			}
		})
	})
	if some, every, want := some.Load(), every.Load(), int64(searches/3); some < want || every < want {
		t.Errorf("%d of %d searches skipped, and %d of %d for every word", some, searches, every, searches)
	}
}

// A file from before Peaks, or one that leaves it out, gives the same results.
func TestWithoutPeaks(t *testing.T) {
	c := newCorpus(t, rand.New(rand.NewPCG(5, 21)), 900)
	data := goardex.WithoutPeaks(c.data)
	if len(data) >= len(c.data) {
		t.Fatal("no peaks to leave out")
	}
	old := open(t, data)
	goardex.SkipFrom(old, 0)
	goardex.SkipFrom(c.ix, 0)
	req := goardex.Request{Query: goardex.Any(fTitle.Match("w1 w4"), fBody.Match("w0 w9 w1")), Limit: 20}
	want, err := c.ix.Search(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := old.Search(context.Background(), req); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v; want %+v", got, err, want)
	}
}

// Wrong peaks with the right checksums are found by Verify, and by a search if
// they say that a document is where it is not.
func TestWrongPeaks(t *testing.T) {
	c := newCorpus(t, rand.New(rand.NewPCG(5, 21)), 900)
	found := 0
	at, size := goardex.PeaksOf(c.data)
	for i := range size {
		bad := slices.Clone(c.data)
		bad[at+i] ^= 0x41
		goardex.Reseal(bad)
		ix, err := goardex.Open(bad)
		if err == nil {
			goardex.SkipFrom(ix, 0)
			if ix.Verify() == nil {
				t.Fatalf("byte %d of Peaks changed, and Verify did not notice", i)
			}
			for _, q := range []goardex.Query{fTitle.Match("w1 w4 w9 w0"), fBody.Match("w0 w1 w4 w9"), fBody.MatchAll("w0 w1")} {
				if _, err = ix.Search(context.Background(), goardex.Request{Query: q, Limit: 3}); err != nil {
					break
				}
			}
		}
		if err != nil {
			if found++; !errors.Is(err, goardex.ErrDamaged) {
				t.Fatalf("byte %d: %v", i, err)
			}
		}
	}
	if found == 0 {
		t.Error("no change was found without Verify")
	}
}

func TestPeakHolds(t *testing.T) {
	r := rand.New(rand.NewPCG(6, 21))
	for range 200000 {
		count := 1 + uint64(math.Exp(22*r.Float64()*r.Float64()))
		length := count + uint64(math.Exp(22*r.Float64()))
		if average, scale := 1+1000*r.Float64(), 1+20*r.Float64(); !goardex.PeakHolds(count, length, average, scale) {
			t.Fatalf("a word %d times among %d, average %v", count, length, average)
		}
	}
}

// Sorting by a number that every document has takes a shorter way, unless there
// is a Rank.
func TestSortByNumber(t *testing.T) {
	ctx := context.Background()
	ix := open(t, skipCorpus(t, 3000))
	for _, first := range []goardex.Order{fTier.Descending(), fTier.Ascending()} {
		for _, filter := range []goardex.Filter{{}, fTier.Before(3), fTier.From(1), fTitle.Match("w1 w2").Filter(), fTitle.Match("w9 w50").Filter()} {
			for _, limit := range []int{1, 10, 500, 5000} {
				req := goardex.Request{Filter: filter, Sort: []goardex.Order{first, fWhen.Descending()}, Limit: limit, Offset: 2}
				got, err := ix.Search(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				req.Rank = rank.Sum()
				want, err := ix.Search(ctx, req)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("limit %d: %v, want %v, %v", limit, got, want, err)
				}
			}
		}
	}
}

// A search for one word starts from the score of its tenth best document.
func TestSkipFromTenth(t *testing.T) {
	ctx := context.Background()
	ix := open(t, skipCorpus(t, 20000))
	for word := range 300 {
		req := goardex.Request{Query: fBody.Match(fmt.Sprint("w", word)), Limit: 10}
		got, err := ix.Search(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		req.Rank = rank.Sum(rank.Text(), rank.Lookup(fTier, map[int64]float64{9: -1}, 0)) // too odd to skip for
		want, err := ix.Search(ctx, req)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("word %d: %v, want %v, %v", word, got, want, err)
		}
	}
}
