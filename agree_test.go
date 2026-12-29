// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"weak"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/rank"
)

// ofTexts makes an index with a text in each document.
func ofTexts(t *testing.T, f goardex.TextField, texts ...string) *goardex.Index {
	t.Helper()
	var docs [][]goardex.Value
	for _, s := range texts {
		docs = append(docs, []goardex.Value{f.Value(s)})
	}
	return open(t, build(t, []goardex.Field{f}, docs...))
}

func hits(t *testing.T, ix *goardex.Index, r goardex.Request) []goardex.Hit {
	t.Helper()
	if r.Limit == 0 {
		r.Limit = 10
	}
	res, err := ix.Search(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return res.Hits
}

func numbers(list []goardex.Hit) string {
	var out []int
	for _, h := range list {
		out = append(out, int(h.Doc))
	}
	return fmt.Sprint(out)
}

// A word that can add very much must not hide what the others add.
func TestSkipBesideHugeWeight(t *testing.T) {
	f := goardex.Text("t", whitespace.Analyzer)
	var texts []string
	for _, x := range []struct {
		text string
		n    int
	}{{"a", 1}, {"a c", 1}, {"a", 98}, {"c", 901}, {"b", 200}} {
		texts = append(texts, slices.Repeat([]string{x.text}, x.n)...)
	}
	ix := ofTexts(t, f, texts...)
	goardex.SkipFrom(ix, 0)
	for _, big := range []float64{1, 1e17, 1e20, 1e60} {
		q := goardex.Any(f.MatchAll("a"), f.MatchAll("b").Weight(big), f.MatchAll("c").Weight(5))
		r := goardex.Request{Query: q, Filter: goardex.Not(f.Match("b").Filter()), Limit: 1}
		got := hits(t, ix, r)
		r.Sort = []goardex.Order{goardex.ByScore()} // which scores every match
		if want := hits(t, ix, r); !reflect.DeepEqual(got, want) || numbers(got) != "[1]" {
			t.Errorf("weight %g: %v, want %v", big, got, want)
		}
	}
}

// A score that does not fit on the way is refused, also if a later part would make it
// small again.
func TestSkipBesideHugeRank(t *testing.T) {
	f := goardex.Text("t", whitespace.Analyzer)
	ix := ofTexts(t, f, slices.Repeat([]string{"a"}, 1000)...)
	goardex.SkipFrom(ix, 0)
	big, small := rank.Product().Weight(1e90), rank.Product().Weight(1e-90)
	r := goardex.Request{Query: f.Match("a").Weight(1e60), Limit: 1, Rank: rank.Product(rank.Text(), big, big, big, small, small, small)}
	if res, err := ix.Search(t.Context(), r); err == nil {
		t.Errorf("found %+v", res)
	}
}

// The order of the words must not matter, nor that two have the same ending.
func TestSpellingsOfOneWord(t *testing.T) {
	f := goardex.Text("t", english.Analyzer)
	ix := ofTexts(t, f, "guns", "running", "lives", "diving")
	want := hits(t, ix, goardex.Request{Query: f.Match("run runs").Fuzzy(1)})
	if numbers(want) != "[0 1]" {
		t.Errorf("found %v", want)
	}
	for _, s := range []string{"runs run", "runs run runs", "run runs runs", "running run runs"} {
		got := hits(t, ix, goardex.Request{Query: f.Match(s).Fuzzy(1)})
		if numbers(got) != numbers(want) || strings.Count(s, " ") == 1 && !reflect.DeepEqual(got, want) {
			t.Errorf("%q finds %v, want %v", s, got, want)
		}
	}
	// A word counts once, though it is both what was typed finished and corrected.
	ix = ofTexts(t, f, "diving", "a running engagement")
	for word, typed := range map[string]string{"diving": "divin", "running": "runnin", "engagement": "engagem"} {
		want := hits(t, ix, goardex.Request{Query: f.Match(word)})
		for _, q := range []goardex.Query{f.MatchPrefix(typed), f.MatchPrefix(typed).Fuzzy(1)} {
			if got := hits(t, ix, goardex.Request{Query: q}); !reflect.DeepEqual(got, want) {
				t.Errorf("%q finds %v, and %q %v", typed, got, word, want)
			}
		}
	}
}

// sharing is an analyser that gives everybody the same list of finished words.
type sharing struct {
	analysis.Analyzer
	others [][]byte
}

func (s sharing) Complete(word []byte) ([]byte, [][]byte) { return word, s.others }

func TestSharedCompletions(t *testing.T) {
	all := [][]byte{[]byte("b"), []byte("a"), []byte("kept")}
	f := goardex.Text("t", sharing{whitespace.Analyzer, all[:2]})
	ix := ofTexts(t, f, "a", "b", "xylem", "x")
	if got := numbers(hits(t, ix, goardex.Request{Query: f.MatchPrefix("xyle").Fuzzy(1)})); got != "[0 1 2]" {
		t.Errorf("found %s", got)
	}
	if s := fmt.Sprintf("%s", all); s != "[b a kept]" {
		t.Errorf("the analyser's words became %s", s)
	}
}

// halting is an analyser with nothing in common between a word and its beginning.
type halting struct{ analysis.Analyzer }

func (halting) Complete([]byte) ([]byte, [][]byte) { return []byte("zz"), nil }

// A word that is typed to its end finds itself, whatever the analyser makes of it.
func TestFinishedWord(t *testing.T) {
	f := goardex.Text("t", halting{whitespace.Analyzer})
	ix := ofTexts(t, f, "watch", "zzz")
	if got := numbers(hits(t, ix, goardex.Request{Query: f.MatchPrefix("watch")})); got != "[0 1]" {
		t.Errorf("found %s", got)
	}
}

func TestExplainOnce(t *testing.T) {
	f := goardex.Text("t", whitespace.Analyzer).WithPositions()
	ix := ofTexts(t, f, "red blue", "red", "red", "green")
	calls := 0
	count := rank.Func(func(rank.Match) float64 { calls++; return float64(calls) })
	e, err := ix.NewSearcher().Explain(t.Context(), goardex.Request{Query: f.Match("red"), Rank: rank.Sum(rank.Product(count).Weight(3), rank.Text().Weight(0))}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if sum := e.Parts[0]; calls != 1 || e.Value != 3 || sum.Value != 3 || sum.Parts[0].Value != 3 || sum.Parts[0].Parts[0].Value != 1 {
		t.Errorf("%d calls give\n%v", calls, e)
	}

	inf := rank.Func(func(rank.Match) float64 { return math.Inf(1) })
	if e, err := ix.NewSearcher().Explain(t.Context(), goardex.Request{Query: f.Match("red"), Rank: inf}, 0); err == nil {
		t.Errorf("a score that no search gives: %v", e)
	}

	// A phrase is as rare as its words together, so each has its own number.
	e, err = ix.NewSearcher().Explain(t.Context(), goardex.Request{Query: f.Phrase("red blue")}, 0)
	if err != nil {
		t.Fatal(err)
	}
	rare := map[string]float64{}
	for _, p := range e.Parts[0].Parts {
		if strings.HasPrefix(p.Name, "documents") {
			rare[p.Name] = p.Value
		}
	}
	if fmt.Sprint(rare) != `map[documents with "blue":1 documents with "red":3]` {
		t.Errorf("a phrase: %v", rare)
	}
}

func TestMostWords(t *testing.T) {
	f := goardex.Text("t", whitespace.Analyzer)
	many := goardex.Multilingual("m", inA, inB)
	ix := open(t, build(t, []goardex.Field{f, many}, []goardex.Value{f.Value("a b"), many.Value(inA, "a b")}))
	for n, want := range map[int]int{math.MinInt: 1, 0: 1, 2: 1, 3: 0, math.MaxInt - 1: 0, math.MaxInt: 0} {
		for _, q := range []goardex.Query{f.MatchAtLeast(n, "a b"), many.MatchAtLeast(n, "a b", inA)} {
			if got, err := ix.NewSearcher().Count(t.Context(), q, goardex.Filter{}); err != nil || got != want {
				t.Errorf("at least %d words: %d, %v; want %d", n, got, err, want)
			}
		}
	}
}

var inA, inB = goardex.Language{Name: "aa", Analyzer: whitespace.Analyzer}, goardex.Language{Name: "bb", Analyzer: whitespace.Analyzer}

// Longitudes mean nothing at a pole, so its places are all as far away.
func TestPoles(t *testing.T) {
	f := goardex.Point("at")
	for _, lat := range []float64{90, -90} {
		ix := open(t, build(t, []goardex.Field{f}, []goardex.Value{f.Value(goardex.LatLon{Lat: lat, Lon: 180})}, []goardex.Value{f.Value(goardex.LatLon{Lat: lat})}))
		for _, from := range []goardex.LatLon{{Lat: lat}, {Lat: lat, Lon: 77}, {Lat: lat * 0.99}, {Lat: lat * 0.99, Lon: -33}} {
			r := goardex.Request{Filter: f.Within(from.Distance(goardex.LatLon{Lat: lat}), from), Sort: []goardex.Order{f.Nearest(from)}}
			if got := numbers(hits(t, ix, r)); got != "[0 1]" {
				t.Errorf("from %v: %s", from, got)
			}
		}
	}
}

func TestExtremeBM25(t *testing.T) {
	f := goardex.Text("t", whitespace.Analyzer)
	ix := ofTexts(t, f, "a a a a", "a b", "b")
	score := func(k1, b float64) []goardex.Hit {
		return hits(t, ix, goardex.Request{Query: f.Match("a"), BM25: &goardex.BM25{K1: k1, B: b}})
	}
	if got := score(0, 0.75); numbers(got) != "[0 1]" || got[0].Score != got[1].Score {
		t.Errorf("a K1 of 0 gives %v", got) // no more for a word that is there more often
	}
	if got := score(1e100, 0); math.Abs(got[0].Score/got[1].Score-4) > 1e-9 {
		t.Errorf("a very large K1 gives %v", got) // twice the score for twice the words
	}
	if got := score(1.2, 1); numbers(got) != "[0 1]" {
		t.Errorf("a B of 1 gives %v", got)
	}
	for _, bad := range []goardex.BM25{{K1: 1e101}, {K1: math.Inf(1)}, {K1: -1}, {K1: 1, B: -1}, {K1: 1, B: math.Nextafter(1, 2)}} {
		if _, err := ix.Search(t.Context(), goardex.Request{BM25: &bad}); err == nil {
			t.Errorf("%+v is accepted", bad)
		}
	}
}

// Vectors of the smallest numbers, and very long ones, are as alike as others.
func TestExtremeVectors(t *testing.T) {
	f := goardex.Vector("v", 2)
	tiny := float32(math.SmallestNonzeroFloat32)
	ix := open(t, build(t, []goardex.Field{f}, []goardex.Value{f.Value([]float32{1, 0})}, []goardex.Value{f.Value([]float32{1, 1})}, []goardex.Value{f.Value([]float32{tiny, tiny})}))
	for _, c := range []struct {
		q    []float32
		want []float64
	}{{[]float32{1, 0}, []float64{1, math.Sqrt2 / 2, math.Sqrt2 / 2}}, {[]float32{tiny, tiny}, []float64{math.Sqrt2 / 2, 1, 1}}} {
		for _, h := range hits(t, ix, goardex.Request{Rank: rank.Similar(f, c.q)}) {
			if math.Abs(h.Score-c.want[h.Doc]) > 1e-6 {
				t.Errorf("%v and %d: %v, want %v", c.q, h.Doc, h.Score, c.want[h.Doc])
			}
		}
	}

	const dims = 1<<16 - 1
	long := goardex.Vector("v", dims)
	x := make([]float32, dims)
	for i := range x {
		x[i] = 0.1 + float32(i%7)
	}
	ix = open(t, build(t, []goardex.Field{long}, []goardex.Value{long.Value(x)}))
	if h := hits(t, ix, goardex.Request{Rank: rank.Similar(long, x)}); math.Abs(h[0].Score-1) > 1e-6 {
		t.Errorf("a long vector is %v like itself", h[0].Score)
	}
}

// calling is an analyser that calls a function each time.
type calling struct {
	analysis.Analyzer
	call *func()
}

func (c calling) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	(*c.call)()
	return c.Analyzer.Analyze(dst, text)
}

// A search whose context ends at its very end has no results either.
func TestCancelAtTheEnd(t *testing.T) {
	call := func() {}
	f := goardex.Text("t", calling{whitespace.Analyzer, &call})
	ix := ofTexts(t, f, "a")
	for name, search := range map[string]func(context.Context, *goardex.Searcher, goardex.Request) error{
		"Search": func(ctx context.Context, s *goardex.Searcher, r goardex.Request) error {
			_, err := s.Search(ctx, r)
			return err
		},
		"Search for no hits": func(ctx context.Context, s *goardex.Searcher, r goardex.Request) error {
			r.Limit = 0
			_, err := s.Search(ctx, r)
			return err
		},
		"Explain": func(ctx context.Context, s *goardex.Searcher, r goardex.Request) error {
			_, err := s.Explain(ctx, r, 0)
			return err
		},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		r := goardex.Request{Query: f.Match("a"), Limit: 1, Rank: rank.Func(func(rank.Match) float64 { cancel(); return 3 })}
		if err := search(ctx, ix.NewSearcher(), r); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, search := range map[string]func(context.Context, *goardex.Searcher) error{
		"Search": func(ctx context.Context, s *goardex.Searcher) error {
			_, err := s.Search(ctx, goardex.Request{Query: f.Match("a")})
			return err
		},
		"Count": func(ctx context.Context, s *goardex.Searcher) error {
			_, err := s.Count(ctx, f.Match("a"), goardex.Filter{})
			return err
		},
		"Matches": func(ctx context.Context, s *goardex.Searcher) error {
			_, err := s.Matches(ctx, nil, f.Match("a"), goardex.Filter{})
			return err
		},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		call = cancel
		if err := search(ctx, ix.NewSearcher()); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Optional parts of a filter let nothing in, so they are not choices to count beside.
func TestTallyOfOptional(t *testing.T) {
	tag, price := goardex.Keyword("tag"), goardex.Int64("price")
	ix := open(t, build(t, []goardex.Field{tag, price}, []goardex.Value{tag.Value("a"), price.Value(1)}, []goardex.Value{tag.Value("b"), price.Value(2)}))
	one := price.In(1).Score(0)
	for _, q := range []goardex.Query{one, one.Optional(tag.In("c").Score(1))} {
		res, err := ix.Search(t.Context(), goardex.Request{Refine: []goardex.Filter{q.Filter()}, Tally: []goardex.Tally{tag.Tally(0)}})
		if err != nil || fmt.Sprint(res.Tallies[0].Values) != "[{a 1}]" {
			t.Errorf("%+v, %v", res, err)
		}
	}
}

// A few values of many do not keep the others in memory.
func TestSmallTally(t *testing.T) {
	f := goardex.Keyword("k")
	var files []*goardex.Index
	for i := range 2 {
		var docs [][]goardex.Value
		for j := range 1000 {
			docs = append(docs, []goardex.Value{f.Value(fmt.Sprint("value-", i, "-", j))})
		}
		files = append(files, open(t, build(t, []goardex.Field{f}, docs...)))
	}
	ix, err := goardex.Compose(files, make([]*goaring.Bitmap, 2))
	if err != nil {
		t.Fatal(err)
	}
	res, err := ix.Search(t.Context(), goardex.Request{Tally: []goardex.Tally{f.Tally(2)}})
	if err != nil || len(res.Tallies[0].Values) != 2 || cap(res.Tallies[0].Values) > 8 {
		t.Errorf("%d values with room for %d, %v", len(res.Tallies[0].Values), cap(res.Tallies[0].Values), err)
	}
}

// A Searcher that waits for its next search holds on to nothing of the last one.
func TestSearcherForgets(t *testing.T) {
	f, id := goardex.Text("t", whitespace.Analyzer), goardex.Key("id")
	part := func(name string) *goardex.Index {
		return open(t, build(t, []goardex.Field{id, f}, []goardex.Value{id.Value(name + "1"), f.Value("a b")}, []goardex.Value{id.Value(name + "2"), f.Value("a")}))
	}
	one := part("x")
	two, err := goardex.Compose([]*goardex.Index{one, part("y")}, make([]*goaring.Bitmap, 2))
	if err != nil {
		t.Fatal(err)
	}
	for name, ix := range map[string]*goardex.Index{"one file": one, "two": two} {
		s := ix.NewSearcher()
		search := func(ask func(goardex.Request, goardex.Filter) error) (set weak.Pointer[goaring.Bitmap], ranked weak.Pointer[[100]float64]) {
			x, y := goaring.Of(0, 1), new([100]float64)
			r := goardex.Request{
				Limit:  2,
				Query:  goardex.All(f.Match("a"), goardex.Bitmap(x).Score(1)).Optional(goardex.Bitmap(x).Score(2)),
				Filter: goardex.Or(goardex.Bitmap(x), f.Match("b").Filter()),
				Rank:   rank.Sum(rank.Text(), rank.Func(func(m rank.Match) float64 { return y[m.Doc] })),
			}
			if err := ask(r, goardex.Bitmap(x)); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			return weak.Make(x), weak.Make(y)
		}
		for what, ask := range map[string]func(goardex.Request, goardex.Filter) error{
			"Search": func(r goardex.Request, _ goardex.Filter) error { _, err := s.Search(t.Context(), r); return err },
			"Search for a set": func(r goardex.Request, x goardex.Filter) error {
				r.Query, r.Filter, r.Sort = x.Score(1), goardex.Filter{}, []goardex.Order{goardex.ByScore()}
				_, err := s.Search(t.Context(), r)
				return err
			},
			"Explain": func(r goardex.Request, _ goardex.Filter) error { _, err := s.Explain(t.Context(), r, 0); return err },
			"Count": func(r goardex.Request, _ goardex.Filter) error {
				_, err := s.Count(t.Context(), r.Query, r.Filter)
				return err
			},
			"Matches": func(r goardex.Request, _ goardex.Filter) error {
				_, err := s.Matches(t.Context(), nil, r.Query, r.Filter)
				return err
			},
		} {
			set, ranked := search(ask)
			runtime.GC()
			if set.Value() != nil || ranked.Value() != nil {
				t.Errorf("%s of %s holds on to the set (%t) or what the Func uses (%t)", what, name, set.Value() != nil, ranked.Value() != nil)
			}
		}
		runtime.KeepAlive(s)
	}
}

func TestEmptySignals(t *testing.T) {
	f, n := goardex.Text("t", whitespace.Analyzer), goardex.Int64("n")
	ix := open(t, build(t, []goardex.Field{f, n}, []goardex.Value{f.Value("a"), n.Value(1)}))
	for name, s := range map[string]goardex.Signal{
		"Sum of nil": rank.Sum(nil), "Product of nil": rank.Product(rank.Text(), nil), "empty Decay": rank.Decay[int64]{},
		"weighed": rank.Decay[int64]{}.Weight(2), "inside": rank.Sum(rank.Product(rank.Decay[int64]{})),
	} {
		_, err := ix.Search(t.Context(), goardex.Request{Query: f.Match("a"), Rank: s, Limit: 1})
		if err == nil || !strings.Contains(err.Error(), "an empty Signal") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ix.Search(t.Context(), goardex.Request{Limit: 1}); err != nil {
		t.Errorf("no signal: %v", err)
	}
}

// Words are looked for in other languages if the text's own language has them, or if it has
// none of them.
func TestOwnWords(t *testing.T) {
	inFrench := goardex.Language{Name: "fr", Analyzer: french.Analyzer}
	inEnglish := goardex.Language{Name: "en", Analyzer: english.Analyzer}
	f := goardex.Multilingual("m", inFrench, inEnglish)
	ix := open(t, build(t, []goardex.Field{f}, []goardex.Value{f.Value(inEnglish, "a de facto rule")}, []goardex.Value{f.Value(inFrench, "la règle")}))
	for text, want := range map[string]string{"de": "[0]", "la règle de": "[1]", "règle rule": "[1 0]", "facto de": "[0]"} {
		got := hits(t, ix, goardex.Request{Query: f.Match(text, inFrench, inEnglish)})
		slices.SortFunc(got, func(a, b goardex.Hit) int { return int(b.Doc) - int(a.Doc) })
		if numbers(got) != want {
			t.Errorf("%q finds %s, want %s", text, numbers(got), want)
		}
	}
	if !inside.Wordless(f.Match("de", inFrench, inEnglish)) {
		t.Error("a text without words in its own language has some")
	}

	long := strings.Repeat("xylo", 17000) // which no index has
	if got := numbers(hits(t, ix, goardex.Request{Query: f.Match("de "+long, inFrench, inEnglish)})); got != "[0]" {
		t.Errorf("beside a word that is too long, %s", got)
	}
	if q := f.MatchAll(long+" rule", inFrench, inEnglish); inside.Wordless(q) || numbers(hits(t, ix, goardex.Request{Query: q})) != "[0]" {
		t.Error("a word that is too long is looked for")
	}
	if !inside.Wordless(f.Match(long, inFrench, inEnglish)) {
		t.Error("a word that is too long is a word")
	}
}

// nested is an analyser that finds each word, and its first three letters too.
type nested struct{ analysis.Analyzer }

func (n nested) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	for _, t := range n.Analyzer.Analyze(nil, text) {
		dst = append(dst, t)
		if len(t.Word) > 3 {
			t.Word, t.End = t.Word[:3], t.Start+3
			dst = append(dst, t)
		}
	}
	return dst
}

// halves is an analyser that cuts each word after its first three letters.
type halves struct{ analysis.Analyzer }

func (h halves) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	for _, t := range h.Analyzer.Analyze(nil, text) {
		if len(t.Word) > 3 {
			first := t
			first.Word, first.End = t.Word[:3], t.Start+3
			dst = append(dst, first)
			t.Word, t.Start = t.Word[3:], t.Start+3
		}
		dst = append(dst, t)
	}
	return dst
}

// What is a word in the text's own language covers all that others find there, also if its
// words overlap.
func TestOverlappingOwnWords(t *testing.T) {
	own, other := goardex.Language{Name: "aa", Analyzer: nested{whitespace.Analyzer}}, goardex.Language{Name: "bb", Analyzer: halves{whitespace.Analyzer}}
	f := goardex.Multilingual("m", own, other)
	ix := open(t, build(t, []goardex.Field{f}, []goardex.Value{f.Value(other, "abcdef")}, []goardex.Value{f.Value(other, "abc")}))
	if got := numbers(hits(t, ix, goardex.Request{Query: f.MatchAll("abcdef", own, other)})); got != "[0]" {
		t.Errorf("found %s", got)
	}
}

// A query and a filter keep what they were made of, whatever becomes of the slices.
func TestKeptValues(t *testing.T) {
	k, n := goardex.Keyword("k"), goardex.Int64("n")
	ix := open(t, build(t, []goardex.Field{k, n}, []goardex.Value{k.Value("a"), n.Value(0)}, []goardex.Value{k.Value("b"), n.Value(1)}))
	words, docs, ints := []string{"a"}, []goardex.Doc{0}, []int64{0}
	queries := []goardex.Query{k.In("a").Score(1)}
	filters := []goardex.Filter{k.In("a")}
	kept := map[string]goardex.Filter{
		"keywords": k.In(words...), "documents": goardex.Docs(docs...), "numbers": n.In(ints...),
		"Any": goardex.Any(queries...).Filter(), "All": goardex.All(queries...).Filter(),
		"And": goardex.And(filters...), "Or": goardex.Or(filters...),
	}
	optional := k.Has().Score(1).Optional(queries...)
	words[0], docs[0], ints[0], queries[0], filters[0] = "b", 1, 1, k.In("b").Score(1), k.In("b")
	for name, f := range kept {
		if got := numbers(hits(t, ix, goardex.Request{Filter: f})); got != "[0]" {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := hits(t, ix, goardex.Request{Query: optional}); numbers(got) != "[0 1]" || got[0].Score != 2 {
		t.Errorf("Optional: %v", got)
	}
}

// Every number that a score is made of has its name.
func TestExplainNumbers(t *testing.T) {
	f := goardex.Text("t", whitespace.Analyzer)
	ix := ofTexts(t, f, "a a b c", "b c", "d d d")
	r := goardex.Request{Query: f.Match("a a").Weight(2), Rank: rank.Sum(rank.Text(), rank.Text().Weight(3))}
	e, err := ix.NewSearcher().Explain(t.Context(), r, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	var add func(goardex.Explanation)
	add = func(e goardex.Explanation) {
		got[e.Name] = e.Value
		for _, p := range e.Parts {
			add(p)
		}
	}
	for _, p := range e.Parts {
		add(p)
	}
	for name, want := range map[string]float64{
		"times in the search": 2, "times in the document": 2, "words in the document": 4,
		"words in the average document": 3, "documents with the word": 1,
	} {
		if v, ok := got[name]; !ok || v != want {
			t.Errorf("%s: %v, %v, want %v", name, v, ok, want)
		}
	}
	if len(e.Parts) != 2 {
		t.Errorf("%d parts: %+v", len(e.Parts), e)
	}
}
