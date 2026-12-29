// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/analysis/whitespace"
)

// without is whitespace.Analyzer with a stopword of its own.
type without struct {
	analysis.Analyzer
	word string
}

func (a without) Name() string { return "without " + a.word }

func (a without) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return slices.DeleteFunc(a.Analyzer.Analyze(dst, text), func(t analysis.Token) bool { return string(t.Word) == a.word })
}

// TestMultilingual checks each document's score against a search of the one
// language that it should be looked at in.
func TestMultilingual(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	var all []goardex.Language
	for i, w := range []string{"w0", "w1", "w2"} {
		all = append(all, goardex.Language{Name: fmt.Sprint("l", i), Analyzer: without{whitespace.Analyzer, w}})
	}
	absent := goardex.Language{Name: "absent", Analyzer: without{whitespace.Analyzer, "w3"}}
	field, key := goardex.Multilingual("text", all...), goardex.Key("id")
	text := func(most int) string {
		var out []string
		for range r.IntN(most + 1) {
			out = append(out, fmt.Sprint("w", r.IntN(6)))
		}
		return strings.Join(out, " ")
	}
	for range 60 {
		b, err := goardex.NewBuilder(key, field)
		if err != nil {
			t.Fatal(err)
		}
		n := 1 + r.IntN(80)
		has := make([][3]bool, n)
		for d := range n {
			values := []goardex.Value{key.Value(fmt.Sprint(d))}
			for i, l := range all {
				v := text(8)
				has[d][i] = v != ""
				values = append(values, field.Value(l, v))
			}
			if err := b.Add(values...); err != nil {
				t.Fatal(err)
			}
		}
		var file bytes.Buffer
		if _, err := b.WriteTo(&file); err != nil {
			t.Fatal(err)
		}
		ix, err := goardex.Open(file.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		scores := func(q goardex.Query) map[goardex.Doc]float64 {
			res, err := ix.Search(t.Context(), goardex.Request{Query: q, Limit: n})
			if err != nil {
				t.Fatal(err)
			}
			out := map[goardex.Doc]float64{}
			for _, h := range res.Hits {
				out[h.Doc] = h.Score
			}
			if len(out) != res.Total {
				t.Fatalf("%d hits of %d", len(out), res.Total)
			}
			return out
		}
		for range 30 {
			// Some of the languages in any order, and one that the field lacks.
			list := append(slices.Clone(all), absent)
			r.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
			list = list[:1+r.IntN(len(list))]
			query, least := text(5), 1+r.IntN(3)

			// What the other languages look for, unless nothing is left.
			own := list[0].Analyzer.(without).word
			kept := slices.DeleteFunc(strings.Fields(query), func(w string) bool { return w == own })
			others := strings.Join(kept, " ")
			if others == "" {
				others = query
			}
			want := map[goardex.Doc]float64{}
			for d := range n {
				for _, l := range list {
					i := slices.IndexFunc(all, func(x goardex.Language) bool { return x.Name == l.Name })
					if i < 0 || !has[d][i] {
						continue
					}
					if s, ok := scores(goardex.All(field.In(l).MatchAtLeast(least, others),
						goardex.Docs(goardex.Doc(d)).Score(0)))[goardex.Doc(d)]; ok {
						want[goardex.Doc(d)] = s
					}
					break
				}
			}
			if got := scores(field.MatchAtLeast(least, query, list[0], list[1:]...)); fmt.Sprint(got) != fmt.Sprint(want) {
				t.Fatalf("%d of %q in %v\n got %v\nwant %v", least, query, list, got, want)
			}
		}
	}
}

func TestMultilingualFrench(t *testing.T) {
	fr := goardex.Language{Name: "fr", Analyzer: french.Analyzer}
	en := goardex.Language{Name: "en", Analyzer: standard.Analyzer}
	title, other := goardex.Multilingual("title", en, fr), goardex.Multilingual("other", en)
	b, err := goardex.NewBuilder(title, other)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range [][3]string{
		0: {"Store Manager", "Directrice de boutique", ""},
		1: {"Boutique Host", "", ""},                   // no French
		2: {"Chef de Partie", "", "chef de rang"},      // "de" is no reason to find it
		3: {"Boutique Host", "Hôte d'accueil", "l'or"}, // has French, without the word
	} {
		if err := b.Add(title.Value(en, d[0]), title.Value(fr, d[1]), other.Value(en, d[2])); err != nil {
			t.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Check(title, other, title.In(fr)); err != nil {
		t.Error(err)
	}
	// Each language is a field of the file, but the program splits off the whole.
	var first, second bytes.Buffer
	if err := b.WriteSplit(&first, &second, title); err != nil {
		t.Fatal(err)
	}
	one, two := open(t, first.Bytes()), open(t, second.Bytes())
	if !one.Has(other) || one.Has(title.In(en)) || one.Has(title.In(fr)) || !two.Has(title) || two.Has(other) {
		t.Error("a field is in the wrong file")
	}
	const search = "directeur de boutique"
	for _, test := range []struct {
		name string
		q    goardex.Query
		want string
	}{
		{"French, then English", title.Match(search, fr, en), "[0 1]"},
		{"French only", title.Match(search, fr), "[0]"},
		{"English, then French", title.Match(search, en, fr), "[1 2 3]"},
		{"every word", title.MatchAll(search, fr, en), "[0]"},
		{"a field without French", other.Match(search, fr, en), "[]"},
		{"only words that French leaves out", other.Match("de", fr, en), "[2]"},
		{"a field without any of them", other.Match(search, fr), "[]"},
		{"both at once", goardex.Any(title.In(fr).Match("hote"), title.In(en).Match("host")), "[1 3]"},
		{"in either language", title.Has().Score(1), "[0 1 2 3]"},
		{"in French", title.In(fr).Has().Score(1), "[0 3]"},
	} {
		res, err := ix.Search(t.Context(), goardex.Request{Query: test.q, Limit: 9})
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		docs := []goardex.Doc{}
		for _, h := range res.Hits {
			docs = append(docs, h.Doc)
		}
		slices.Sort(docs)
		if fmt.Sprint(docs) != test.want {
			t.Errorf("%s: %v, want %s", test.name, docs, test.want)
		}
	}

	de := goardex.Language{Name: "de", Analyzer: standard.Analyzer}
	if err := ix.Check(goardex.Multilingual("title", en, fr, de)); !errors.Is(err, goardex.ErrField) {
		t.Errorf("a language that the index does not have: %v", err)
	}
	if err := ix.Check(goardex.Multilingual("title", goardex.Language{Name: "fr", Analyzer: standard.Analyzer})); !errors.Is(err, goardex.ErrAnalyzer) {
		t.Errorf("another analyser: %v", err)
	}
	for name, f := range map[string]goardex.Field{
		"no languages": goardex.Multilingual("a"), "twice": goardex.Multilingual("a", en, en),
		"no name": goardex.Multilingual("", en), "a language without a name": goardex.Multilingual("a", goardex.Language{Analyzer: standard.Analyzer}),
		"no analyser": goardex.Multilingual("a", goardex.Language{Name: "en"}),
	} {
		if _, err := goardex.NewBuilder(f); err == nil {
			t.Errorf("NewBuilder with %s", name)
		}
	}
}
