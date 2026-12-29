// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
)

// Made-up people and jobs. Each field has so many values, the first ones the
// most common, and people choose one to three of them with the given chance.
var shape = []struct {
	field  goardex.KeywordField
	values int
	chance float64
}{
	{goardex.Keyword("city"), 1000, .9}, {goardex.Keyword("brand"), 300, .4}, {goardex.Keyword("contract"), 6, .3},
	{goardex.Keyword("seniority"), 6, .3}, {goardex.Keyword("department"), 20, .3},
}

var (
	pay  = goardex.Float64("pay")
	name = goardex.Text("title", english.Analyzer)
)

func pick(r *rand.Rand, n int) string {
	u := r.Float64()
	return strconv.Itoa(int(u * u * u * float64(n)))
}

func person(r *rand.Rand, withPay float64) goardex.Filter {
	var f []goardex.Filter
	for _, s := range shape {
		if r.Float64() < s.chance {
			var vs []string
			for range 1 + r.IntN(3) {
				vs = append(vs, pick(r, s.values))
			}
			f = append(f, s.field.In(vs...))
		}
	}
	if r.Float64() < withPay { // or a job that does not say
		f = append(f, goardex.Or(pay.From(float64(30_000+1000*r.IntN(100))), goardex.Not(pay.Has())))
	}
	return goardex.And(f...)
}

func people(tb testing.TB, r *rand.Rand, n int, withPay float64) *Builder {
	fields := []goardex.Field{pay, name}
	for _, s := range shape {
		fields = append(fields, s.field)
	}
	b, err := NewBuilder(fields...)
	if err != nil {
		tb.Fatal(err)
	}
	for i := range n {
		set(tb, b, strconv.Itoa(i), person(r, withPay))
	}
	return b
}

func jobs(r *rand.Rand, n int) [][]goardex.Value {
	items := make([][]goardex.Value, n)
	for i := range items {
		for _, s := range shape {
			items[i] = append(items[i], s.field.Value(pick(r, s.values)))
		}
		items[i] = append(items[i], pay.Value(float64(30_000+r.IntN(100_000))))
	}
	return items
}

// BenchmarkMatch finds who wants each of 400 new jobs, on one core.
func BenchmarkMatch(b *testing.B) {
	for _, n := range []int{70_000, 1_000_000} {
		for _, withPay := range []float64{0, .5} {
			r := rand.New(rand.NewPCG(1, 2))
			w := people(b, r, n, withPay)
			index := w.Index()
			items := jobs(r, 400)
			size := len(save(b, w))
			b.Run(fmt.Sprintf("people=%d/pay=%v", n, withPay), func(b *testing.B) {
				b.ReportAllocs()
				var dst goaring.Bitmap
				found := uint64(0)
				for b.Loop() {
					found = 0
					for _, item := range items {
						if _, err := index.Match(&dst, item...); err != nil {
							b.Fatal(err)
						}
						found += dst.Count()
					}
				}
				b.ReportMetric(float64(found)/400, "matches/job")
				b.ReportMetric(float64(size)/1e6, "MB")
			})
		}
	}
}

// BenchmarkKinds is BenchmarkMatch with 70,000 people, where half of them also
// want something of one kind: a place, two words of a text, or those two side by
// side. The items then have a place, or a text of 200 words, as well.
func BenchmarkKinds(b *testing.B) {
	shop, text := goardex.Point("shop"), goardex.Text("text", english.Analyzer)
	r := rand.New(rand.NewPCG(3, 4))
	towns := make([]goardex.LatLon, 200) // in the middle of Europe
	for i := range towns {
		towns[i] = goardex.LatLon{Lat: 43 + 10*r.Float64(), Lon: 15 * r.Float64()}
	}
	write := func(n int) string { // words of 5,000, the first ones the most common
		words := make([]string, n)
		for i := range words {
			words[i] = "w" + pick(r, 5000)
		}
		return strings.Join(words, " ")
	}
	place := func() goardex.Value { return shop.Value(towns[r.IntN(len(towns))]) }
	words := func() goardex.Value { return text.Value(write(200)) }
	kinds := []struct {
		name string
		item func() goardex.Value // what the items have as well
		want func() goardex.Filter
	}{
		{"nothing", nil, nil},
		{"place", place, func() goardex.Filter { return shop.Within(50_000, towns[r.IntN(len(towns))]) }},
		{"words", words, func() goardex.Filter { return text.MatchAll(write(2)).Filter() }},
		{"phrase", words, func() goardex.Filter { return text.Phrase(write(2)).Filter() }},
	}
	for _, kind := range kinds {
		items := jobs(rand.New(rand.NewPCG(5, 6)), 400)
		if kind.item != nil {
			for i := range items {
				items[i] = append(items[i], kind.item())
			}
		}
		fields := []goardex.Field{pay, shop, text}
		for _, s := range shape {
			fields = append(fields, s.field)
		}
		w, err := NewBuilder(fields...)
		if err != nil {
			b.Fatal(err)
		}
		people := rand.New(rand.NewPCG(1, 2))
		for i := range 70_000 {
			f := person(people, 0)
			if kind.want != nil && i%2 == 0 {
				f = goardex.And(f, kind.want())
			}
			set(b, w, strconv.Itoa(i), f)
		}
		index, size := w.Index(), len(save(b, w))
		b.Run("also="+kind.name, func(b *testing.B) {
			var dst goaring.Bitmap
			found := uint64(0)
			for b.Loop() {
				found = 0
				for _, item := range items {
					if _, err := index.Match(&dst, item...); err != nil {
						b.Fatal(err)
					}
					found += dst.Count()
				}
			}
			b.ReportMetric(float64(found)/400, "matches/job")
			b.ReportMetric(float64(size)/1e6, "MB")
		})
	}
}

func BenchmarkBuild(b *testing.B) {
	for _, n := range []int{70_000, 1_000_000} {
		b.Run(fmt.Sprintf("people=%d", n), func(b *testing.B) {
			for b.Loop() {
				people(b, rand.New(rand.NewPCG(1, 2)), n, .5).Index()
			}
		})
	}
}

// BenchmarkUpdate changes one wish of many and makes the next Index.
func BenchmarkUpdate(b *testing.B) {
	for _, n := range []int{70_000, 1_000_000} {
		r := rand.New(rand.NewPCG(1, 2))
		w := people(b, r, n, .5)
		w.Index()
		b.Run(fmt.Sprintf("people=%d", n), func(b *testing.B) {
			for b.Loop() {
				set(b, w, strconv.Itoa(r.IntN(n)), person(r, .5))
				w.Index()
			}
		})
	}
}

func BenchmarkOpen(b *testing.B) {
	for _, n := range []int{70_000, 1_000_000} {
		data := save(b, people(b, rand.New(rand.NewPCG(1, 2)), n, .5))
		b.Run(fmt.Sprintf("people=%d", n), func(b *testing.B) {
			for b.Loop() {
				open(b, data)
			}
		})
	}
}
