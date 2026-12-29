// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jpg/goardex/cmd/internal/lang"
)

// wanting returns who wants each page of a list, with a space between them.
func wanting(t *testing.T, wishes, pages string, flags ...string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wishes.goarbell")
	if code, _, stderr := goarbellSays(t, append([]string{"build", "-o", path, write(t, "wishes.json", wishes)}, flags...)...); code != 0 {
		t.Fatal(stderr)
	}
	code, stdout, stderr := goarbellSays(t, "match", path, write(t, "pages.json", pages), "-json")
	if code != 0 {
		t.Fatal(stderr)
	}
	var out []string
	for line := range strings.Lines(stdout) {
		var a answer
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, r := range a.Results {
			keys = append(keys, r.Key)
		}
		out = append(out, strings.Join(keys, " "))
	}
	return out
}

func TestQueries(t *testing.T) {
	const page = `[{"url": "/a", "title": "A diver from 1969", "description": "Steel, by Rolex", "content": "A watch for diving, with compose.yaml. See https://x.y",
		"facets": {"Brand": ["Patek Philippe"], "tags": ["Steel"], "title": ["CEO"]}}]`
	for query, want := range map[string]bool{
		"diving watch": true, "watch DIVING": true, "diving quartz": false, "div": false, "watches": true, "the watch": true,
		`"watch for diving"`: true, `"diving watch"`: false, `"diving watch`: true, `"1969 steel"`: false, // from the title to the description
		"watch -quartz": true, "watch -steel": false, "-quartz": true, "-watch": false, `-"diving watch"`: true, "-the watch": true,
		"quartz OR watch": true, "quartz | gold": false, "gold OR -quartz": true, "the OR quartz": false, "the OR watch": true,
		"brand:patek": false, `brand:"patek philippe"`: true, `BRAND:"PATEK PHILIPPE" diving`: true, `brand:"patek philippe" quartz`: false,
		"-brand:rolex": true, "-tags:steel": false, "tags:steel": true, "tags:gold OR diving": true, "tags:gold OR quartz": false, "tags:steel the": true, "tags:gold the": false,
		"tags:steel the OR -diving": false, "tags:steel the OR -quartz": true, "-tags:gold watch": true, "-tags:steel watch": false, "-tags:gold OR -tags:steel the": true,
		"title:diver": true, "title:watch": false, "-title:watch diving": true, `title:"diver from 1969"`: true, "title:ceo": false,
		"by rolex":     true, // which only the description says
		"compose.yaml": true, "yaml": true, "https://x.y": true, "colour:red": false,
	} {
		for _, language := range []string{"", "en", "en-GB"} {
			w, err := json.Marshal([]wish{{Key: "ann", Query: query, Language: language}})
			if err != nil {
				t.Fatal(err)
			}
			for _, flags := range [][]string{{"-facets", "brand, Tags,title"}, {"-facets", "brand,tags", "-languages", "en"}} {
				if got := wanting(t, string(w), page, flags...); got[0] == "ann" != want {
					t.Errorf("%s in %q: %q", query, language, got)
				}
			}
		}
	}
	expect(t, 1, []string{"build", "-o", filepath.Join(t.TempDir(), "out"), "-facets", "tags", write(t, "a", `[{"key": "a", "query": "the -tags:gold", "language": "en"}]`)}, "has no words to look for")
	if got := wanting(t, `[{"key": "ann", "ranges": {"Year": {"from": 1969}}}]`, `[{"url": "/a", "title": "A", "numbers": {"YEAR": 1969}}]`); got[0] != "ann" {
		t.Errorf("%q", got)
	}
	// What a wish filters by is a facet in every query.
	if got := wanting(t, `[{"key": "ann", "query": "tags:STEEL"}, {"key": "ben", "without": ["tags:gold"]}]`, page); got[0] != "ann ben" {
		t.Errorf("%q", got)
	}
}

func TestLanguages(t *testing.T) {
	const wishes = `[
		{"key": "fr", "language": "fr"}, {"key": "fr-ch", "language": "fr_CH"}, {"key": "zh-hant-hk", "language": "zh-Hant-HK"}, {"key": "no", "language": "no"},
		{"key": "any", "query": "the"}, {"key": "watch", "query": "montre"}, {"key": "nb", "query": "klokker", "language": "nb"},
		{"key": "one", "query": "時"}, {"key": "one-more", "query": "\"腕\"", "language": "ja"}, {"key": "bare", "query": "informacoes", "language": "pt"}, {"key": "accents", "query": "informações"}, {"key": "ru", "query": "часов"}
	]`
	pages, want := []string{}, []string{}
	for _, c := range []struct{ language, title, want string }{
		{"fr", "Les montres", "fr fr-ch watch"},
		{"fr-CH", "Montre", "fr fr-ch watch"},
		{"fr-FR", "Montre", "fr watch"},
		{"fr-CH-x", "Montre", "fr fr-ch watch"},
		{"zh", "腕時計", "zh-hant-hk one"},
		{"zh-Hant", "腕計時", "zh-hant-hk one"},
		{"zh-hant-hk", "腕計", "zh-hant-hk"},
		{"zh-hant-tw", "腕計", ""},
		{"nb", "En klokke", "nb"},
		{"nn", "Klokke", ""},
		{"no", "Klokke", "no"},
		{"en", "the", ""}, // too common, and in French it is not
		{"fr", "the", "fr fr-ch any"},
		{"xx", "The montre", "any watch"},
		{"", "Montres", "watch"}, // as English,
		{"pt-BR", "Informações", "bare accents"},
		{"pt", "Informação", "accents"},
		{"ja", "腕゙", "one-more"},
		{"ru", "Часы", "ru"},
	} {
		pages = append(pages, fmt.Sprintf(`{"url": "/", "title": %q, "language": %q}`, c.title, c.language))
		want = append(want, c.want)
	}
	all := "[" + strings.Join(pages, ",") + "]"
	if got := wanting(t, wishes, all); !slices.Equal(got, want) {
		t.Errorf("got\n%q, want\n%q", got, want)
	}

	// With the languages of the pages, a page in another is for nobody who gave none.
	got := wanting(t, `[{"key": "watch", "query": "montre"}, {"key": "not", "query": "-gold"}, {"key": "de", "query": "uhr", "language": "de"}]`,
		`[{"url": "/", "title": "Montre", "language": "fr-CH"}, {"url": "/", "title": "Montre Uhr", "language": "de"}, {"url": "/", "title": "Montre", "language": "it"}, {"url": "/", "title": "Montre", "language": "xx"}]`,
		"-languages", "fr, xx")
	if want := []string{"watch not", "de", "", "watch not"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}

	if p := newPlan(nil, "", "nb fr,,FR_ch, no xx"); !slices.Equal(p.wordings, []string{"fr", "no", "other"}) || !slices.Equal(p.languages, []string{"nb", "fr", "fr-ch", "no", "xx"}) {
		t.Errorf("%q for %q", p.wordings, p.languages)
	}

	// Every language has a field that a file of build can have.
	for _, name := range append(lang.Names(), "xx") {
		f := textField(textPrefix, wordingOf(name), false)
		if declared := fieldOf(f.Name()); declared == nil || !slices.Contains(wordings, wordingOf(name)) {
			t.Errorf("%s: no field %s", name, f.Name())
		}
	}
	if len(wordings) != 36 {
		t.Errorf("%q", wordings)
	}
}

func TestExplain(t *testing.T) {
	path := buildFrom(t, `[{"key": "ann", "query": "steel OR \"diving watch\" title:diver"}, {"key": "ben", "query": "the"}]`)
	file := write(t, "pages.json", `[{"url": "/", "title": "Diver", "content": "Steel"}]`)
	expect(t, 0, []string{"match", path, file, "-key", "ann", "-explain"}, `/
1 wish
  ann
    yes  text.en has the word "dive" or "steel"
    yes  text.en has the word "steel" or "watch"
    yes  title.en has the word "diver"
    yes  text.en has the word "steel", or text.en has the phrase "dive watch"
`)
	expect(t, 0, []string{"match", path, file, "-key", "ben", "-explain"}, "0 wishes\n  ben\n    no   its query has words in this language\n")
}

// The same texts must find the same pages here and in a search of the goardex command, which
// this builds and runs.
func TestLikeGoardex(t *testing.T) {
	if testing.Short() {
		t.Skip("it builds the other command")
	}
	folder := t.TempDir()
	other := filepath.Join(folder, "goardex.exe")
	run := func(name string, args ...string) []byte {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), name, args...).Output()
		if err != nil {
			t.Fatalf("%s %q: %v", name, args, err)
		}
		return out
	}
	run("go", "build", "-o", other, "../goardex")

	r := rand.New(rand.NewPCG(1, 2))
	vocabulary := []string{"diving", "dive", "watch", "watches", "the", "montre", "montres", "de", "plongée", "plongee", "steel", "gold", "compose.yaml", "yaml", "12:30", "腕時計", "時計", "Uhren", "uhr", "x"}
	brands := []string{"Rolex", "Patek Philippe", "rolex", "Omega"}
	some := func(from []string, most int) []string {
		var out []string
		for range r.IntN(most + 1) {
			out = append(out, from[r.IntN(len(from))])
		}
		return out
	}
	var pages []page
	languages := []string{"en", "fr", "de", "xx", "ja"}
	for i := range 60 {
		p := page{URL: fmt.Sprintf("/%d/", i), Language: languages[i%len(languages)], Title: "Page " + strings.Join(some(vocabulary, 3), " "),
			Description: strings.Join(some(vocabulary, 3), " "), Content: strings.Join(some(vocabulary, 8), " "), Facets: map[string][]string{"Brand": some(brands, 2)}}
		if i < len(languages) { // every word is in each language, or goardex looks for typing errors
			p.Content = strings.Join(vocabulary, " ")
			p.Title = "Page " + p.Content
		}
		pages = append(pages, p)
	}
	data, err := json.Marshal(pages)
	if err != nil {
		t.Fatal(err)
	}
	file, site := write(t, "pages.json", string(data)), filepath.Join(folder, "site")
	run(other, "build", "-o", site, file)

	part := func() string {
		word := vocabulary[r.IntN(len(vocabulary))]
		phrase := `"` + word + " " + vocabulary[r.IntN(len(vocabulary))] + `"`
		brand := brands[r.IntN(len(brands))]
		return []string{word, word, word, phrase, "-" + word, "-" + phrase, "title:" + word, "title:" + phrase, "-title:" + word,
			`brand:"` + brand + `"`, `-brand:"` + strings.ToUpper(brand) + `"`}[r.IntN(11)]
	}
	var wishes []wish
	for i := range 150 {
		query := part()
		for range r.IntN(4) {
			query += []string{" ", " ", " ", " OR "}[r.IntN(4)] + part()
		}
		w := wish{Key: fmt.Sprint(i), Query: query, Language: []string{"", "", "en", "fr", "ja", "en-GB", "xx"}[r.IntN(7)]}
		if r.IntN(4) == 0 {
			w.Filter = []string{"brand:Rolex", "brand:Omega"}
		}
		if _, err := newPlan(nil, "", "").compile(w); err == nil {
			wishes = append(wishes, w)
		}
	}
	if data, err = json.Marshal(wishes); err != nil {
		t.Fatal(err)
	}
	b := openFrom(t, string(data))
	found := map[string][]string{} // the pages for each wish
	total := 0
	for _, p := range pages {
		a, err := b.match(p, nil, 0, everyone)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range a.Results {
			found[r.Key] = append(found[r.Key], p.URL)
			total++
		}
	}
	if len(wishes) < 100 || total < 500 {
		t.Fatalf("only %d wishes, and %d pages for them", len(wishes), total)
	}
	for _, w := range wishes {
		args := []string{"search", site, "-json", "-limit", "1000", "-language", w.Language}
		for _, f := range w.Filter {
			args = append(args, "-filter", f)
		}
		var a struct {
			Misspelt []string
			Results  []struct{ URL string }
		}
		// The space ends the last word.
		if err := json.Unmarshal(run(other, append(args, "--", w.Query+" ")...), &a); err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, r := range a.Results {
			want = append(want, r.URL)
		}
		if a.Misspelt != nil {
			t.Fatalf("%s: goardex does not know %q", w.Query, a.Misspelt)
		}
		got := slices.Clone(found[w.Key])
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s in %q with %q:\n got %q\nwant %q", w.Query, w.Language, w.Filter, got, want)
		}
	}
}
