// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/analysis/whitespace"
)

func TestMatchInside(t *testing.T) {
	without := dText
	without.parts = false
	for name, data := range map[string][]byte{
		"with parts":    sound(t),
		"without parts": rewrite(t, sound(t), func(p *parts) { p.drop(partsSection, atText) }),
	} {
		ix, err := Open(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := ix.Verify(); err != nil {
			t.Error(name, err)
		}
		ix.skipFrom = 0
		s := ix.NewSearcher()
		for _, test := range []struct {
			q    Query
			want int
		}{
			{dText.MatchInside("01"), 1},
			{dText.MatchInside("w"), 40},
			{dText.MatchInside("w01"), 1},
			{dText.MatchInside("ft"), 80},
			{dText.MatchInside("fte"), 80},
			{dText.MatchInside("fte 01"), 1},
			{dText.MatchInside("ommo").Fuzzy(2), 99},
			{dText.MatchInside("common"), 99},
			{dText.MatchInside("commons"), 0},
			{dText.MatchInside("zzz"), 0},
			{dText.MatchInside("w0101"), 0},
			{dText.MatchInside(""), 0},
			{without.MatchInside("fte"), 80},
		} {
			if n, err := s.Count(t.Context(), test.q, Filter{}); err != nil || n != test.want {
				t.Errorf("%s: %q: %d documents, not %d, and error %v", name, test.q.node.text, n, test.want, err)
			}
			if r, err := s.Search(t.Context(), Request{Query: test.q, Limit: 5}); err != nil || len(r.Hits) != min(test.want, 5) {
				t.Errorf("%s: searching %q: %v", name, test.q.node.text, err)
			}
		}
		e, err := s.Explain(t.Context(), Request{Query: dText.MatchInside("w01")}, 1)
		if err != nil || !strings.Contains(fmt.Sprint(*e), `words with "w01" inside`) {
			t.Errorf("%s: %v, and error %v", name, e, err)
		}
	}
}

// partsIndex has thousands of words, so that lists of blocks are long.
func partsIndex(t *testing.T, seed uint64, parts bool) (*Index, []string) {
	f := Text("text", whitespace.Analyzer)
	if parts {
		f = f.WithParts()
	}
	b, err := NewBuilder(f)
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(seed, 5))
	var words []string
	for range 3000 {
		w := make([]byte, 1+r.IntN(9))
		for i := range w {
			w[i] = "abcdefgh\x00\xff"[min(r.IntN(10), r.IntN(10))]
		}
		words = append(words, string(w))
		if err := b.Add(f.Value(string(w))); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	ix, err := Open(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Verify(); err != nil {
		t.Fatal(err)
	}
	return ix, words
}

// Whatever is searched for, the parts give the documents that every word gives.
func TestPartsOfManyWords(t *testing.T) {
	f := Text("text", whitespace.Analyzer)
	with, words := partsIndex(t, 1, true)
	r := rand.New(rand.NewPCG(2, 5))
	s := with.NewSearcher()
	for range 1000 {
		w := words[r.IntN(len(words))]
		from := r.IntN(len(w))
		part := w[from : from+1+r.IntN(len(w)-from)]
		if r.IntN(4) == 0 {
			part += "ab"
		}
		found, err := s.Matches(t.Context(), nil, f.MatchInside(part), Filter{})
		if err != nil {
			t.Fatal(err)
		}
		for i, w := range words {
			if found.Contains(uint32(i)) != strings.Contains(w, part) {
				t.Fatalf("%q in %q: %v", part, w, found.Contains(uint32(i)))
			}
		}
	}
}

// Files join into one with parts if any of them has parts.
func TestMergeParts(t *testing.T) {
	with, _ := partsIndex(t, 1, true)
	without, _ := partsIndex(t, 2, false)
	for _, test := range []struct {
		files []*Index
		want  bool
	}{{[]*Index{without, with}, true}, {[]*Index{with, without}, true}, {[]*Index{without, without}, false}} {
		all, err := compose(test.files, make([]*goaring.Bitmap, 2))
		if err != nil {
			t.Fatal(err)
		}
		if all.Fields()[0].Parts {
			t.Error("not every file has parts")
		}
		var out bytes.Buffer
		if err := Merge(&out, all); err != nil {
			t.Fatal(err)
		}
		ix, err := Open(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if err := ix.Verify(); err != nil || ix.Fields()[0].Parts != test.want {
			t.Error(ix.Fields(), err)
		}
	}
}

// Open does not read the lists of blocks, so a search says that they are damaged.
func TestDamagedParts(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	p := ix.fields[atText].parts
	start := func(s string) int {
		_, at := p.row(p.from(three([]byte(s))))
		return partsHeader + len(p.rows) + int(at)
	}
	bad := `field "text": the blocks of a part of words`
	for _, test := range []struct{ damaged, search, want string }{
		{"fte", "fte", bad}, {"fte", "ft", bad}, {"fte", "often", bad}, {"fte", "w01", ""},
	} {
		ix, err := Open(rewrite(t, sound(t), func(p *parts) { p.put(partsSection, atText, start(test.damaged), 0x7f, 1) }))
		if err != nil {
			t.Fatal(err)
		}
		_, err = ix.NewSearcher().Count(t.Context(), dText.MatchInside(test.search), Filter{})
		checkDamage(t, err, test.want)
		checkDamage(t, ix.Verify(), `field "text": parts are not those of the words`)
	}

	// The block itself can be damaged too.
	ix, err = Open(rewrite(t, sound(t), func(p *parts) {
		p.edit(wordsSection, atText, func(b []byte) []byte {
			b[len(b)-1] = 0 // zz, which is last, no times in its document
			return b
		})
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = ix.NewSearcher().Count(t.Context(), dText.MatchInside("zz"), Filter{})
	checkDamage(t, err, `field "text": word 42`)
}

func TestMultilingualInside(t *testing.T) {
	first, second := Language{"one", whitespace.Analyzer}, Language{"two", whitespace.Analyzer}
	f := Multilingual("text", first, second).WithParts()
	b, err := NewBuilder(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, values := range [][]Value{{f.Value(first, "elephant")}, {f.Value(second, "elephants")}, {f.Value(first, "plant"), f.Value(second, "elephant")}} {
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	ix, err := Open(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range ix.Fields() {
		if !info.Parts {
			t.Errorf("%s has no parts", info.Name)
		}
	}
	if n, err := ix.NewSearcher().Count(t.Context(), f.MatchInside("leph", first, second), Filter{}); n != 2 || err != nil {
		t.Error(n, err)
	}
}
