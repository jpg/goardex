// SPDX-License-Identifier: Apache-2.0

package syntax_test

import (
	"bytes"
	"context"
	"fmt"
	"log"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/syntax"
)

// Answer a search box.
func Example() {
	title := goardex.Text("title", english.Analyzer).WithPositions() // for phrases
	brand := goardex.Keyword("brand")
	titles := []string{"A diving watch in steel", "Diving watch, quartz", "A watch for diving", "Diving watches"}
	b, err := goardex.NewBuilder(title, brand)
	if err != nil {
		log.Fatal(err)
	}
	for i, t := range titles {
		if err := b.Add(title.Value(t), brand.Value([]string{"Rolex", "Rolex", "Omega", "Omega"}[i])); err != nil {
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

	look := func(p syntax.Part) goardex.Query {
		switch {
		case p.Field == "brand":
			return brand.In(p.Text).Score(0)
		case p.Quoted:
			return title.Phrase(p.Text)
		case p.Open || p.Begins:
			return title.MatchPrefix(p.Text)
		}
		return title.MatchAll(p.Text)
	}
	for _, typed := range []string{`div`, `"diving watch"`, `"diving watch" -quartz`, `brand:Omega OR steel watch`} {
		query := syntax.Parse(typed, "brand").Query(look)
		res, err := ix.Search(context.Background(), goardex.Request{Query: query, Sort: []goardex.Order{brand.Descending()}, Limit: 10})
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(typed)
		for _, hit := range res.Hits {
			fmt.Println("  ", titles[hit.Doc])
		}
	}
	// Output:
	// div
	//    A diving watch in steel
	//    Diving watch, quartz
	//    A watch for diving
	//    Diving watches
	// "diving watch"
	//    A diving watch in steel
	//    Diving watch, quartz
	//    Diving watches
	// "diving watch" -quartz
	//    A diving watch in steel
	//    Diving watches
	// brand:Omega OR steel watch
	//    A diving watch in steel
	//    A watch for diving
	//    Diving watches
}
