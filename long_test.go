// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/goarbell"
)

func TestLongWords(t *testing.T) {
	key, text := goardex.Key("id"), goardex.Text("text", standard.Analyzer).WithPositions()
	longest := strings.Repeat("x", 65535)
	tooLong := longest + "x"
	texts := map[string]string{
		"long":  "steel " + tooLong + " watch",
		"most":  "steel " + longest + " watch",
		"short": "steel watch",
		"only":  tooLong,
	}
	b, err := goardex.NewBuilder(key, text)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"long", "most", "short", "only"} {
		if err := b.Add(key.Value(id), text.Value(texts[id])); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
	var data strings.Builder
	if _, err := b.WriteTo(&data); err != nil {
		t.Fatal(err)
	}
	ix := open(t, []byte(data.String()))
	if err := ix.Verify(); err != nil {
		t.Error(err)
	}
	keys, err := key.Column(ix)
	if err != nil {
		t.Fatal(err)
	}
	wishes, err := goarbell.NewBuilder(key, text)
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		q    goardex.Query
		want string
	}{
		"beside it":        {text.MatchAll("steel watch"), "long most short"},
		"with it":          {text.MatchAll("steel " + tooLong), "long most short"},
		"it alone":         {text.Match(tooLong), ""},
		"the longest":      {text.Match(longest), "most"},
		"phrase over it":   {text.Phrase("steel the watch"), "long most"}, // "the" is left out too
		"phrase with it":   {text.Phrase("steel " + tooLong + " watch"), "long most"},
		"phrase":           {text.Phrase("steel watch"), "short"},
		"still typing it":  {text.MatchPrefix(tooLong), ""},
		"has a text":       {text.Has().Score(1), "long most short only"},
		"begins like them": {text.MatchPrefix("xx"), "most"},
	}
	for name, test := range tests {
		r, err := ix.Search(t.Context(), goardex.Request{Query: test.q, Limit: 9, Sort: []goardex.Order{key.Ascending()}})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		found := map[string]bool{}
		for _, h := range r.Hits {
			id, _ := keys.At(h.Doc)
			found[id] = true
		}
		want := strings.Fields(test.want)
		if len(found) != len(want) {
			t.Errorf("%s: %v, not %v", name, found, want)
		}
		for _, id := range want {
			if !found[id] {
				t.Errorf("%s: %v, not %v", name, found, want)
			}
		}
	}
	// Goarbell gives the same answers, but for words that are still being typed.
	for name, test := range tests {
		if strings.HasPrefix(name, "still") || strings.HasPrefix(name, "begins") {
			continue
		}
		if err := wishes.Set(name, test.q.Filter()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	x := wishes.Index()
	for id, content := range texts {
		met, err := x.Match(nil, key.Value(id), text.Value(content))
		if err != nil {
			t.Fatal(err)
		}
		for n := range x.End() {
			name, err := x.Key(n)
			if err != nil {
				t.Fatal(err)
			}
			if want := slices.Contains(strings.Fields(tests[name].want), id); met.Contains(n) != want {
				t.Errorf("Goarbell, %s, %s: %v, not %v", name, id, !want, want)
			}
		}
	}
}

// blank gives an empty word.
type blank struct{ analysis.Analyzer }

func (blank) Analyze(dst []analysis.Token, _ []byte) []analysis.Token {
	return append(dst, analysis.Token{})
}

func TestEmptyWord(t *testing.T) {
	text := goardex.Text("text", blank{standard.Analyzer})
	b, err := goardex.NewBuilder(text)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Add(text.Value("steel")); err == nil {
		t.Error("no error")
	}
}
