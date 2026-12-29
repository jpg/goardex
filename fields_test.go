// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/rank"
)

// Each kind of number is a type of its own. If Go could turn one into another, a program
// could write 42.50 to a field of whole numbers, and read 0.
func TestNoConversions(t *testing.T) {
	now := time.Now()
	for _, kinds := range [][]any{
		{goardex.Int64("n"), goardex.Float64("n"), goardex.Time("n")},
		{rank.Exp(goardex.Int64("n"), 1, 1), rank.Exp(goardex.Float64("n"), 1, 1), rank.Exp(goardex.Time("n"), now, time.Hour)},
	} {
		for i, a := range kinds {
			for j, b := range kinds {
				if a, b := reflect.TypeOf(a), reflect.TypeOf(b); a.ConvertibleTo(b) != (i == j) {
					t.Errorf("%v to %v", a, b)
				}
			}
		}
	}
	if n, same, other := goardex.Int64("n"), goardex.Int64("n"), goardex.Int64("m"); n != same || n == other {
		t.Error("fields cannot be compared")
	}
}

func TestFields(t *testing.T) {
	key, text, tag := goardex.Key("key"), goardex.Text("text", french.Analyzer).WithParts(), goardex.Keyword("tag")
	i, f, at := goardex.Int64("i"), goardex.Float64("f"), goardex.Time("at")
	ok, vec, raw := goardex.Bool("ok"), goardex.Vector("vec", 3), goardex.Stored("raw")
	place := goardex.Point("place")
	b, err := goardex.NewBuilder(key, text, tag, i, f, at, ok, vec, raw, place)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Add(key.Value("a"), text.Value("montre"), tag.Value("x"), i.Value(1), f.Value(1), at.Value(time.Unix(0, 0)),
		ok.Value(true), vec.Value([]float32{1, 2, 3}), raw.Value([]byte("abc")), place.Value(geneva)); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(key.Value("b")); err != nil {
		t.Fatal(err)
	}
	var main, second bytes.Buffer
	if err := b.WriteSplit(&main, &second, raw); err != nil {
		t.Fatal(err)
	}
	split := open(t, main.Bytes())
	if last := split.Fields()[8]; last != (goardex.FieldInfo{Name: "raw", Type: "stored"}) {
		t.Errorf("a field in the other file: %+v", last)
	}
	ix, err := split.Join(second.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	got := ix.Fields()
	for n := range got {
		if got[n].Size <= 0 {
			t.Errorf("%s has %d bytes", got[n].Name, got[n].Size)
		}
		got[n].Size = 0
	}
	want := []goardex.FieldInfo{
		{Name: "key", Type: "key", Docs: 2},
		{Name: "text", Type: "text", Docs: 1, Analyzer: "french", AnalyzerVersion: french.Analyzer.Version(), Parts: true},
		{Name: "tag", Type: "keyword", Docs: 1},
		{Name: "i", Type: "int64", Docs: 1},
		{Name: "f", Type: "float64", Docs: 1},
		{Name: "at", Type: "time", Docs: 1},
		{Name: "ok", Type: "bool", Docs: 1},
		{Name: "vec", Type: "vector", Dims: 3, Docs: 1},
		{Name: "raw", Type: "stored", Docs: 1},
		{Name: "place", Type: "point", Docs: 1},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	title := goardex.Multilingual("title", goardex.Language{Name: "en", Analyzer: standard.Analyzer}, goardex.Language{Name: "fr", Analyzer: french.Analyzer})
	fields := open(t, build(t, []goardex.Field{title})).Fields()
	if len(fields) != 2 || fields[0].Name != "title.en" || fields[1].Analyzer != "french" {
		t.Errorf("a multilingual field: %+v", fields)
	}
}
