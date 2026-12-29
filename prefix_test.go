// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/analysis/whitespace"
)

// completes is whitespace.Analyzer, with other words that any beginning can become.
type completes struct {
	analysis.Analyzer
	others []string
}

func (c completes) Complete(word []byte) ([]byte, [][]byte) {
	var others [][]byte
	for _, o := range c.others {
		others = append(others, []byte(o))
	}
	return word, others
}

func TestMatchPrefix(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	// It is not in the name of the analyser, so the index opens as it was.
	other := Text("text", completes{whitespace.Analyzer, []string{"zz", "w07", "nowhere"}})
	for _, test := range []struct {
		q    Query
		want int
	}{
		{dText.MatchPrefix("w"), 40},
		{dText.MatchPrefix("w1"), 10},
		{dText.MatchPrefix("w1 "), 0}, // a space ends the word
		{dText.MatchPrefix("w12"), 1},
		{dText.MatchPrefix("w12 "), 1},
		{dText.MatchPrefix("w123"), 0},
		{dText.MatchPrefix("a"), 0},   // before the first word
		{dText.MatchPrefix("zzz"), 0}, // after the last
		{dText.MatchPrefix("often w1"), 10},
		{dText.MatchPrefix("zz w1"), 0},
		{dText.MatchPrefix(""), 0},
		{dText.MatchPrefix("o").Optional(dText.Match("w01")), 80},
		{other.MatchPrefix("w"), 41}, // all of w, and zz
		{other.MatchPrefix("w1"), 12},
		{other.Match("w1"), 0},
	} {
		n, err := ix.NewSearcher().Count(t.Context(), test.q, Filter{})
		if err != nil || n != test.want {
			t.Errorf("%q finds %d, want %d (%v)", test.q.node.text, n, test.want, err)
		}
	}

	// With mistakes.
	for _, test := range []struct {
		q    Query
		want int
	}{
		{dText.Match("oftne").Fuzzy(0), 0},
		{dText.Match("oftne").Fuzzy(1), 80},
		{dText.Match("ofnet").Fuzzy(1), 0},
		{dText.Match("ofetn").Fuzzy(1), 80},
		{dText.Match("w99999999").Fuzzy(2), 0},
		{dText.Match("w012").Fuzzy(2), 3}, // one for every four characters
		{dText.MatchPrefix("ofetn").Fuzzy(1), 80},
		{dText.MatchPrefix("ofet").Fuzzy(1), 80},
		{Any(dText.Match("ofetn"), Query{}).Fuzzy(1), 100},
		{other.MatchPrefix("ofetn").Fuzzy(1), 81}, // and zz
	} {
		n, err := ix.NewSearcher().Count(t.Context(), test.q, Filter{})
		if err != nil || n != test.want {
			t.Errorf("fuzzy %+v finds %d, want %d (%v)", test.q.node, n, test.want, err)
		}
	}
	for _, mistakes := range []int{-1, 3} {
		if _, err := ix.NewSearcher().Count(t.Context(), dText.Match("often").Fuzzy(mistakes), Filter{}); err == nil {
			t.Errorf("forgives %d mistakes", mistakes)
		}
	}
	for want, q := range map[string]Query{`words like "ofetn"`: dText.Match("ofetn"), `words beginning like "ofet"`: dText.MatchPrefix("ofet")} {
		e, err := ix.NewSearcher().Explain(t.Context(), Request{Query: q.Fuzzy(1)}, 0)
		if err != nil || !strings.Contains(fmt.Sprintf("%+v", *e), want) {
			t.Errorf("%v\n%v, not %s", err, e, want)
		}
	}

	// The words count as one.
	e, err := ix.NewSearcher().Explain(t.Context(), Request{Query: dText.MatchPrefix("o")}, 0)
	if err != nil || !strings.Contains(fmt.Sprintf("%+v", *e), `words beginning "o"`) {
		t.Errorf("%v\n%v", err, e)
	}
}

func TestKeywordPrefix(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		f    Filter
		want int
	}{
		{dTags.Prefix("x"), 99},
		{dTags.Prefix("y"), 1},
		{dTags.Prefix("y", "z", "y"), 1},
		{dTags.Prefix("y", "x"), 99},
		{dTags.Prefix(""), 99}, // the last has none
		{dTags.Prefix("xx"), 0},
		{dTags.Prefix("X"), 0},
		{dTags.Prefix(), 0},
		{Not(dTag.Prefix("a")), 50},
	} {
		if n, err := ix.NewSearcher().Count(t.Context(), Query{}, test.f); err != nil || n != test.want {
			t.Errorf("%q finds %d, want %d (%v)", test.f.node.values, n, test.want, err)
		}
	}
	if _, err := ix.NewSearcher().Count(t.Context(), Query{}, Keyword("absent").Prefix("a")); !errors.Is(err, ErrField) {
		t.Error(err)
	}
}

func TestMultilingualPrefix(t *testing.T) {
	fr, en := Language{"fr", french.Analyzer}, Language{"en", standard.Analyzer}
	title := Multilingual("title", fr, en)
	b, err := NewBuilder(title)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range [][2]string{{"Horlogerie de luxe", ""}, {"Engagement", "Horlogs"}, {"", "Horlogerie shop"}} {
		if err := b.Add(title.Value(fr, d[0]), title.Value(en, d[1])); err != nil {
			t.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	ix, err := Open(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"horlog": "[0 2]", "horlogeri": "[0 2]", "horlogerie sh": "[2]", "engagem": "[1]", "horlogeri ": "[]",
	} {
		res, err := ix.Search(t.Context(), Request{Query: title.MatchPrefix(text, fr, en), Limit: 9})
		if err != nil {
			t.Fatal(err)
		}
		found := map[Doc]bool{}
		for _, h := range res.Hits {
			found[h.Doc] = true
		}
		docs := []Doc{}
		for d := range Doc(3) {
			if found[d] {
				docs = append(docs, d)
			}
		}
		if fmt.Sprint(docs) != want {
			t.Errorf("%q finds %v, want %s", text, docs, want)
		}
	}
}

func TestDamagedPrefix(t *testing.T) {
	replace := func(old, new string) func(*parts) {
		return func(p *parts) {
			p.edit(wordsSection, atText, func(b []byte) []byte { return bytes.Replace(b, []byte(old), []byte(new), 1) })
		}
	}
	counts := func(p *parts) { // the first word's
		p.edit(matchesSection, atText, func(b []byte) []byte {
			b[0] = 9 // bytes for each
			return b
		})
	}
	documents := func(p *parts) { // that have the first tag
		p.edit(matchesSection, atTag, func(b []byte) []byte {
			b[0] ^= 0xff
			return b
		})
	}
	for name, test := range map[string]struct {
		change func(*parts)
		q      Query
	}{
		"documents of a keyword": {documents, dTag.Prefix("a").Score(1)},
		"a word of no documents": {replace("often\x50", "often\x00"), dText.MatchPrefix("o")},
		"counts of 9 bytes":      {counts, dText.MatchPrefix("comm")},
		"and in another word":    {counts, Text("text", completes{whitespace.Analyzer, []string{"common", "often"}}).MatchPrefix("q")},
	} {
		ix, err := Open(rewrite(t, sound(t), test.change))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := ix.Search(t.Context(), Request{Query: test.q, Limit: 9}); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
