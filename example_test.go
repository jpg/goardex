// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"math"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/rank"
)

// Say what can be searched, add documents, write a file, and search it.
func Example() {
	var (
		name  = goardex.Text("name", english.Analyzer)
		brand = goardex.Keyword("brand")
		year  = goardex.Int64("year")
	)
	b, err := goardex.NewBuilder(name, brand, year)
	if err != nil {
		log.Fatal(err)
	}
	for _, w := range []struct {
		name, brand string
		year        int64
	}{
		{"Diving watch in steel", "Rolex", 1969},
		{"Gold watch for divers", "Omega", 1957},
		{"Racing chronograph", "Heuer", 1963},
	} {
		if err := b.Add(name.Value(w.name), brand.Value(w.brand), year.Value(w.year)); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer // or an *os.File
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}

	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	brands, err := brand.Column(ix)
	if err != nil {
		log.Fatal(err)
	}
	found, err := ix.Search(context.Background(), goardex.Request{
		Query:  name.Match("watches"), // finds "watch" too
		Filter: year.From(1960),
		Limit:  10,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(found.Total, "found")
	for _, hit := range found.Hits {
		fmt.Println(brands.At(hit.Doc))
	}
	// Output:
	// 1 found
	// Rolex true
}

var (
	inEnglish = goardex.Language{Name: "en", Analyzer: english.Analyzer}
	inFrench  = goardex.Language{Name: "fr", Analyzer: french.Analyzer}
)

// The fields, shared by the program that builds and the program that searches.
var (
	slug      = goardex.Key("slug")
	title     = goardex.Multilingual("title", inEnglish, inFrench)
	brand     = goardex.Keyword("brand")
	city      = goardex.Keyword("city")
	region    = goardex.Keyword("region")
	country   = goardex.Keyword("country")
	tier      = goardex.Int64("tier")
	created   = goardex.Time("created")
	embedding = goardex.Vector("embedding", 512)
	card      = goardex.Stored("card")
)

type document struct {
	Slug, Title, TitleFR         string
	Brand, City, Region, Country string
	Tier                         int64
	Created                      time.Time
	Embedding                    []float32
	Card                         []byte
}

var (
	ctx  = context.Background()
	now  = time.Date(2027, time.March, 1, 12, 0, 0, 0, time.UTC)
	docs = []document{
		{"store-manager-paris", "Store Manager", "Directeur de boutique", "acme", "Paris", "Île-de-France", "FR", 1,
			now.AddDate(0, 0, -3), like(1, 0, 0), []byte("Store Manager, Paris")},
		{"stylist-milan", "Stylist", "", "apex", "Milan", "Lombardy", "IT", 2,
			now.AddDate(0, 0, -1), like(0, 1, 0), []byte("Stylist, Milan")},
		{"boutique-director-lyon", "Boutique Director", "Directrice de boutique", "acme", "Lyon", "Auvergne-Rhône-Alpes", "FR", 2,
			now.AddDate(0, 0, -7), like(0.9, 0.1, 0), []byte("Boutique Director, Lyon")},
		{"team-lead-paris", "Team Lead, Boutique", "", "apex", "Paris", "Île-de-France", "FR", 3,
			now.AddDate(0, 0, -14), like(0.6, 0, 0.8), []byte("Team Lead, Paris")},
	}
	ix = index()
)

// like makes an embedding. A real one comes from a model, and has few zeros.
func like(numbers ...float32) []float32 { return append(numbers, make([]float32, 512-len(numbers))...) }

// recency favours new documents, and the first two tiers.
func recency() rank.Signal {
	return rank.Product(
		rank.Gauss(created, now, 7*24*time.Hour),
		rank.Lookup(tier, map[int64]float64{1: 1.25, 2: 1.10}, 1),
	)
}

// index builds an index of the documents.
func index() *goardex.Index {
	b, err := goardex.NewBuilder(slug, title, brand, city, region,
		country, tier, created, embedding, card)
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range docs {
		err := b.Add(
			slug.Value(d.Slug),
			title.Value(inEnglish, d.Title),
			title.Value(inFrench, d.TitleFR), // may be empty
			brand.Value(d.Brand),
			city.Value(d.City),
			region.Value(d.Region),
			country.Value(d.Country),
			tier.Value(d.Tier),
			created.Value(d.Created),
			embedding.Value(d.Embedding),
			card.Value(d.Card),
		)
		if err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	// Stop now if the file does not have these fields, with these types.
	if err := ix.Check(slug, title, brand, created, embedding, card); err != nil {
		log.Fatal(err)
	}
	return ix
}

// Add documents, write them as a file, and open it.
func ExampleBuilder() {
	name, price := goardex.Text("name", english.Analyzer), goardex.Int64("price")
	b, err := goardex.NewBuilder(name, price)
	if err != nil {
		log.Fatal(err)
	}
	for _, w := range []struct {
		name  string
		price int64 // 0 if it is not known
	}{{"Diving watch in steel", 9000}, {"Gold watch", 0}} {
		values := []goardex.Value{name.Value(w.name)}
		if w.price > 0 { // a document need not have every field
			values = append(values, price.Value(w.price))
		}
		if err := b.Add(values...); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer // or an *os.File
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	// Stop now if the file does not have these fields, with these types.
	if err := ix.Check(name, price); err != nil {
		log.Fatal(err)
	}
	for _, f := range ix.Fields() {
		fmt.Println(f.Name, f.Type, f.Docs)
	}
	// Output:
	// name text 2
	// price int64 1
}

// Search for words, and prefer new documents among those that match them.
func ExampleSearcher_Search() {
	cards, err := card.Column(ix) // once, after opening
	if err != nil {
		log.Fatal(err)
	}
	s := ix.NewSearcher() // one for each goroutine
	res, err := s.Search(ctx, goardex.Request{
		// In French, and in English where there is no French title.
		Query: title.Match("directeur de boutique", inFrench, inEnglish),
		Filter: goardex.And(
			brand.In("acme", "apex"),
			created.From(now.AddDate(0, -1, 0)),
		),
		Rank:  rank.Sum(rank.TextOverBest(0).Weight(0.6), recency().Weight(0.4)),
		Limit: 48,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, hit := range res.Hits {
		if raw, ok := cards.At(hit.Doc); ok {
			fmt.Printf("%.3f %s\n", hit.Score, raw)
		}
	}
	// Output:
	// 1.040 Store Manager, Paris
	// 0.820 Boutique Director, Lyon
	// 0.274 Team Lead, Paris
}

// Find the documents most like another, and prefer those in the same place.
func ExampleSearcher_Search_similar() {
	slugs, err := slug.Column(ix) // once, after opening
	if err != nil {
		log.Fatal(err)
	}
	doc, err := ix.Lookup("store-manager-paris")
	if err != nil {
		log.Fatal(err)
	}
	res, err := ix.Search(ctx, goardex.Request{
		Filter: goardex.Not(goardex.Docs(doc)),
		Rank: rank.Sum(
			rank.Like(embedding, doc).Weight(0.5),
			rank.Closest(doc,
				rank.Level(1.0, country, city),
				rank.Level(0.5, country, region),
				rank.Level(0.2, country),
			).Weight(0.3),
			recency().Weight(0.2),
		),
		Limit: 6,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, hit := range res.Hits {
		name, _ := slugs.At(hit.Doc)
		fmt.Printf("%.3f %s\n", hit.Score, name)
	}
	// Output:
	// 0.667 boutique-director-lyon
	// 0.613 team-lead-paris
	// 0.217 stylist-milan
}

// Rank every document for one person with the program's own function. Words
// help a document's score and are not required.
func ExampleSearcher_Search_recommend() {
	slugs, err := slug.Column(ix) // once, after opening
	if err != nil {
		log.Fatal(err)
	}
	brands, err := brand.Column(ix)
	if err != nil {
		log.Fatal(err)
	}
	liked := map[string]float64{"acme": 1, "apex": 0.4}
	seen := []string{"store-manager-paris", "stylist-milan"}

	res, err := ix.Search(ctx, goardex.Request{
		Query: goardex.Everything(0).Optional(
			title.Match("store manager", inEnglish),
			title.Match("team lead", inEnglish),
		),
		Filter: goardex.Not(slug.In(seen...)),
		Rank: rank.Func(func(m rank.Match) float64 {
			name, _ := brands.At(m.Doc)
			return 0.7*liked[name] + 0.3*m.Text/math.Max(m.Best, 5)
		}),
		Limit: 1000,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, hit := range res.Hits {
		name, _ := slugs.At(hit.Doc)
		fmt.Printf("%.3f %s\n", hit.Score, name)
	}
	// Output:
	// 0.700 boutique-director-lyon
	// 0.400 team-lead-paris
}

// titles makes a small index.
func titles(field goardex.TextField, all ...string) *goardex.Index {
	b, err := goardex.NewBuilder(field)
	if err != nil {
		log.Fatal(err)
	}
	for _, t := range all {
		if err := b.Add(field.Value(t)); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	return ix
}

// Search while someone types.
func ExampleTextField_MatchPrefix() {
	title := goardex.Text("title", english.Analyzer)
	s := titles(title, "Diving watches", "Diving in cold water", "A watch for the moon").NewSearcher()
	for _, typed := range []string{"div", "diving wat", "diving watch"} {
		n, err := s.Count(ctx, title.MatchPrefix(typed), goardex.Filter{})
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(typed, n)
	}
	// Output:
	// div 2
	// diving wat 2
	// diving watch 1
}

// Suggest brands while someone types the name of one.
func ExampleKeywordField_Prefix() {
	brand := goardex.Keyword("brand")
	b, err := goardex.NewBuilder(brand)
	if err != nil {
		log.Fatal(err)
	}
	for _, name := range []string{"Cartier", "Omega", "Cartier", "Carven", "Chanel"} {
		if err := b.Add(brand.Value(name)); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	res, err := ix.Search(ctx, goardex.Request{
		Filter: brand.Prefix("Car"),
		Tally:  []goardex.Tally{brand.Tally(10)},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Tallies[0].Values)
	// Output:
	// [{Cartier 2} {Carven 1}]
}

// Forgive typing errors, but only if there is nothing with the words as they are.
func ExampleQuery_Fuzzy() {
	title := goardex.Text("title", english.Analyzer)
	s := titles(title, "Installing Kubernetes", "Kubernetes and its networks", "Docker").NewSearcher()
	query := title.MatchAll("kuberentes network")
	for mistakes := range 3 {
		n, err := s.Count(ctx, query.Fuzzy(mistakes), goardex.Filter{})
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(mistakes, n)
		if n > 0 {
			break
		}
	}
	// Output:
	// 0 0
	// 1 1
}

// Put the documents with a phrase first, and still find the others.
func ExampleTextField_Phrase() {
	title := goardex.Text("title", english.Analyzer).WithPositions()
	s := titles(title, "Watch for diving", "Watch my diving watch", "A diving titanium watch").NewSearcher()
	for _, q := range []goardex.Query{
		title.Phrase("diving watches"),
		title.Phrase("diving watches").Near(1),
		title.Match("diving watches").Optional(title.Phrase("diving watches")),
	} {
		res, err := s.Search(ctx, goardex.Request{Query: q, Limit: 10})
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(res.Total, "found, first", res.Hits[0].Doc)
	}
	// Output:
	// 1 found, first 1
	// 2 found, first 1
	// 3 found, first 1
}

// Score documents in a way of your own: here, a word counts for more near the beginning.
func ExampleTextField_Words() {
	title := goardex.Text("title", english.Analyzer).WithPositions()
	ix := titles(title, "Watch for diving", "A diver's watch", "Strap for a diving watch, or for any watch")
	words, err := title.Words(ix) // once, after opening
	if err != nil {
		log.Fatal(err)
	}
	found, err := words.Find("watch")
	if err != nil {
		log.Fatal(err)
	}
	for found.Next() {
		places, err := found.Positions()
		if err != nil {
			log.Fatal(err)
		}
		score := 0.0
		for _, at := range places {
			score += 1 / float64(1+at)
		}
		fmt.Printf("%d has it %d times in %d words, at %v: %.2f\n",
			found.Doc(), found.Count(), words.Length(found.Doc()), places, score)
	}
	fmt.Printf("%d documents of %d, with %.1f words on average\n",
		found.Docs(), words.Docs(), float64(words.Total())/float64(words.Docs()))
	// Output:
	// 0 has it 1 times in 2 words, at [0]: 1.00
	// 1 has it 1 times in 2 words, at [2]: 0.33
	// 2 has it 2 times in 4 words, at [4 8]: 0.31
	// 3 documents of 3, with 2.7 words on average
}

// Find what is near a place, the nearest first.
func ExamplePointField() {
	name, at := goardex.Stored("name"), goardex.Point("at")
	b, err := goardex.NewBuilder(name, at)
	if err != nil {
		log.Fatal(err)
	}
	for city, place := range map[string]goardex.LatLon{
		"Lausanne": {Lat: 46.5197, Lon: 6.6323}, "Paris": {Lat: 48.8566, Lon: 2.3522}, "Annecy": {Lat: 45.8992, Lon: 6.1294},
	} {
		if err := b.Add(name.Value([]byte(city)), at.Value(place)); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	names, err := name.Column(ix)
	if err != nil {
		log.Fatal(err)
	}
	places, err := at.Column(ix)
	if err != nil {
		log.Fatal(err)
	}

	geneva := goardex.LatLon{Lat: 46.2044, Lon: 6.1432}
	res, err := ix.Search(ctx, goardex.Request{
		Filter: at.Within(100_000, geneva), // metres
		Sort:   []goardex.Order{at.Nearest(geneva)},
		Limit:  10,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, h := range res.Hits {
		city, _ := names.At(h.Doc)
		place, _ := places.At(h.Doc)
		fmt.Printf("%s, %.0f km\n", city, geneva.Distance(place)/1000)
	}
	// Output:
	// Annecy, 34 km
	// Lausanne, 51 km
}

// Find the documents whose vectors are most like one, such as that of a question.
func ExampleVectorField() {
	name, meaning := goardex.Key("name"), goardex.Vector("meaning", 3)
	b, err := goardex.NewBuilder(name, meaning)
	if err != nil {
		log.Fatal(err)
	}
	for _, d := range []struct {
		name    string
		meaning []float32 // from a model, with more numbers than here
	}{{"diver", []float32{1, 0.1, 0}}, {"necklace", []float32{0, 0.2, 1}}, {"chronograph", []float32{0.7, 0.7, 0}}} {
		if err := b.Add(name.Value(d.name), meaning.Value(d.meaning)); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	names, err := name.Column(ix)
	if err != nil {
		log.Fatal(err)
	}
	res, err := ix.Search(ctx, goardex.Request{
		Filter: meaning.Has(),
		Rank:   rank.Similar(meaning, []float32{1, 0, 0}),
		Limit:  2,
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, hit := range res.Hits {
		found, _ := names.At(hit.Doc)
		fmt.Printf("%s %.2f\n", found, hit.Score)
	}
	// Output:
	// diver 1.00
	// chronograph 0.71
}

// Show how many results each filter would give, beside the results.
func ExampleRequest_refine() {
	id, brand, city, price := goardex.Key("id"), goardex.Keyword("brand"), goardex.Keyword("city"), goardex.Int64("price")
	b, err := goardex.NewBuilder(id, brand, city, price)
	if err != nil {
		log.Fatal(err)
	}
	for i, w := range []struct {
		brand, city string
		price       int64
	}{{"Rolex", "Geneva", 9000}, {"Rolex", "Paris", 700}, {"Omega", "Geneva", 5000}, {"Omega", "Geneva", 800}, {"Tudor", "Paris", 3000}} {
		if err := b.Add(id.Value(fmt.Sprint(i)), brand.Value(w.brand), city.Value(w.city), price.Value(w.price)); err != nil {
			log.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		log.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		log.Fatal(err)
	}
	res, err := ix.Search(ctx, goardex.Request{
		Refine: []goardex.Filter{brand.In("Rolex"), city.In("Geneva")}, // what somebody has chosen
		Tally:  []goardex.Tally{brand.Tally(10), city.Tally(10), price.Tally(0, 1000)},
		Limit:  10,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(res.Total, "found")
	fmt.Println("Brands in Geneva:", res.Tallies[0].Values)
	fmt.Println("Cities with Rolex:", res.Tallies[1].Values)
	fmt.Println("Under 1000, and from there:", res.Tallies[2].Ranges)
	// Output:
	// 1 found
	// Brands in Geneva: [{Omega 2} {Rolex 1}]
	// Cities with Rolex: [{Geneva 1} {Paris 1}]
	// Under 1000, and from there: [0 1]
}
