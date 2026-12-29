// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"bytes"
	"context"
	"errors"
	"math/rand/v2"
	"testing"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
)

// A wish must match exactly the items that the same filter finds in a search. The
// two use the same fields and values, although nobody can wish for some of them.
func TestLikeGoardex(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 9))
	id, photo, about := goardex.Key("id"), goardex.Stored("photo"), goardex.Vector("about", 2)
	fields := append([]goardex.Field{id, photo, about}, all...)
	docs, err := goardex.NewBuilder(fields...)
	if err != nil {
		t.Fatal(err)
	}
	var items [][]goardex.Value
	for i := range 150 {
		item := append(randomItem(r), id.Value(string(rune('A'+i))), photo.Value([]byte("jpeg")), about.Value([]float32{1, 2}))
		items = append(items, item)
		if err := docs.Add(item...); err != nil {
			t.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := docs.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	search, err := goardex.Open(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	b, err := NewBuilder(fields...)
	if err != nil {
		t.Fatal(err)
	}
	var filters []goardex.Filter
	for len(filters) < 2000 {
		f := randomFilter(r, 3)
		if err := b.Set(string(rune(len(filters))), f); err == nil {
			filters = append(filters, f)
		} else if !errors.Is(err, errTooComplex) {
			t.Fatal(err)
		}
	}
	x := b.Index()
	if err := x.Check(fields...); err != nil {
		t.Fatal(err)
	}
	matches := make([]*goaring.Bitmap, len(items))
	for i, item := range items {
		if matches[i], err = x.Match(nil, item...); err != nil {
			t.Fatal(err)
		}
	}
	s := search.NewSearcher()
	for wish, f := range filters {
		found, err := s.Matches(context.Background(), nil, goardex.Query{}, f)
		if err != nil {
			t.Fatal(err)
		}
		for i := range items {
			if got := matches[i].Contains(uint32(wish)); got != found.Contains(uint32(i)) {
				t.Fatalf("item %d: Goarbell says %v, Goardex %v, to %s", i, got, !got, show(f))
			}
		}
	}
}
