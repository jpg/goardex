// SPDX-License-Identifier: Apache-2.0

package goarbell_test

import (
	"bytes"
	"cmp"
	"fmt"
	"log"
	"slices"
	"sync/atomic"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/goarbell"
)

// Fields are declared once, and shared by the program that builds the index and
// the one that matches.
var (
	title = goardex.Text("title", english.Analyzer)
	brand = goardex.Keyword("brand")
	metal = goardex.Keyword("case")
	year  = goardex.Int64("year")
	price = goardex.Float64("price")
)

// Collectors say which watches they are looking for, and a watch comes up for
// sale.
func Example() {
	b, err := goarbell.NewBuilder(title, brand, metal, year, price)
	if err != nil {
		log.Fatal(err)
	}
	for key, wish := range map[string]goardex.Filter{
		// A steel Daytona from before 1970.
		"ann": goardex.And(title.MatchAll("daytona").Filter(), metal.In("steel"), year.Before(1970)),
		// Any Rolex but a gold one, up to 50,000 if it has a price.
		"ben": goardex.And(brand.In("Rolex"), goardex.Not(metal.In("gold")),
			goardex.Or(price.UpTo(50_000), goardex.Not(price.Has()))),
		"cleo": brand.In("Patek Philippe", "Omega"),
	} {
		if err := b.Set(key, wish); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer // or an os.File
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}

	ix, err := goarbell.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	who, err := ix.Match(nil,
		title.Value("Cosmograph Daytona, reference 6239"),
		brand.Value("Rolex"),
		metal.Value("steel"),
		year.Value(1968),
	)
	if err != nil {
		log.Fatal(err)
	}
	var keys []string
	for wish := range who.All() {
		key, _ := ix.Key(wish)
		keys = append(keys, key)
	}
	slices.Sort(keys)
	fmt.Println(keys)
	// Output: [ann ben]
}

// The caller ranks those who are left, by whatever it knows of them.
func ExampleIndex_Match_rank() {
	b, _ := goarbell.NewBuilder(brand)
	for _, key := range []string{"ann", "ben", "cleo", "dan"} {
		if err := b.Set(key, brand.In("Omega")); err != nil {
			log.Fatal(err)
		}
	}
	ix := b.Index()
	who, err := ix.Match(nil, brand.Value("Omega"))
	if err != nil {
		log.Fatal(err)
	}

	told := goaring.Of(3) // dan has heard of it already
	goaring.AndNot(who, who, told)

	score := []float64{0.2, 0.9, 0.4, 0.8} // by the number of the wish
	best := slices.SortedFunc(who.All(), func(a, b uint32) int {
		return cmp.Compare(score[b], score[a])
	})
	key, _ := ix.Key(best[0])
	fmt.Println(who.Count(), key)
	// Output: 3 ben
}

// Wishes can change while other goroutines match. Those use the last Index until
// the next one is ready.
func ExampleBuilder_Index() {
	b, _ := goarbell.NewBuilder(brand)
	var live atomic.Pointer[goarbell.Index]
	live.Store(b.Index())
	count := func() uint64 {
		who, _ := live.Load().Match(nil, brand.Value("Omega"))
		return who.Count()
	}

	if err := b.Set("ann", brand.In("Omega")); err != nil {
		log.Fatal(err)
	}
	fmt.Println(count())
	live.Store(b.Index())
	fmt.Println(count())
	b.Remove("ann")
	live.Store(b.Index())
	fmt.Println(count())
	// Output:
	// 0
	// 1
	// 0
}

// Explain says why somebody did not hear of something.
func ExampleIndex_Explain() {
	b, _ := goarbell.NewBuilder(brand, year)
	if err := b.Set("ann", goardex.And(brand.In("Rolex", "Tudor"), year.Before(1970))); err != nil {
		log.Fatal(err)
	}
	ix := b.Index()
	wish, err := ix.Lookup("ann")
	if err != nil {
		log.Fatal(err)
	}
	e, err := ix.Explain(wish, brand.Value("Rolex"), year.Value(1972))
	if err != nil {
		log.Fatal(err)
	}
	for _, part := range e.Parts {
		fmt.Println(part.Match, part.Name)
	}
	// Output:
	// true brand is "Rolex" or "Tudor"
	// false year is up to 1969
}
