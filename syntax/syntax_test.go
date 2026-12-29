// SPDX-License-Identifier: Apache-2.0

package syntax

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
)

// show writes a search so that a test can compare it: groups in brackets, and of each
// part its marks, its field and its text.
func show(s Search) string {
	var out []string
	for _, group := range s {
		var parts []string
		for _, p := range group {
			marks := ""
			if p.Not {
				marks = "-"
			}
			if p.Field != "" {
				marks += p.Field + "="
			}
			text := p.Text
			if p.Quoted {
				text = "<" + text + ">"
			}
			if p.Begins {
				text += "*"
			}
			if p.Open {
				text += "…"
			}
			parts = append(parts, marks+text)
		}
		out = append(out, "["+strings.Join(parts, " | ")+"]")
	}
	return strings.Join(out, " ")
}

func TestParse(t *testing.T) {
	for text, want := range map[string]string{
		"":                "",
		" \t\n":           "",
		"diving watch":    "[diving] [watch…]",
		" diving  watch ": "[diving] [watch]",

		`"diving watch"`:                 "[<diving watch>]",
		`a "diving watch" b`:             "[a] [<diving watch>] [b…]",
		`"diving wat`:                    "[<diving wat>…]",
		`"diving watch"strap`:            "[<diving watch>] [strap…]",
		`"steel"-grey "a"OR "b"OR c `:    "[<steel>] [-grey] [<a>] [OR] [<b>] [OR] [c]",
		`"a" -b "a" OR b "a"| b"c"-"d" `: `[<a>] [-b] [<a> | b] [<a> | b"c"-"d"]`,
		`-"a"-"b"*-c`:                    `[-<a>] [-"b"*-c…]`,
		`""-a ""OR b `:                   "[-a] [OR] [b]",
		`""`:                             "",
		`"`:                              "",
		`" " a `:                         "[a]",
		`42" screen `:                    `[42"] [screen]`,
		`“diving watch” „alte Uhr“ x `:   "[<diving watch>] [<alte Uhr>] [x]",
		`« montre de plongée » or `:      "[<montre de plongée>] [or]",
		`«montre "de" plongée» "a» b" `:  `[<montre "de" plongée>] [<a» b>]`,
		`”a”`:                            "[<a>]",

		"watch -quartz":                         "[watch] [-quartz]",
		`-"rose gold" -brand:Rolex `:            "[-<rose gold>] [-Brand=Rolex]",
		`-"rose go`:                             "[-<rose go>]",
		"- -- --port -- -":                      "[-] [--] [--port] [--] [-…]",
		"wrist-watch ":                          "[wrist-watch]",
		`-"" -`:                                 "[-…]",
		"steel OR gold watch ":                  "[steel | gold] [watch]",
		"watch steel | gold | -tin ":            "[watch] [steel | gold | -tin]",
		`"a b" OR brand:Rolex OR c* `:           "[<a b> | Brand=Rolex | c*]",
		"steel or gold ":                        "[steel] [or] [gold]",
		"OR steel ":                             "[OR] [steel]",
		"steel OR":                              "[steel] [OR…]",
		"steel OR ":                             "[steel] [OR]",
		"steel OR OR gold ":                     "[steel | OR] [gold]",
		"| steel | | gold |":                    "[steel | gold]",
		`steel OR "" gold `:                     "[steel | gold]",
		`steel OR ""`:                           "[steel]",
		"BAGUE OR ROSE ":                        "[BAGUE] [OR] [ROSE]",
		"BAGUE | ROSE ":                         "[BAGUE | ROSE]",
		"時計 OR 指輪 ":                             "[時計 | 指輪]",
		"steel|gold ":                           "[steel|gold]",
		"div*":                                  "[div*]",
		"div** -wat* * ** a*b ":                 "[div*] [-wat*] [*] [**] [a*b]",
		`"diving wat"* "a" * `:                  "[<diving wat>*] [<a>] [*]",
		"brand:Rolex BRAND:Ro* brand:Ro":        "[Brand=Rolex] [Brand=Ro*] [Brand=Ro…]",
		`brand:"Patek Philippe" brand:"Patek"*`: "[Brand=<Patek Philippe>] [Brand=<Patek>*]",
		`brand:"Patek Phi`:                      "[Brand=<Patek Phi>…]",
		`brand:"" brand:`:                       "[brand:…]",
		"brand: Rolex ":                         "[brand:] [Rolex]",
		"brand:a:b size:-4 ":                    "[Brand=a:b] [size=-4]",
		"12:30 https://a.b/c brandy:x :x ":      "[12:30] [https://a.b/c] [brandy:x] [:x]",
		"\xff\"a\" \xc3 ":                       "[\xff\"a\"] [\xc3]",
	} {
		if got := show(Parse(text, "Brand", "size")); got != want {
			t.Errorf("%q\n gives %s\n want  %s", text, got, want)
		}
	}
	if got := show(Parse("brand:Rolex ")); got != "[brand:Rolex]" {
		t.Errorf("without fields: %s", got)
	}
}

// The time to read a text must grow with its length, not with the square of it.
func TestLongText(t *testing.T) {
	for _, s := range []string{"a OR ", "| ", "a", `"a"`, `"a" OR `, "OR ", "-", "   "} {
		text := strings.Repeat(s, 2_000_000/len(s))
		began := time.Now()
		Parse(text, "brand")
		if took := time.Since(began); took > 20*time.Second {
			t.Errorf("%q, repeated: %v", s, took)
		}
	}
}

var (
	en    = goardex.Language{Name: "en", Analyzer: english.Analyzer}
	fr    = goardex.Language{Name: "fr", Analyzer: french.Analyzer}
	title = goardex.Text("title", english.Analyzer).WithPositions()
	both  = goardex.Multilingual("both", en, fr)
	brand = goardex.Keyword("brand")
)

func index(t testing.TB) *goardex.Index {
	b, err := goardex.NewBuilder(title, both, brand)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range [][3]string{
		{"A steel diving watch", "Rolex", "Montre de plongée"},
		{"A watch for the moon, in rose gold", "Omega", ""},
		{"Diving in cold water", "", "L'eau froide"},
		{"A rose, and a gold ring", "Patek Philippe", ""},
	} {
		values := []goardex.Value{title.Value(d[0]), both.Value(en, d[0]), brand.Value(d[1])}
		if d[2] != "" {
			values = append(values, both.Value(fr, d[2]))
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
	return ix
}

func ask(p Part) goardex.Query {
	switch {
	case p.Field != "" && p.Begins:
		return brand.Prefix(p.Text).Score(0)
	case p.Field != "":
		return brand.In(p.Text).Score(0)
	case p.Quoted:
		return title.Phrase(p.Text)
	case p.Begins || p.Open:
		return title.MatchPrefix(p.Text)
	}
	return title.MatchAll(p.Text)
}

func found(t testing.TB, ix *goardex.Index, q goardex.Query) string {
	var out []goardex.Doc
	s := ix.NewSearcher()
	for d := range goardex.Doc(ix.Len()) {
		n, err := s.Count(t.Context(), q, goardex.Docs(d))
		if err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			out = append(out, d)
		}
	}
	return fmt.Sprint(out)
}

func TestQuery(t *testing.T) {
	ix := index(t)
	for text, want := range map[string]string{
		"":                             "[0 1 2 3]",
		"diving watch":                 "[0]",
		"wat":                          "[0 1 2]",
		"wat ":                         "[]",
		"wat* diving ":                 "[0 2]",
		`"rose gold"`:                  "[1]",
		"rose gold ":                   "[1 3]",
		`rose gold -"rose gold"`:       "[3]",
		"-watch":                       "[2 3]",
		"-watch -ring":                 "[2]",
		"watch OR ring gold ":          "[1 3]",
		"moon | -gold ":                "[0 1 2]",
		"brand:Rolex":                  "[0]",
		`brand:"Patek Philippe" gold `: "[3]",
		"-brand:O* gold ":              "[3]",
		"the":                          "[]",
		"the watch ":                   "[0 1]",
		`the "rose gold"`:              "[1]",
		"the -gold":                    "[]",
		"the OR ring":                  "[3]",
		"the brand:Rolex":              "[0]",
		"watch -the":                   "[0 1]",
		"the of -the":                  "[]",
		"-the":                         "[]",
		"-the -of":                     "[]",
		"-the -gold":                   "[0 2]",
		"-the OR -gold ":               "[0 2]",
		"watch OR -the":                "[0 1]",
		"the OR -the":                  "[]",
		"the | -gold":                  "[]",
		"-the watch ":                  "[0 1]",
		"-watch OR -gold ":             "[0 2 3]",
		"!!! watch ":                   "[0 1]",
	} {
		if got := found(t, ix, Parse(text, "brand").Query(ask)); got != want {
			t.Errorf("%q finds %s, want %s", text, got, want)
		}
	}
	// A program can take parts out, even all of them.
	for text, want := range map[string]string{"watch brand:Rolex": "[0 1]", "brand:Rolex": "[0 1 2 3]", "gold OR brand:Rolex": "[1 3]"} {
		search := Parse(text, "brand")
		for i := range search {
			search[i] = slices.DeleteFunc(search[i], func(p Part) bool { return p.Field == "brand" })
		}
		if got := found(t, ix, search.Query(ask)); got != want {
			t.Errorf("%q without its brand finds %s, want %s", text, got, want)
		}
	}
	// "de" is no word to look for in French, so not in the English texts either.
	french := func(p Part) goardex.Query { return both.MatchAll(p.Text, fr, en) }
	for text, want := range map[string]string{"montre de plongée": "[0]", "gold de": "[1 3]", "de": "[]"} {
		if got := found(t, ix, Parse(text).Query(french)); got != want {
			t.Errorf("in French, %q finds %s, want %s", text, got, want)
		}
	}
}

// What asks for no words at all is left out, and nothing else.
func TestWordless(t *testing.T) {
	ix := index(t)
	none := goardex.Any()
	for i, test := range []struct {
		q    goardex.Query
		want string
	}{
		{title.Match("the"), "[0 1]"},
		{title.Phrase("the"), "[0 1]"},
		{title.Match("the").Optional(title.Match("moon")), "[0 1]"},
		{goardex.Any(title.Match("the"), title.Phrase("of")), "[0 1]"},
		{goardex.All(title.Match("the"), brand.In("Rolex").Score(1)), "[0 1]"},
		{goardex.Any(title.Match("the"), brand.In("Rolex").Score(1)), "[0]"},
		{goardex.All(title.Match("moon"), title.Match("gold")), "[1]"},
		{title.Match("nowhere"), "[]"},
		{none, "[]"},
		{goardex.Query{}, "[0 1]"},
	} {
		q := Parse("x watch ").Query(func(p Part) goardex.Query {
			if p.Text == "x" {
				return test.q
			}
			return title.Match(p.Text)
		})
		if got := found(t, ix, q); got != test.want {
			t.Errorf("%d finds %s, want %s", i, got, test.want)
		}
	}
	for name, bad := range map[string]goardex.Query{
		"a field without an analyser": goardex.Text("title", nil).Match("the"),
		"a weight below 0":            title.Match("the").Weight(-1),
	} {
		q := Parse("x y ").Query(func(Part) goardex.Query { return bad })
		if _, err := ix.NewSearcher().Count(t.Context(), q, goardex.Filter{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, text := range []string{`a "b c" -d OR brand:"e f"* g*`, "«a» | “b” -", `brand:"`, "OR OR |"} {
		f.Add(text)
	}
	ix := index(f)
	s := ix.NewSearcher()
	f.Fuzz(func(t *testing.T, text string) {
		search := Parse(text, "brand")
		size := 0
		for i, group := range search {
			if len(group) == 0 {
				t.Fatalf("%q: an empty group", text)
			}
			for j, p := range group {
				size += len(p.Text)
				last := i == len(search)-1 && j == len(group)-1
				if p.Text == "" || p.Open && (!last || p.Not) || !strings.Contains(text, p.Text) {
					t.Fatalf("%q: %+v", text, p)
				}
			}
		}
		if size > len(text) {
			t.Fatalf("%q: %d bytes in parts", text, size)
		}
		if !utf8.ValidString(text) || len(text) > 200 {
			return
		}
		if _, err := s.Count(t.Context(), search.Query(ask), goardex.Filter{}); err != nil {
			t.Fatalf("%q: %v", text, err)
		}
	})
}
