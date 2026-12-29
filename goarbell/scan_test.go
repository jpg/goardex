// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/internal/inside"
)

// scan is a slow, obvious check of one filter against one item. The tests
// compare every match with it.
func scan(f goardex.Filter, item []goardex.Value) bool {
	return scanInside(inside.Wish(f), inside.Values(nil, item))
}

func scanInside(f inside.Filter, item []inside.Value) bool {
	switch f.Op {
	case inside.AtLeast:
		n := 0
		for _, k := range f.Kids {
			if scanInside(k, item) {
				n++
			}
		}
		return n >= f.Least
	case inside.Not:
		return !scanInside(f.Kids[0], item)
	}
	for _, v := range item {
		if v.Field.Name != f.Field.Name || !v.Set {
			continue
		}
		switch f.Op {
		case inside.Has:
			return true
		case inside.Range:
			return slices.ContainsFunc(v.Numbers, func(x inside.Number) bool { return f.Low <= x && x <= f.High })
		}
		if f.Op == inside.Box || f.Op == inside.Circle {
			return slices.ContainsFunc(v.Numbers, func(x inside.Number) bool { return f.Area.Has(x.Place()) })
		}
		has := v.Strings
		if v.Field.Kind == inside.Text {
			has = nil
			for _, text := range v.Strings {
				words := map[int]string{} // by position
				for _, t := range v.Field.Analyzer.Analyze(nil, []byte(text)) {
					has = append(has, string(t.Word))
					words[t.Position] = string(t.Word)
				}
				for at := range words {
					if f.Op == inside.Phrase && begins(f, words, at, 0, int(f.Near)) {
						return true
					}
				}
			}
			if f.Op == inside.Phrase {
				return false
			}
		}
		return slices.ContainsFunc(has, func(s string) bool { return slices.Contains(f.Values, s) })
	}
	return false
}

// begins reports whether a phrase, from its word i on, is in a text with that word
// at this position. The words can have up to near more among them.
func begins(f inside.Filter, words map[int]string, at, i, near int) bool {
	if words[at] != f.Values[i] {
		return false
	}
	if i+1 == len(f.Values) {
		return true
	}
	for more := range near + 1 {
		if begins(f, words, at+int(f.Words[i+1].Gap)+more, i+1, near-more) {
			return true
		}
	}
	return false
}

var (
	inEnglish = goardex.Language{Name: "en", Analyzer: english.Analyzer}
	inFrench  = goardex.Language{Name: "fr", Analyzer: french.Analyzer}

	title  = goardex.Multilingual("title", inEnglish, inFrench).WithPositions()
	brand  = goardex.Keyword("brand")
	city   = goardex.Keyword("city")
	year   = goardex.Int64("year")
	price  = goardex.Float64("price")
	posted = goardex.Time("posted")
	boxed  = goardex.Bool("boxed")
	shop   = goardex.Point("shop")

	all = []goardex.Field{title, brand, city, year, price, posted, boxed, shop}
)

func newBuilder(t testing.TB) *Builder {
	t.Helper()
	b, err := NewBuilder(all...)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func set(t testing.TB, b *Builder, key string, f goardex.Filter) {
	t.Helper()
	if err := b.Set(key, f); err != nil {
		t.Fatal(err)
	}
}

func some[T any](r *rand.Rand, from []T) []T {
	out := []T{}
	for range r.IntN(4) {
		out = append(out, from[r.IntN(len(from))])
	}
	return out
}

func one[T any](r *rand.Rand, from []T) T { return from[r.IntN(len(from))] }

var (
	values  = []string{"", "u", "v", "w", "x", "y"}
	years   = []int64{math.MinInt64, -1, 0, 1960, 1969, 1970, math.MaxInt64}
	prices  = []float64{math.Inf(-1), -2.5, math.Copysign(0, -1), 0, 1e-300, 9.5, math.Inf(1)}
	times   = []time.Time{time.UnixMilli(-1), time.UnixMilli(5).Add(999), time.UnixMilli(5), time.Unix(1e9, 0)}
	texts   = []string{"", "the", "diving watch", "Watches for the moon", "montre de plongée", "a steel watch", "watch the watch, diving", "plongée montre montre de plongée"}
	places  = []goardex.LatLon{{Lat: 46.2, Lon: 6.15}, {Lat: 46.5, Lon: 6.6}, {Lat: 47.4, Lon: 8.5}, {}, {Lat: -18, Lon: 179}, {Lat: -17, Lon: -179}, {Lat: 90}}
	phrases = []string{"", "the", "watch", "diving watch", "watch diving", "watch the watch", "for the moon", "montre plongée", "montre de plongée", "montre montre"}
)

func randomBound[T any](r *rand.Rand, from []T) goardex.Bound[T] {
	return []goardex.Bound[T]{{}, goardex.Including(one(r, from)), goardex.Excluding(one(r, from))}[r.IntN(3)]
}

func randomFilter(r *rand.Rand, depth int) goardex.Filter {
	if depth > 0 && r.IntN(3) > 0 {
		var kids []goardex.Filter
		for range r.IntN(4) {
			kids = append(kids, randomFilter(r, depth-1))
		}
		return []goardex.Filter{goardex.And(kids...), goardex.Or(kids...), goardex.Not(randomFilter(r, depth-1))}[r.IntN(3)]
	}
	text := one(r, texts)
	langs := [][]goardex.Language{{inEnglish}, {inFrench}, {inFrench, inEnglish}, {inEnglish, {Name: "de", Analyzer: french.Analyzer}, inFrench}}[r.IntN(4)]
	return one(r, []func() goardex.Filter{
		func() goardex.Filter { return goardex.Filter{} },
		func() goardex.Filter {
			return title.MatchAtLeast(1+r.IntN(4), text, langs[0], langs[1:]...).Weight(2).Filter()
		},
		func() goardex.Filter {
			var qs []goardex.Query
			for range r.IntN(4) {
				qs = append(qs, one(r, []goardex.Query{{}, brand.In("u", "v").Score(1), title.In(langs[0]).Match(one(r, texts)), title.In(langs[0]).MatchAll(one(r, texts))}))
			}
			return one(r, []goardex.Query{goardex.Any(qs...), goardex.All(qs...), goardex.All(qs...).Optional(qs...), goardex.All(qs[:len(qs)/2]...).Optional(qs[len(qs)/2:]...)}).Filter()
		},
		func() goardex.Filter { return brand.In(some(r, values)...) },
		func() goardex.Filter { return city.In(some(r, values)...) },
		func() goardex.Filter {
			return one(r, []goardex.Filter{brand.Has(), year.Has(), title.Has(), boxed.Has(), title.In(inFrench).Has()})
		},
		func() goardex.Filter { return year.Range(randomBound(r, years), randomBound(r, years)) },
		func() goardex.Filter { return price.Range(randomBound(r, prices), randomBound(r, prices)) },
		func() goardex.Filter {
			x := one(r, times)
			return one(r, []goardex.Filter{posted.From(x), posted.After(x), posted.Before(x), posted.UpTo(x)})
		},
		func() goardex.Filter { return year.In(some(r, years)...) },
		func() goardex.Filter { return price.In(some(r, prices)...) },
		func() goardex.Filter { return posted.In(some(r, times)...) },
		func() goardex.Filter { return boxed.Is(r.IntN(2) == 0) },
		func() goardex.Filter { return title.In(langs[0]).Match(text).Filter() },
		func() goardex.Filter { return title.Match(text, langs[0], langs[1:]...).Filter() },
		func() goardex.Filter { return title.MatchAll(text, langs[0], langs[1:]...).Filter() },
		func() goardex.Filter {
			return title.Phrase(one(r, phrases), langs[0], langs[1:]...).Near(one(r, []int{0, 0, 1, 2, 1000})).Filter()
		},
		func() goardex.Filter {
			return title.In(langs[0]).Phrase(one(r, phrases)).Near(r.IntN(3)).Fuzzy(r.IntN(3)).Filter()
		},
		func() goardex.Filter {
			return shop.Within(one(r, []float64{0, 40_000, 60_000, 500_000, 3e7}), one(r, places))
		},
		func() goardex.Filter {
			a, b := one(r, places), one(r, places)
			a.Lat, b.Lat = min(a.Lat, b.Lat), max(a.Lat, b.Lat)
			return shop.Box(a, b)
		},
	})()
}

func randomItem(r *rand.Rand) []goardex.Value {
	item := []goardex.Value{
		title.Value(inEnglish, some(r, texts)...), title.Value(inFrench, some(r, texts)...),
		brand.Value(some(r, values)...), city.Value(some(r, values)...),
		year.Value(some(r, years)...), price.Value(some(r, prices)...), posted.Value(some(r, times)...), boxed.Value(r.IntN(2) == 0),
		shop.Value(some(r, places)...),
	}
	r.Shuffle(len(item), func(i, j int) { item[i], item[j] = item[j], item[i] })
	return item[:r.IntN(len(item)+1)]
}

func check(t *testing.T, r *rand.Rand, x *Index, wishes map[string]goardex.Filter) {
	t.Helper()
	if x.Len() != len(wishes) {
		t.Fatalf("%d wishes, want %d", x.Len(), len(wishes))
	}
	dst := goaring.Of(1, 2, 3) // what was in it must not matter
	for range 15 {
		item := randomItem(r)
		if got, err := x.Match(dst, item...); err != nil || got != dst {
			t.Fatal(got, err)
		}
		var who []uint32
		for key, f := range wishes {
			wish, err := x.Lookup(key)
			if err != nil {
				t.Fatal(err)
			}
			if again, err := x.Key(wish); again != key || err != nil || wish >= x.End() {
				t.Fatalf("wish %d of %d has the key %q, %v; want %q", wish, x.End(), again, err, key)
			}
			want := scan(f, item)
			if want {
				who = append(who, wish)
			}
			if dst.Contains(wish) != want {
				t.Fatalf("Match says %v to %s", !want, show(f))
			}
			if e, err := x.Explain(wish, item...); err != nil || e.Match != want {
				t.Fatalf("Explain says %+v, %v to %s", e, err, show(f))
			}
		}
		if slices.Sort(who); !slices.Equal(slices.Collect(dst.All()), who) { // no number without a wish either
			t.Fatalf("%v match, want %v", dst, who)
		}
	}
}

func show(f goardex.Filter) string { return fmt.Sprintf("%+v", inside.Wish(f)) }

func save(t testing.TB, b *Builder) []byte {
	t.Helper()
	var file bytes.Buffer
	if n, err := b.WriteTo(&file); err != nil || n != int64(file.Len()) {
		t.Fatal(n, err)
	}
	return file.Bytes()
}

func open(t testing.TB, data []byte) *Index {
	t.Helper()
	x, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// Random changes, a few or many between one Index and the next. Each Index must
// still be right after later ones were made, also when it was saved and opened.
func TestScan(t *testing.T) {
	seeds := uint64(150)
	if testing.Short() {
		seeds = 20
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			scanSeed(t, seed)
		})
	}
}

func scanSeed(t *testing.T, seed uint64) {
	r := rand.New(rand.NewPCG(seed, 0))
	b := newBuilder(t)
	wishes := map[string]goardex.Filter{}
	type version struct {
		index  *Index
		wishes map[string]goardex.Filter
	}
	var versions []version
	people := []int{3, 40, 500}[seed%3]
	for range 8 {
		for range r.IntN([]int{3, 100}[r.IntN(2)]) {
			key := fmt.Sprint(r.IntN(people))
			if r.IntN(4) == 0 {
				_, had := wishes[key]
				if b.Remove(key) != had {
					t.Fatalf("Remove says %v", !had)
				}
				delete(wishes, key)
				continue
			}
			f := randomFilter(r, 3)
			err := b.Set(key, f)
			if errors.Is(err, errTooComplex) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			wishes[key] = f
		}
		versions = append(versions, version{b.Index(), maps.Clone(wishes)})
		if r.IntN(3) == 0 {
			b = open(t, save(t, b)).NewBuilder()
		}
	}
	for _, v := range versions {
		check(t, r, v.index, v.wishes)
		data := save(t, v.index.NewBuilder())
		opened := open(t, data)
		check(t, r, opened, v.wishes)
		if !bytes.Equal(save(t, opened.NewBuilder()), data) {
			t.Fatal("opening and saving changed the bytes")
		}
	}
}

func TestSameBytes(t *testing.T) {
	var first []byte
	for range 5 {
		r := rand.New(rand.NewPCG(3, 4))
		b := newBuilder(t)
		for i := range 200 {
			set(t, b, fmt.Sprint(i), randomFilter(r, 1))
		}
		data := save(t, b)
		if first == nil {
			first = data
		}
		if !bytes.Equal(first, data) {
			t.Fatal("the same wishes gave different bytes")
		}
	}
}

// Looking at the wishes on the way does not change what is written.
func TestSameBytesOnTheWay(t *testing.T) {
	build := func(look bool) []byte {
		b := newBuilder(t)
		for i, city := range "aaaabba" {
			set(t, b, fmt.Sprint(i), brand.In(string(city)))
		}
		if look {
			b.Index()
		}
		b.Remove("6")
		if look {
			b = b.Index().NewBuilder()
			b.Remove("5")
		}
		b.Remove("5")
		return save(t, b)
	}
	if !bytes.Equal(build(false), build(true)) {
		t.Error("the same changes gave different bytes")
	}
}

func TestParallel(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	b := newBuilder(t)
	wishes := map[string]goardex.Filter{}
	for i := range 100 {
		key := fmt.Sprint(i)
		wishes[key] = randomFilter(r, 1)
		set(t, b, key, wishes[key])
	}
	x := b.Index()
	var wg sync.WaitGroup
	for seed := range uint64(8) {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(seed, 3))
			for range 50 {
				item := randomItem(r)
				got, err := x.Match(nil, item...)
				for key, wish := range x.wishes() {
					if err != nil || got.Contains(wish) != scan(wishes[key], item) {
						t.Errorf("wrong about %s: %v", key, err)
						return
					}
				}
			}
		})
	}
	for i := range 100 { // the Builder goes on meanwhile
		b.Remove(fmt.Sprint(i))
		b.Index()
	}
	wg.Wait()
}
