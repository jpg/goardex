// SPDX-License-Identifier: Apache-2.0

package highlight_test

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/highlight"
)

var (
	inEnglish = goardex.Language{Name: "en", Analyzer: english.Analyzer}
	inFrench  = goardex.Language{Name: "fr", Analyzer: french.Analyzer}

	title = goardex.Text("title", english.Analyzer).WithPositions()
	body  = goardex.Text("body", standard.Analyzer).WithPositions()
	name  = goardex.Multilingual("name", inFrench, inEnglish)
	brand = goardex.Keyword("brand")
)

// joined puts what is marked in brackets.
func joined(pieces []highlight.Piece) string {
	var b strings.Builder
	for _, p := range pieces {
		if p.Match {
			b.WriteString("[" + p.Text + "]")
		} else {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func TestMark(t *testing.T) {
	for _, c := range []struct {
		name       string
		q          goardex.Query
		in         goardex.TextField
		text, want string
	}{
		{"other endings", title.Match("watch"), title, "Watches & a watch.", "[Watches] & a [watch]."},
		{"no words", title.Match("the"), title, "The watch", "The watch"},
		{"no text", title.Match("watch"), title, "", ""},
		{"another field", title.Match("watch"), body, "A watch", "A watch"},
		{"both fields", goardex.Any(title.Match("watch"), body.Match("steel")), body, "A steel watch", "A [steel] watch"},
		{"every document", goardex.Query{}, title, "A watch", "A watch"},
		{"typing", title.MatchPrefix("steel wat"), title, "Steels, waters, watches", "[Steels], [waters], [watches]"},
		{"a finished word", title.MatchPrefix("wat "), title, "A watch", "A watch"},
		{"inside words", title.MatchInside("tch"), title, "A watch, which", "A [watch], which"},
		{"typing errors", title.Match("wacth").Fuzzy(1), title, "A watch, which", "A [watch], which"},
		{"typing errors in an ending", title.Match("divinf").Fuzzy(1), title, "He dives", "He [dives]"},
		{"unfinished, with an error", title.MatchPrefix("kuberen").Fuzzy(1), title, "Kubernetes", "[Kubernetes]"},
		{"a phrase", title.Phrase("diving watch"), title, "Diving. A watch for diving watches", "Diving. A watch for [diving] [watches]"},
		{"a phrase twice", title.Phrase("watch"), title, "watch, watch", "[watch], [watch]"},
		{"a phrase with a word twice", title.Phrase("watch my watch"), title, "watch watch my watch my watch", "watch [watch] my [watch] my [watch]"},
		{"near", title.Phrase("diving watch").Near(1), title, "diving steel watch, diving in my watch", "[diving] steel [watch], diving in my watch"},
		{"in a query", goardex.All(title.Match("watch").Weight(2), title.Match("diving")).Optional(title.Match("steel")), title, "A steel diving watch", "A [steel] [diving] [watch]"},
		{"filters", goardex.All(title.Match("watch"), brand.In("steel").Score(1), title.Match("diving").Filter().Score(1), goardex.Not(title.Match("steel").Filter()).Score(0)), title, "A steel diving watch", "A steel diving [watch]"},
		{"what a search refuses", goardex.Any(title.Match("watch").Fuzzy(3), title.Match("steel")), title, "A steel watch", "A [steel] watch"},
		{"no analyser", goardex.Text("title", nil).Match("watch"), title, "A watch", "A watch"},
		{"no analyser for the text", title.Match("watch"), goardex.Text("title", nil), "A watch", "A watch"},
		{"in French", name.Match("montre de plongée", inFrench, inEnglish), name.In(inFrench), "Montres de plongée", "[Montres] de [plongée]"},
		{"and in English, without the words that French leaves out", name.Match("chef de watches", inFrench, inEnglish), name.In(inEnglish), "Chef de watch", "[Chef] de [watch]"},
		{"the whole of a word with an apostrophe", name.Match("engagement", inFrench), name.In(inFrench), "L'engagement", "[L'engagement]"},
	} {
		if got := joined(highlight.New(c.q).Mark(c.in, c.text)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// A phrase whose words are too far apart to be in one value.
	if got := joined(highlight.New(title.Phrase("diving"+strings.Repeat(" the", 1100)+" watch")).Mark(title, "diving watch")); got != "diving watch" {
		t.Error(got)
	}
}

func TestExtract(t *testing.T) {
	filler := func(n int) string { return strings.TrimSpace(strings.Repeat("filler ", n)) }
	for _, c := range []struct {
		name       string
		q          goardex.Query
		text, want string
		opts       []highlight.Option
	}{
		{"all of a short text", body.Match("one"), "Only one.", "Only [one].", nil},
		{"where most words are", body.Match("one two"), "one " + filler(60) + ". Now one two " + filler(60), "… Now [one] [two] " + filler(27) + " …", nil},
		{"a phrase before its words", body.Match("one two").Optional(body.Phrase("one two")), "two one " + filler(20) + ". Then one two " + filler(20), "… Then [one] [two] filler filler filler filler …", []highlight.Option{highlight.Length(40)}},
		{"one word many times is one", body.Match("one two"), "one one one " + filler(20) + " one two", "… filler [one] [two]", []highlight.Option{highlight.Length(40)}},
		{"nothing found", body.Match("one"), filler(20), "filler filler filler …", []highlight.Option{highlight.Length(20)}},
		{"on another line", body.Match("one"), filler(9) + "\n" + filler(1) + "\tone\n" + filler(9), "… [one]\nfiller filler …", []highlight.Option{highlight.Length(20)}},
		{"no room", body.Match("watchmaker"), "The watchmaker is in", "… watchm …", []highlight.Option{highlight.Length(6)}},
		{"no length", body.Match("one"), "one", "o …", []highlight.Option{highlight.Length(-1)}},
		{"no option", body.Match("one"), "one", "[one]", []highlight.Option{nil}},
		{"just enough room", body.Match("one"), "one two three", "[one] two …", []highlight.Option{highlight.Length(7)}},
		{"no space before the end", body.Match("one"), "one twenty", "[one] …", []highlight.Option{highlight.Length(9)}},
		{"no dash or bracket at the end", body.Match("one"), "one – (two)", "[one] …", []highlight.Option{highlight.Length(9)}},
		{"what a sentence ends with stays", body.Match("one"), "one! And two", "[one]! …", []highlight.Option{highlight.Length(6)}},
		{"without spaces", body.Match("時"), "東京で時計を買いました", "… で[時]計を買い …", []highlight.Option{highlight.Length(18)}},
		{"a dash is between words", body.Match("two"), "one-two-three-four", "… [two]-three-four", []highlight.Option{highlight.Length(16)}},
		{"no part of a word", body.Match("two"), "someone's two three", "… [two] three", []highlight.Option{highlight.Length(9)}},
		{"accents stay on their letters", body.Match("one"), "one x e\u0301e\u0301e\u0301", "[one] x …", []highlight.Option{highlight.Length(10)}},
		{"the last word that counts", body.Match("one two"), "one xxxxxx two yyy", "[one] xxxxxx [two] …", []highlight.Option{highlight.Length(16)}},
		{"both of what fits after some text", body.Match("one two"), "aaaa aaaa aaaa. one " + filler(4) + " two", "… [one] " + filler(4) + " [two]", []highlight.Option{highlight.Length(36)}},
		{"the first of what has both", body.Match("one two"), "aa one " + filler(3) + " xx two " + filler(9) + " one two", "aa [one] " + filler(3) + " xx [two] …", []highlight.Option{highlight.Length(36)}},
		{"an emoji and its variant stay together", body.Match("one"), "one \u2764\ufe0f\u2764\ufe0f\u2764\ufe0f", "[one] \u2764\ufe0f …", []highlight.Option{highlight.Length(13)}},
		{"and what is joined", body.Match("one"), "one 👩\u200d🚀👩\u200d🚀", "[one] 👩\u200d🚀 …", []highlight.Option{highlight.Length(19)}},
		{"what is joined, before the join", body.Match("one"), "one 👩\u200d🚀👩\u200d🚀", "[one] 👩\u200d🚀 …", []highlight.Option{highlight.Length(22)}},
		{"an apostrophe is in a word", body.Match("one"), "one two's three", "[one] …", []highlight.Option{highlight.Length(7)}},
		{"so is a curly one", body.Match("one"), "one two’s three", "[one] …", []highlight.Option{highlight.Length(7)}},
	} {
		if got := joined(highlight.New(c.q).Extract(body, c.text, c.opts...)); got != c.want {
			t.Errorf("%s:\n%q, want\n%q", c.name, got, c.want)
		}
	}

	// Very long words are cut, but not in the middle of a letter.
	for n := range 4 {
		text := strings.Repeat("x", n) + strings.Repeat("é", 100) + "-one-" + strings.Repeat("x", n) + strings.Repeat("é", 200)
		got := joined(highlight.New(body.Match("one")).Extract(body, text))
		if !utf8.ValidString(got) || got != "… [one] …" {
			t.Errorf("%q", got)
		}
	}
}

// A program can give a field another analyser by mistake. A search refuses that.
func TestOtherAnalyzer(t *testing.T) {
	h := highlight.New(goardex.Any(title.Match("watch"), body.Match("steel")))
	if got := joined(h.Mark(goardex.Text("title", standard.Analyzer), "watch")); got != "watch" {
		t.Error(got)
	}
	if got := joined(h.Mark(title, "watches")); got != "[watches]" {
		t.Error(got)
	}
}

// An index does not have such a long word, so no search finds it.
func TestLongWord(t *testing.T) {
	f := goardex.Text("f", whitespace.Analyzer)
	for n, want := range map[int]int{65535: 1, 65536: 0} {
		found := 0
		for _, p := range highlight.New(f.MatchPrefix("xx")).Mark(f, strings.Repeat("x", n)) {
			if p.Match {
				found++
			}
		}
		if found != want {
			t.Errorf("a word of %d bytes: %d marked", n, found)
		}
	}
}

// parted is an analyser whose words can overlap: each has two letters.
type parted struct{}

func (parted) Name() string    { return "parted" }
func (parted) Version() uint32 { return 1 }

func (parted) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	for i := range max(0, len(text)-1) {
		dst = append(dst, analysis.Token{Word: text[i : i+2], Start: i, End: i + 2, Position: i})
	}
	return dst
}

func TestOverlaps(t *testing.T) {
	f := goardex.Text("f", parted{}).WithPositions()
	for text, want := range map[string]string{"xabcx": "x[abc]x", "ab": "[ab]", "abxbc": "[ab]x[bc]", "bcab": "[bc][ab]"} {
		h := highlight.New(goardex.Any(f.Match("ab"), f.Match("bc")))
		if got := joined(h.Mark(f, text)); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
	// If a word goes on after the last match, and beyond the extract, the match is the end.
	if got := joined(highlight.New(f.Match("ab")).Extract(f, "abcdefgh", highlight.Length(5))); got != "[ab] …" {
		t.Error(got)
	}
	short := goardex.Text("f", withBeginnings{})
	if got := joined(highlight.New(short.Match("abcd ab")).Mark(short, "x abcd")); got != "x [abcd]" {
		t.Error(got)
	}
}

// withBeginnings is an analyser that finds each word, and the first two letters of it too.
type withBeginnings struct{ parted }

func (withBeginnings) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	for _, t := range whitespace.Analyzer.Analyze(nil, text) {
		dst = append(dst, t)
		if len(t.Word) > 2 {
			t.Word, t.End = t.Word[:2], t.Start+2
			dst = append(dst, t)
		}
	}
	return dst
}

// The time to mark a text must grow with its length, not with the square of it, also if
// a word is in many phrases or every word overlaps the next.
func TestManyMatches(t *testing.T) {
	f := goardex.Text("f", parted{}).WithPositions()
	began := time.Now()
	for _, c := range []struct {
		q    goardex.Query
		in   goardex.TextField
		text string
	}{
		{f.Match("aa"), f, strings.Repeat("a", 300_000)},
		{body.Phrase(strings.Repeat("x ", 1000)), body, strings.Repeat("x ", 30_000)},
		{body.Match("x y"), body, strings.Repeat("x ", 100_000)},
	} {
		marked := 0
		for _, p := range highlight.New(c.q).Mark(c.in, c.text) {
			if p.Match {
				marked += len(strings.ReplaceAll(p.Text, " ", ""))
			}
		}
		if want := len(strings.ReplaceAll(c.text, " ", "")); marked != want {
			t.Errorf("%d letters are marked, want %d", marked, want)
		}
		highlight.New(c.q).Extract(c.in, c.text, highlight.Length(len(c.text)/2))
	}
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("it took %v", took)
	}
}

// Any extract is a piece of the text, not much longer than asked, with whole letters.
func TestAnyExtract(t *testing.T) {
	r := rand.New(rand.NewPCG(4, 4))
	parts := []string{"one", "two", "one", "someone", "é", "e\u0301", " ", "  ", ". ", "-", "時", "\n", "(", "👩\u200d🚀", "\xff"}
	for range 20000 {
		var text string
		for range r.IntN(30) {
			text += parts[r.IntN(len(parts))]
		}
		long := r.IntN(40)
		got := joined(highlight.New(body.Match("one two")).Extract(body, text, highlight.Length(long)))
		plain := strings.NewReplacer("[", "", "]", "").Replace(got)
		plain = strings.TrimSuffix(strings.TrimPrefix(plain, "… "), " …")
		if !strings.Contains(text, plain) || len(plain) > max(long, 1)+utf8.UTFMax || utf8.ValidString(text) && !utf8.ValidString(plain) {
			t.Fatalf("%d bytes of %q: %q", long, text, got)
		}
		if whole := joined(highlight.New(body.Match("one two")).Extract(body, text, highlight.Length(len(text)))); strings.Contains(whole, "…") {
			t.Fatalf("all of %q: %q", text, whole)
		}
	}
}

// A text has something marked just when a search finds it.
func TestLikeSearch(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	words := strings.Fields("watch watches watchmaker wacth diving divers dive the of a steel steal, manager's manage. café cafe watch-strap 12 kubernetes kuberentes")
	text := func(most int) string {
		var out []string
		for range r.IntN(most + 1) {
			w := words[r.IntN(len(words))]
			if r.IntN(6) == 0 {
				w = w[:1+r.IntN(len(w))]
			}
			out = append(out, strings.ToValidUTF8(w, ""))
		}
		return strings.Join(out, " ")
	}
	marked := 0
	for range 400 {
		f := []goardex.TextField{title, body}[r.IntN(2)]
		b, err := goardex.NewBuilder(f)
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for range 20 {
			texts = append(texts, text(8))
			if err := b.Add(f.Value(texts[len(texts)-1])); err != nil {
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
		for range 10 {
			asked, mistakes, near := text(3), r.IntN(3), r.IntN(3)
			for what, q := range map[string]goardex.Query{
				"words":  f.Match(asked),
				"fuzzy":  f.Match(asked).Fuzzy(mistakes),
				"typing": f.MatchPrefix(asked[strings.LastIndexAny(asked, " -")+1:]).Fuzzy(mistakes),
				"phrase": f.Phrase(asked).Near(near),
				"inside": f.MatchInside(asked[strings.LastIndexAny(asked, " -")+1:]),
			} {
				found, err := ix.NewSearcher().Matches(t.Context(), nil, q, goardex.Filter{})
				if err != nil {
					t.Fatal(err)
				}
				h := highlight.New(q)
				for i, x := range texts {
					pieces := h.Mark(f, x)
					has := slices.ContainsFunc(pieces, func(p highlight.Piece) bool { return p.Match })
					if has != found.Contains(uint32(i)) {
						t.Fatalf("%s %q, %d mistakes, near %d: %s", what, asked, mistakes, near, joined(pieces))
					}
					if has {
						marked++
					}
					whole := ""
					for _, p := range pieces {
						whole += p.Text
					}
					if whole != x {
						t.Fatalf("%q came back as %q", x, whole)
					}
				}
			}
		}
	}
	if marked < 1000 {
		t.Errorf("only %d texts had anything", marked)
	}
}

// Show a result with its words marked, in HTML.
func Example() {
	query := title.Match("diving watch")
	h := highlight.New(query)
	for _, p := range h.Extract(title, "The first watches for divers, and what diving asks of a watch.", highlight.Length(40)) {
		if p.Match {
			fmt.Printf("<mark>%s</mark>", p.Text) // escape the text of a real page
		} else {
			fmt.Print(p.Text)
		}
	}
	// Output:
	// … what <mark>diving</mark> asks of a <mark>watch</mark>.
}
