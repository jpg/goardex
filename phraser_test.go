// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
	"unicode"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/goarbell"
	"github.com/jpg/goardex/highlight"
)

// camel finds the parts of words like someThing, and the whole word in the place of the
// first part. In a phrase it finds only the parts.
type camel struct{}

func (camel) Name() string    { return "camel" }
func (camel) Version() uint32 { return 1 }

func (camel) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return camelWords(dst, text, true)
}

func (camel) AnalyzePhrase(dst []analysis.Token, text []byte) []analysis.Token {
	return camelWords(dst, text, false)
}

func camelWords(dst []analysis.Token, text []byte, whole bool) []analysis.Token {
	position := 0
	for start, end := range analysis.Words(text) {
		first, from := position, start
		for i, r := range string(text[start:end]) {
			if at := start + i; at > from && unicode.IsUpper(r) {
				dst = append(dst, analysis.Token{Word: bytes.ToLower(text[from:at]), Start: from, End: at, Position: position})
				from, position = at, position+1
			}
		}
		dst = append(dst, analysis.Token{Word: bytes.ToLower(text[from:end]), Start: from, End: end, Position: position})
		if position > first && whole {
			dst = append(dst, analysis.Token{Word: bytes.ToLower(text[start:end]), Start: start, End: end, Position: first})
		}
		position++
	}
	return dst
}

// An analyser that is not a Phraser asks for the whole word too.
type noPhraser struct{ analysis.Analyzer }

func TestPhraser(t *testing.T) {
	key := goardex.Key("id")
	text := goardex.Text("text", camel{}).WithPositions()
	xx, yy := goardex.Language{Name: "xx", Analyzer: camel{}}, goardex.Language{Name: "yy", Analyzer: camel{}}
	many := goardex.Multilingual("many", xx, yy).WithPositions()
	texts := []string{"someThing else", "some thing else", "something else", "else someThing"}
	b, err := goardex.NewBuilder(key, text, many)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range texts {
		if err := b.Add(key.Value(fmt.Sprint(i)), text.Value(s), many.Value(yy, s)); err != nil {
			t.Fatal(err)
		}
	}
	var data bytes.Buffer
	if _, err := b.WriteTo(&data); err != nil {
		t.Fatal(err)
	}
	ix := open(t, data.Bytes())
	plain := goardex.Text("text", noPhraser{camel{}}).WithPositions()
	for name, test := range map[string]struct {
		q    goardex.Query
		want []uint32
	}{
		"someThing else":            {text.Phrase("someThing else"), []uint32{0, 1}},
		"some thing else":           {text.Phrase("some thing else"), []uint32{0, 1}},
		"something":                 {text.Phrase("something"), []uint32{0, 2, 3}},
		"something else":            {text.Phrase("something else"), []uint32{2}},
		"not a Phraser":             {plain.Phrase("someThing else"), []uint32{0}},
		"no phrase":                 {text.MatchAll("someThing else"), []uint32{0, 3}},
		"several languages":         {many.Phrase("someThing else", xx, yy), []uint32{0, 1}},
		"several, but not a phrase": {many.MatchAll("someThing else", xx, yy), []uint32{0, 3}},
	} {
		found, err := ix.NewSearcher().Matches(t.Context(), nil, test.q, goardex.Filter{})
		if err != nil {
			t.Fatal(name, err)
		}
		if got := slices.Collect(found.All()); !slices.Equal(got, test.want) {
			t.Errorf("%s: %v, not %v", name, got, test.want)
		}
	}

	wishes, err := goarbell.NewBuilder(text)
	if err != nil {
		t.Fatal(err)
	}
	if err := wishes.Set("a", text.Phrase("someThing else").Filter()); err != nil {
		t.Fatal(err)
	}
	for i, s := range texts {
		met, err := wishes.Index().Match(nil, text.Value(s))
		if err != nil {
			t.Fatal(err)
		}
		if met.IsEmpty() != (i > 1) {
			t.Errorf("Goarbell, %q: %v", s, !met.IsEmpty())
		}
	}

	marked := ""
	for _, p := range highlight.New(text.Phrase("someThing else")).Mark(text, "someThing else, some") {
		if p.Match {
			marked += "[" + p.Text + "]"
		} else {
			marked += p.Text
		}
	}
	if want := "[some][Thing] [else], some"; marked != want {
		t.Errorf("marked %q, not %q", marked, want)
	}
}
