// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/whitespace"
)

// place is a word of a text or a phrase, and its position.
type place struct {
	word string
	at   int
}

// phraseCount counts the places where a phrase begins, by trying everything.
func phraseCount(words, doc []place, near int) int {
	var follows func(i, last, left int) bool
	follows = func(i, last, left int) bool {
		if i == len(words) {
			return true
		}
		gap := words[i].at - words[i-1].at
		return slices.ContainsFunc(doc, func(p place) bool {
			more := p.at - last - gap
			return p.word == words[i].word && more >= 0 && more <= left && follows(i+1, p.at, left-more)
		})
	}
	n := 0
	for _, p := range doc {
		if len(words) > 0 && p.word == words[0].word && follows(1, p.at, near) {
			n++
		}
	}
	return n
}

func placesOf(texts ...string) []place {
	var out []place
	for i, text := range texts {
		for j, w := range strings.Fields(text) {
			out = append(out, place{w, i*100_000 + j})
		}
	}
	return out
}

func (g *generator) phrase() scanQuery {
	text := some(g.Rand, g.words, 3)
	if len(g.docs) > 0 { // most often one that is there
		if body := g.docs[g.IntN(len(g.docs))].body; len(body) > 0 {
			if words := strings.Fields(body[g.IntN(len(body))]); len(words) > 0 {
				from := g.IntN(len(words))
				text = words[from:min(len(words), from+1+g.IntN(4))]
			}
		}
	}
	joined, near := strings.Join(text, " "), g.IntN(6)*g.IntN(2)
	words := placesOf(joined)
	counts, rarity := map[string]int{}, 0.0
	length := map[string]int{}
	total, with := 0, 0
	df := map[string]int{}
	for i := range g.docs {
		d := &g.docs[i]
		all, ok := d.text(fBody)
		if !ok || d.gone {
			continue
		}
		with++
		total += len(all)
		length[d.id] = len(all)
		counts[d.id] = phraseCount(words, placesOf(d.body...), near)
		for _, w := range words {
			if slices.Contains(all, w.word) {
				df[w.word+d.id] = 1
			}
		}
	}
	var seen []string
	for _, w := range words {
		if slices.Contains(seen, w.word) {
			continue
		}
		seen = append(seen, w.word)
		k, times := 0.0, 0.0
		for i := range g.docs {
			if !g.docs[i].gone {
				k += float64(df[w.word+g.docs[i].id])
			}
		}
		for _, x := range words {
			if x.word == w.word {
				times++
			}
		}
		if n := float64(g.live()); k > 0 {
			rarity += float64(times * math.Log(1+(n-k+0.5)/(k+0.5)))
		}
	}
	match := func(d *record) bool { return counts[d.id] > 0 }
	return scanQuery{fBody.Phrase(joined).Near(near), match, func(d *record, weight float64, to *float64) {
		if !match(d) || weight == 0 {
			return
		}
		tf, scale := float64(counts[d.id]), weight*rarity*(g.bm.K1+1)
		under := tf + float64(g.bm.K1*(1-g.bm.B)) + float64(g.bm.K1*g.bm.B/(float64(total)/float64(with))*float64(length[d.id]))
		*to += float64(scale * float64(tf/under))
	}, fmt.Sprintf("phrase(%q near %d)", joined, near)}
}

// gappy leaves out words that begin with "x", and gives a word such as "a/b" as two
// at one position.
type gappy struct{}

func (gappy) Name() string    { return "gappy" }
func (gappy) Version() uint32 { return 1 }
func (gappy) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	for i, t := range whitespace.Analyzer.Analyze(nil, text) {
		if t.Word[0] == 'x' {
			continue
		}
		for _, w := range bytes.Split(t.Word, []byte("/")) {
			dst = append(dst, analysis.Token{Word: w, Start: t.Start, End: t.End, Position: i})
		}
	}
	return dst
}

func gappyPlaces(texts ...string) []place {
	var out []place
	for i, text := range texts {
		for _, t := range (gappy{}).Analyze(nil, []byte(text)) {
			out = append(out, place{string(t.Word), i*100_000 + t.Position})
		}
	}
	return out
}

func TestPhraseAgainstScan(t *testing.T) {
	ctx := context.Background()
	field := goardex.Text("text", gappy{}).WithPositions()
	r := rand.New(rand.NewPCG(5, 9))
	found := 0
	for _, size := range []int{1, 40, 1500} { // the last has jumps
		words := []string{"a", "a", "b", "b", "b", "c", "a/b", "d/c", "x", "rare"}
		if size > 1000 {
			words = append(words, vocabulary(40)...)
		}
		text := func(most int) string { return strings.Join(some(r, words, most), " ") }
		var texts [][]string
		var docs [][]goardex.Value
		for range size {
			d := []string{text(12)}
			for range r.IntN(3) {
				d = append(d, text(300/(1+r.IntN(100))))
			}
			texts, docs = append(texts, d), append(docs, []goardex.Value{field.Value(d...)})
		}
		ix := open(t, build(t, []goardex.Field{field}, docs...))
		for range 300 {
			phrase, near := text(5), r.IntN(8)*r.IntN(2)
			res, err := ix.Search(ctx, goardex.Request{Query: field.Phrase(phrase).Near(near), Limit: size})
			if err != nil {
				t.Fatal(err)
			}
			got := map[int]bool{}
			for _, h := range res.Hits {
				got[int(h.Doc)] = true
			}
			for i, d := range texts {
				want := phraseCount(gappyPlaces(phrase), gappyPlaces(d...), near) > 0
				if got[i] != want {
					t.Fatalf("%q near %d in %q: %v, want %v", phrase, near, d, got[i], want)
				}
			}
			found += len(got)
		}
	}
	if found < 10000 {
		t.Errorf("only %d found, too few to test much", found)
	}
}

func TestPhrase(t *testing.T) {
	ctx := context.Background()
	title := goardex.Text("title", english.Analyzer).WithPositions()
	long := "start " + strings.Repeat("filler ", 1022)
	ix := open(t, build(t, []goardex.Field{title},
		[]goardex.Value{title.Value("A diving watch, and the strap of a watch")},
		[]goardex.Value{title.Value("Watch the diving")},
		[]goardex.Value{title.Value("Head", "of retail")},
		[]goardex.Value{title.Value("Head of retail")},
		[]goardex.Value{title.Value("Head at retail")},
		[]goardex.Value{title.Value("Head retail")},
		[]goardex.Value{title.Value(long + "end")},
		[]goardex.Value{title.Value("start", "end")},
	))
	for _, test := range []struct {
		q    goardex.Query
		want []goardex.Doc
	}{
		{title.Phrase("diving watches"), []goardex.Doc{0}},
		{title.Phrase("watch diving"), nil},
		{title.Phrase("watch diving").Near(1), []goardex.Doc{1}},
		{title.Phrase("watch strap").Near(1), nil},
		{title.Phrase("watch strap").Near(2), []goardex.Doc{0}},
		{title.Phrase("head of retail"), []goardex.Doc{3, 4}},
		{title.Phrase("head of retail").Near(1000), []goardex.Doc{3, 4}},
		{title.Phrase("head retail"), []goardex.Doc{5}},
		{title.Phrase("strap"), []goardex.Doc{0}},
		{title.Phrase("divnig watch").Fuzzy(2), nil},
		{title.Phrase(""), nil},
		{title.Phrase("the"), nil},
		{title.Phrase("diving absent"), nil},
		{title.Phrase("start end").Near(1000), nil},
		{title.Phrase("start " + strings.Repeat("the ", 1022) + "end").Near(1000), []goardex.Doc{6}},
		{title.Phrase("start " + strings.Repeat("the ", 1023) + "end").Near(1000), nil},
		{goardex.Any(title.Phrase("head retail"), title.Match("strap")).Near(1), []goardex.Doc{0, 3, 4, 5}},
	} {
		res, err := ix.Search(ctx, goardex.Request{Query: test.q, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var got []goardex.Doc
		for _, h := range res.Hits {
			got = append(got, h.Doc)
		}
		slices.Sort(got)
		if !slices.Equal(got, test.want) {
			t.Errorf("%v: found %d, want %d", test.q, got, test.want)
		}
	}
	for _, near := range []int{-1, 1001} {
		if _, err := ix.Search(ctx, goardex.Request{Query: title.Phrase("head").Near(near)}); err == nil {
			t.Errorf("near %d is no error", near)
		}
	}
	if e, err := ix.NewSearcher().Explain(ctx, goardex.Request{Query: title.Phrase("diving watch")}, 0); err != nil || !strings.Contains(fmt.Sprint(e), `title has the phrase "diving watch"`) || !strings.Contains(fmt.Sprint(e), "the phrase") {
		t.Errorf("explained as %v, %v", e, err)
	}
	if f := ix.Fields()[0]; !f.Positions {
		t.Errorf("%+v", f)
	}
}

func TestPhraseNeedsPositions(t *testing.T) {
	ctx := context.Background()
	title := goardex.Text("title", whitespace.Analyzer)
	kept := title.WithPositions()
	ix := open(t, build(t, []goardex.Field{title}, []goardex.Value{kept.Value("a b")}))
	if ix.Fields()[0].Positions {
		t.Error("positions that nobody asked for")
	}
	if _, err := ix.Search(ctx, goardex.Request{Query: kept.Phrase("a")}); !errors.Is(err, goardex.ErrNoPositions) {
		t.Error(err)
	}
	if n, err := ix.NewSearcher().Count(ctx, kept.MatchAll("a b"), goardex.Filter{}); n != 1 || err != nil {
		t.Error(n, err)
	}
	if _, err := ix.Search(ctx, goardex.Request{Query: goardex.Text("other", whitespace.Analyzer).Phrase("a")}); !errors.Is(err, goardex.ErrField) {
		t.Error(err)
	}
	// Only the file has to say where words are.
	ix = open(t, build(t, []goardex.Field{kept}, []goardex.Value{title.Value("a b")}))
	if n, err := ix.NewSearcher().Count(ctx, title.Phrase("a b"), goardex.Filter{}); n != 1 || err != nil {
		t.Error(n, err)
	}
}

func TestMultilingualPhrase(t *testing.T) {
	inFrench := goardex.Language{Name: "fr", Analyzer: french.Analyzer}
	inEnglish := goardex.Language{Name: "en", Analyzer: english.Analyzer}
	title := goardex.Multilingual("title", inFrench, inEnglish).WithPositions()
	ix := open(t, build(t, []goardex.Field{title},
		[]goardex.Value{title.Value(inFrench, "Chef de produit")},
		[]goardex.Value{title.Value(inEnglish, "Chef de produit")},
		[]goardex.Value{title.Value(inFrench, "Produit du chef"), title.Value(inEnglish, "Chef de produit")},
	))
	set, err := ix.NewSearcher().Matches(context.Background(), nil, title.Phrase("chef de produit", inFrench, inEnglish), goardex.Filter{})
	if got := slices.Collect(set.All()); err != nil || !slices.Equal(got, []uint32{0, 1}) {
		t.Errorf("found %d, %v", got, err)
	}
}

// at gives each word the position that the text says.
type at struct{}

func (at) Name() string    { return "at" }
func (at) Version() uint32 { return 1 }
func (at) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	for _, t := range whitespace.Analyzer.Analyze(nil, text) {
		word, number, _ := strings.Cut(string(t.Word), "@")
		fmt.Sscan(number, &t.Position)
		dst = append(dst, analysis.Token{Word: []byte(word), Start: t.Start, End: t.End, Position: t.Position})
	}
	return dst
}

func TestImpossiblePositions(t *testing.T) {
	text := goardex.Text("text", at{})
	for value, ok := range map[string]bool{
		"a@0 b@0 a@1": true, "b@5 a@2": true, "a@4294967295": true,
		"a@4294967296": false, "a@-1": false, "a@3 a@3": false, "a@3 a@2": false,
	} {
		if strconv.IntSize == 32 && strings.HasPrefix(value, "a@4") {
			continue // no int is as large as that
		}
		b, err := goardex.NewBuilder(text.WithPositions())
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Add(text.Value(value)); (err == nil) != ok {
			t.Errorf("%s: %v", value, err)
		}
	}
	open(t, build(t, []goardex.Field{text}, []goardex.Value{text.Value("a@3 a@3")})) // nobody asks for positions
}
