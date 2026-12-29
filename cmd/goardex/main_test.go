// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/cmd/internal/command"
	"github.com/jpg/goardex/cmd/internal/lang"
)

const watches = `[
	{"url": "/diver/", "title": "A diver from 1969", "description": "Steel <b>and</b> black.",
	 "content": "A watch for diving, by Rolex.", "facets": {"Brand": ["Rolex"], "tags": ["diving", "steel", ""]}},
	{"url": "/moon/", "title": "A moon watch", "content": "Worn in space. Not for diving.", "facets": {"brand": ["Omega"], "tags": []}},
	{"url": "/plain/", "title": "Nothing else"},
	{"url": "/fr/plongee/", "title": "Montre de plongée", "content": "Une montre en or.", "language": "fr-CH", "facets": {"brand": ["Rolex"]}},
	{"url": "/de/uhr/", "title": "Eine Uhr", "language": "de"},
	{"url": "/es/reloj/", "title": "Un reloj", "language": "es"},
	{"url": "/it/orologio/", "title": "Un orologio", "language": "it"}
]`

func write(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
	return path
}

// goardexSays runs the program and returns its exit code and all it printed.
func goardexSays(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := program.Run(t.Context(), args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func buildFrom(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "site.goardex")
	if code, _, stderr := goardexSays(t, "build", "-o", path, write(t, "pages.json", text)); code != 0 {
		t.Fatal(stderr)
	}
	return path
}

func openFrom(t *testing.T, text string) *site {
	t.Helper()
	s, err := openSite(buildFrom(t, text))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// expect runs the program, and looks for texts in what it printed.
func expect(t *testing.T, code int, args []string, texts ...string) {
	t.Helper()
	got, stdout, stderr := goardexSays(t, args...)
	if got != code {
		t.Errorf("%q: exit code %d, want %d", args, got, code)
	}
	for _, text := range texts {
		if !strings.Contains(stdout+stderr, text) {
			t.Errorf("%q does not say %q:\n%s%s", args, text, stdout, stderr)
		}
	}
}

func TestHelp(t *testing.T) {
	expect(t, 2, nil, "goardex build -o")
	expect(t, 2, []string{"bild"}, `no command or folder "bild"`, "goardex build -o")
	expect(t, 2, []string{"help", "bild"}, `no command or folder "bild"`)
	for _, ask := range []string{"help", "-h", "-help", "--help"} {
		expect(t, 0, []string{ask}, "goardex build -o")
	}
	for name := range program.Actions {
		for _, args := range [][]string{{"help", name}, {name, "-h"}, {name, "--help"}} {
			code, stdout, stderr := goardexSays(t, args...)
			if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "usage: goardex "+name) {
				t.Errorf("%q: %d\n%s%s", args, code, stdout, stderr)
			}
		}
		expect(t, 2, []string{name, "-nonsense"}, "-nonsense", "goardex help "+name)
	}
	for _, name := range []string{"open", "build", "serve", "search", "check", "info"} {
		expect(t, 2, []string{name}, "usage: goardex "+name)
	}
	expect(t, 2, []string{"build", "pages.json"}, "usage: goardex build")
	expect(t, 0, []string{"help", "search"}, "-limit many", "(10 unless you say)")
	expect(t, 0, []string{"version"}, "goardex ", "made with go")
	expect(t, 2, []string{"version", "please"}, "usage: goardex version")
}

func TestProgram(t *testing.T) {
	code := -1
	args, before := os.Args, command.Exit
	defer func() { os.Args, command.Exit = args, before }()
	os.Args, command.Exit = []string{"goardex", "version"}, func(c int) { code = c }
	main()
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
}

func TestBuild(t *testing.T) {
	path := buildFrom(t, watches)
	expect(t, 0, []string{"check", path}, "complete and undamaged")
	expect(t, 0, []string{"info", path}, "7 documents, ", "content.fr-ch (text, goardex-french)", "title.de (text, goardex-german)", "facets.brand (keyword)", "card (stored)")

	// The same pages give the same bytes.
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		again, err := os.ReadFile(buildFrom(t, watches))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, again) {
			t.Fatal("the same pages gave different bytes")
		}
	}

	out := filepath.Join(t.TempDir(), "out")
	expect(t, 0, []string{"build", "-o", out, write(t, "a", `[{"url": "a", "title": "A", "numbers": {"price": 1, "year": null}}]`)}, "1 page in en, ") // for goarbell
	expect(t, 0, []string{"build", write(t, "a", `[{"url": "a", "title": "A"}]`), write(t, "b", `[{"url": "b", "title": "B", "language": "pt_BR"}]`), "-o", out},
		"2 pages in en, pt-br, ")
	ended, end := context.WithCancel(t.Context())
	end()
	if _, err := newBuilder(ended, []page{{URL: "a", Title: "A", Language: "en"}}, ""); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if _, _, err := readPages(ended, []string{t.TempDir()}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}

	// The pages of an interrupted build are not all there, and so the old index stays.
	want, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	put(t, folder, "a.html", "<h1>A")
	pages := write(t, "pages.json", watches)
	for looks := 0; ; looks++ {
		var said bytes.Buffer
		code := program.Run(&late{t.Context(), looks}, []string{"build", "-o", out, pages, folder}, &said, &said)
		if code == 0 {
			if looks < 15 {
				t.Errorf("a build looks only %d times", looks)
			}
			break
		}
		if got, err := os.ReadFile(out); code != 1 || said.String() != "goardex: stopped before it was done\n" || err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%d %s, %v", code, said.String(), err)
		}
	}
	if left, err := filepath.Glob(out + ".*"); err != nil || len(left) > 0 {
		t.Errorf("%q are left over, %v", left, err)
	}
}

func TestBuildRefuses(t *testing.T) {
	long := strings.Repeat("x", 1<<16)
	for text, want := range map[string]string{
		`{}`:                              "cannot unmarshal object",
		`[]`:                              "there are no pages",
		`[{"url": "a", "titel": "A"}]`:    `unknown field "titel"`,
		`[{"url": "a", "title": "A"}] []`: "something follows",
		`[{"url": "a"}]`:                  `page 1 ("a", "") needs a url and a title`,
		`[{"title": "A"}]`:                "needs a url and a title",
		`[{"url": "a", "title": "A"}, {"url": "a", "title": "B"}]`:            "page 2: a page before it is also at a",
		`[{"url": "a", "title": "A"}, {"url": "/a", "title": "B"}]`:           "page 2: a page before it is also at /a",
		`[{"url": "a", "title": "A", "facets": {"` + long + `": ["x"]}}]`:     "a name is 1 to 255 bytes",
		`[{"url": "a", "title": "A", "facets": {"brand": ["` + long + `"]}}]`: "a: document 0",
	} {
		expect(t, 1, []string{"build", "-o", filepath.Join(t.TempDir(), "out"), write(t, "pages.json", text)}, want)
	}
	pages := write(t, "pages.json", watches)
	expect(t, 1, []string{"build", "-o", "out", "no such file"}, "no such file")
	expect(t, 1, []string{"build", "-o", filepath.Join(t.TempDir(), "no", "out"), pages}, filepath.Join("no", "out"))
	folder := t.TempDir()
	expect(t, 1, []string{"build", "-o", folder, pages}, "goardex: ")
	if left, err := filepath.Glob(folder + ".*"); err != nil || len(left) > 0 {
		t.Errorf("%q are left over, %v", left, err)
	}
}

func TestBeginning(t *testing.T) {
	word := strings.Repeat("é", 80)
	for text, want := range map[string]string{
		"":                          "",
		" a \n b ":                  "a b",
		word + " " + word[2:]:       word + " " + word[2:],
		word + " " + word + " more": word + "…",
		// A script without spaces, or nonsense, is cut in the middle, but not between a letter and its marks.
		strings.Repeat("é", 160):                   strings.Repeat("é", 160),
		strings.Repeat("é", 161):                   strings.Repeat("é", 160) + "…",
		strings.Repeat("é", 200) + " more":         strings.Repeat("é", 160) + "…",
		"One two " + strings.Repeat("時", 200):      "One two " + strings.Repeat("時", 152) + "…",
		"x" + strings.Repeat("e\u0301", 200):       "x" + strings.Repeat("e\u0301", 79) + "…",
		word[:158] + " " + strings.Repeat("x", 90): word[:158] + " " + strings.Repeat("x", 80) + "…",
	} {
		if got := beginning(text); got != want {
			t.Errorf("%q gives %q", text, got)
		}
	}
}

// TestRanking is about what comes first, in pages that are alike in all else.
func TestRanking(t *testing.T) {
	pages := []page{
		{URL: "/a/", Title: "Set of tools", Content: "stateful"},
		{URL: "/b/", Title: "StatefulSet", Content: "a stateful set"},
		{URL: "/c/one.html", Title: "Something", Content: "network"},
		{URL: "/net%C3%A9work/", Title: "Something", Content: "network"},
		{URL: "/network/", Title: "Something", Content: "network"},
		{URL: "/d/", Title: "Red", Content: "blue blue"},
		{URL: "/e/", Title: "Blue", Content: "red"},
	}
	for i := range pages {
		pages[i].Language = "en"
	}
	first := func(s *site, words, want string) {
		t.Helper()
		a, err := s.search(t.Context(), question{words: words, limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if a.Results[0].URL != want {
			t.Errorf("%q finds %+v first", words, a.Results[0])
		}
	}
	b, err := newBuilder(t.Context(), pages, "")
	if err != nil {
		t.Fatal(err)
	}
	s := siteOf(t, b)
	first(s, "stateful set", "/b/")
	first(s, "stateful set -tools", "/b/")
	first(s, "network", "/network/") // in the address
	first(s, "red blue", "/d/")      // the last word weighs no more than the others
	a, err := s.search(t.Context(), question{words: "network ", limit: 1, explain: true})
	if err != nil {
		t.Fatal(err)
	}
	if why := fmt.Sprintf("%+v", *a.Results[0].why); !strings.Contains(why, "Name:weight Value:2 ") {
		t.Errorf("the address does not count twice: %s", why)
	}
	if a, _ := s.search(t.Context(), question{words: "html", limit: 10}); a.Total != 0 {
		t.Error("an address alone finds a page")
	}
	s.addresses = false // a file from before
	first(s, "network", "/c/one.html")
}

func siteOf(t *testing.T, b *goardex.Builder) *site {
	t.Helper()
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	ix, err := goardex.Open(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	s, err := newSite(ix)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSearch(t *testing.T) {
	s := openFrom(t, watches)
	for _, c := range []struct {
		q    question
		want string // the best first
	}{
		{question{words: "diving"}, "/diver/ /moon/"},
		{question{words: "diving WATCH"}, "/moon/ /diver/"}, // the title says watch
		{question{words: "rolex space"}, ""},
		{question{words: "steel"}, "/diver/"},
		{question{words: "steel wat"}, "/diver/"}, // the last word can go on
		{question{words: "wat"}, "/moon/ /diver/"},
		{question{words: "wat "}, ""}, // but not after a space
		{question{words: "wat steel"}, ""},
		{question{words: "plongée mont"}, "/fr/plongee/"},
		{question{words: "plongee montres"}, "/fr/plongee/"}, // as French finds words
		{question{words: "the"}, ""},
		{question{words: ""}, ""},
		{question{words: "uhr"}, "/de/uhr/"},
		{question{words: "un", language: "it"}, ""},
		{question{words: "watch", language: "fr"}, ""},
		{question{words: "watch", language: "ja"}, ""},
		{question{words: "wacth divi"}, "/moon/ /diver/"}, // no page has them
		{question{words: "stele"}, "/diver/"},
		{question{words: "plognée"}, "/fr/plongee/"},
		{question{words: "stele", language: "fr"}, ""},
		{question{words: "stele space"}, ""},
		{question{words: "xqzwk"}, ""},
		{question{words: "wacth" + strings.Repeat(" watch", 9)}, "/moon/ /diver/"},
		{question{words: "wacth" + strings.Repeat(" watch", 10)}, ""}, // with more, it does not look for similar ones
		{question{words: "stele", filters: []string{"brand:Omega"}}, ""},
		{question{words: `"for diving"`}, "/diver/ /moon/"},
		{question{words: `"watch moon"`}, ""},
		{question{words: `"moon watch"`}, "/moon/"},
		{question{words: `"watch moon`}, "/moon/"}, // no phrase yet
		{question{words: `“montre de plongée”`}, "/fr/plongee/"},
		{question{words: `"montre plongée"`}, ""}, // there is a word between
		{question{words: `"the" watch `}, "/moon/ /diver/"},
		{question{words: "watch -moon"}, "/diver/"},
		{question{words: "watch -mo"}, "/moon/ /diver/"}, // only the last word to find can go on
		{question{words: "watch -mo*"}, "/diver/"},
		{question{words: `watch -"moon watch"`}, "/diver/"},
		{question{words: "-watch"}, "/plain/ /fr/plongee/ /de/uhr/ /es/reloj/ /it/orologio/"},
		{question{words: "-watch -montre -un"}, "/plain/ /de/uhr/ /es/reloj/ /it/orologio/"},
		{question{words: "space OR steel "}, "/moon/ /diver/"},
		{question{words: "space | montre "}, "/fr/plongee/ /moon/"},
		{question{words: "stele OR spcae "}, "/moon/ /diver/"},
		{question{words: "space OR cat "}, "/moon/"},
		{question{words: "brand:Rolex "}, "/diver/ /fr/plongee/"},
		{question{words: "Brand:rolex the "}, "/diver/"}, // in French, it is tea
		{question{words: "brand:rol"}, "/diver/ /fr/plongee/"},
		{question{words: "brand:rol "}, ""},
		{question{words: "brand:rol* -tags:steel"}, "/fr/plongee/"},
		{question{words: `brand:"ome`}, "/moon/"},
		{question{words: `brand:"ome"`}, ""},
		{question{words: "brand:omega watch "}, "/moon/"},
		{question{words: "brand:rolex wacth "}, "/diver/"},
		{question{words: "brand:rolex", language: "fr"}, "/fr/plongee/"},
		{question{words: "colour:red"}, ""},
		{question{words: "title:watch"}, "/moon/"},
		{question{words: "title:wat -title:moon"}, ""},
		{question{words: `title:"moon watch"`}, "/moon/"},
		{question{words: `""`}, ""},
		{question{everything: true, language: "fr"}, "/fr/plongee/"},
		{question{everything: true}, "/diver/ /moon/ /plain/ /fr/plongee/ /de/uhr/ /es/reloj/ /it/orologio/"},
		{question{everything: true, offset: 5}, "/es/reloj/ /it/orologio/"},
		{question{everything: true, filters: []string{"brand:Rolex"}}, "/diver/ /fr/plongee/"},
		{question{everything: true, filters: []string{"BRAND:Rolex", "brand:Omega"}}, "/diver/ /moon/ /fr/plongee/"},
		{question{everything: true, filters: []string{"brand:Rolex", "tags:steel"}}, "/diver/"},
		{question{everything: true, filters: []string{"brand:rolex"}}, ""},
		{question{everything: true, filters: []string{"colour:red"}}, ""},
	} {
		c.q.limit = 100
		a, err := s.search(t.Context(), c.q)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range a.Results {
			got = append(got, r.URL)
		}
		if strings.Join(got, " ") != c.want || a.Total != len(got)+c.q.offset {
			t.Errorf("%+v finds %d: %q", c.q, a.Total, got)
		}
	}
}

// A page can have the same typing error.
func TestSameMistake(t *testing.T) {
	var pages []page
	for i := range 101 {
		pages = append(pages, page{URL: fmt.Sprint(i), Title: "Kubernetes", Language: "en"})
	}
	pages[7].Title = "Kuberentes"
	pages[8].Title = "Kubernetes and etcd"
	for add, want := range map[int]string{0: "101 [kuberentes]", 1: "1 []"} {
		s, err := indexOf(pages[add:])
		if err != nil {
			t.Fatal(err)
		}
		a, err := s.search(t.Context(), question{words: "kuberentes", limit: 1})
		if err != nil || fmt.Sprint(a.Total, " ", a.Misspelt) != want || a.Results[0].URL != "7" {
			t.Errorf("%+v, %v", a, err)
		}
		if a, err = s.search(t.Context(), question{words: "etcd", limit: 1}); err != nil || a.Total != 1 || len(a.Misspelt) > 0 {
			t.Errorf("%+v, %v", a, err)
		}
	}
	// Three pages with the mistake, and a hundred times as many with the right word. Four are
	// no mistake.
	for wrong, want := range map[int]int{3: 303, 4: 4} {
		var pages []page
		for i := range 300 + wrong {
			pages = append(pages, page{URL: fmt.Sprint(i), Title: "Kubernetes", Language: "en"})
			if i < wrong {
				pages[i].Title = "Kuberentes"
			}
		}
		s, err := indexOf(pages)
		if err != nil {
			t.Fatal(err)
		}
		if a, err := s.search(t.Context(), question{words: "kuberentes", limit: 1}); err != nil || a.Total != want {
			t.Errorf("%d with the mistake: %+v, %v", wrong, a, err)
		}
	}
	s, err := indexOf(pages)
	if err != nil {
		t.Fatal(err)
	}
	for looks := range 40 { // a visitor can leave at any moment
		if _, err := s.search(&late{t.Context(), looks}, question{words: "kuberentes"}); err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
}

func TestSearchCommand(t *testing.T) {
	path := buildFrom(t, watches)
	expect(t, 0, []string{"search", path, "diving", "-limit", "1", "-offset", "1"}, "2 found\n", "2. A moon watch\n   /moon/\n   Worn in space.")
	expect(t, 0, []string{"search", "-filter", "tags:steel", path}, "1 found\n")
	expect(t, 0, []string{"search", path, "-language", "fr-CH"}, "1 found\n")
	expect(t, 0, []string{"search", path, "--", "-diving"}, "5 found\n")
	expect(t, 0, []string{"search", path, `"for diving"`}, "2 found\n")
	expect(t, 0, []string{"search", path, "watch", "diving", "-explain"},
		"all of\n", `title.en matches "watch", word "watch"`, "5 weight, ", "documents with the word", `content.en matches "diving", word "dive"`)
	expect(t, 0, []string{"search", path, "wacth", "diving"}, "2 found with words like \"wacth\"\n")
	expect(t, 0, []string{"search", path, "wacth", "OR", "xyzzyplugh"}, "2 found with words like \"wacth\"\n") // nothing is like the other
	expect(t, 0, []string{"search", path, "wacth", "diving", "-json"}, `],"misspelt":["wacth"],`)
	expect(t, 0, []string{"search", path, "steel", "-json"},
		`{"total":1,"results":[{"id":0,"url":"/diver/","hierarchy":["A diver from 1969"],"title":"A diver from 1969","snippet":"Steel <b>and</b> black.","score":`,
		`"facets":{"brand":["Rolex"],"tags":["diving","steel"]}}],"facets":{"brand":{"Rolex":1},"tags":{"diving":1,"steel":1}},"index":"`)
	expect(t, 0, []string{"search", buildFrom(t, `[{"url": "a", "title": "A"}]`), "-json"},
		`{"total":1,"results":[{"id":0,"url":"a","hierarchy":["A"],"title":"A","snippet":"","score":1}],"index":"`)
	expect(t, 2, []string{"search", path, "-filter", "steel"}, `goardex: "steel": a filter is a facet and a value`, "usage: goardex search")
	expect(t, 2, []string{"search", path, "-limit", "-1"}, "negative")
	expect(t, 2, []string{"search", path, "-offset", "-1"}, "negative")
	expect(t, 2, []string{"search", path, "-site", "/v1/"}, "no page says that it is in a site at /v1/")
	expect(t, 2, []string{"search", path, "-json", "-explain"}, "leave out -explain")
	expect(t, 0, []string{"search", path, ""}, "0 found\n")
	expect(t, 0, []string{"search", path, "-filter", "brand:Rolex", " "}, "2 found\n") // as serve does

	many := write(t, "many.goardex", "")
	b, err := newBuilder(t.Context(), slices.Repeat([]page{{URL: "/", Title: "A", Language: "en"}}, 30), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := command.Save(t.Context(), b, many); err != nil {
		t.Fatal(err)
	}
	for want, args := range map[int][]string{10: {"search", many}, 20: {"search", many, "-json"}, 5: {"search", many, "-json", "-limit", "5"}} {
		_, stdout, _ := goardexSays(t, args...)
		if n := strings.Count(stdout, `"url"`) + strings.Count(stdout, ". A\n"); n != want {
			t.Errorf("%q gives %d results", args, n)
		}
	}
	expect(t, 1, []string{"search", "no such file"}, "no such file")
	expect(t, 1, []string{"info", "no such file"}, "no such file")
}

// index makes one with a program's own fields.
func index(t *testing.T, fields []goardex.Field, values ...goardex.Value) string {
	t.Helper()
	b, err := goardex.NewBuilder(fields...)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Add(values...); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "own.goardex")
	if _, err := command.Save(t.Context(), b, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOtherIndexes(t *testing.T) {
	vector := goardex.Vector("vector", 2)
	own := index(t, []goardex.Field{vector}, vector.Value([]float32{1, 2}))
	expect(t, 0, []string{"check", own}, "undamaged")
	expect(t, 0, []string{"info", own}, "1 document, ", "vector (vector, 2 numbers)")
	expect(t, 1, []string{"search", own}, "goardex build did not make this index")

	other := title(goardex.Language{Name: "en", Analyzer: whitespace.Analyzer})
	expect(t, 1, []string{"search", index(t, []goardex.Field{card, language, other})}, "build it again")
	expect(t, 1, []string{"serve", index(t, []goardex.Field{card, language, goardex.Int64("facets.brand")})}, "another type")
	expect(t, 1, []string{"search", index(t, []goardex.Field{card, language, goardex.Int64("site")})}, "another type")
	expect(t, 1, []string{"search", index(t, []goardex.Field{card, language, title(lang.Of("en"))})}, "description.en")

	// From before there were phrases.
	en := goardex.Language{Name: "en", Analyzer: english.Analyzer}
	old := []goardex.Field{card, language, goardex.Multilingual("title", en), goardex.Multilingual("description", en), goardex.Multilingual("content", en)}
	expect(t, 1, []string{"search", index(t, old)}, "build it again")

	broken := index(t, []goardex.Field{card, language}, card.Value([]byte("{")))
	expect(t, 1, []string{"search", broken}, "page 0: unexpected end of JSON")
}

func TestCheck(t *testing.T) {
	good := buildFrom(t, watches)
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	short := write(t, "short", string(data[:len(data)-1]))
	changed := bytes.Clone(data)
	changed[len(changed)-1]++
	wrong := write(t, "wrong", string(changed))
	code, stdout, stderr := goardexSays(t, "check", short, good, wrong, write(t, "text", "hello"))
	if code != 1 || stdout != good+": complete and undamaged\n" {
		t.Errorf("%d: %s", code, stdout)
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "goardex: "+short+": damaged index: ") ||
		!strings.HasPrefix(lines[1], "goardex: "+wrong+": damaged index: ") || !strings.HasSuffix(lines[2], string(filepath.Separator)+"text: not an index") {
		t.Errorf("%q", lines)
	}
}

// ask sends a request to a handler, and returns the answer and the log.
func ask(t *testing.T, s *site, target string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var logged bytes.Buffer
	log := newLog(&logged, false, true, false)
	w := httptest.NewRecorder()
	handler(only(s), "https://example.com", log).ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", target, nil))
	return w, logged.String()
}

func only(s *site) func() *site { return func() *site { return s } }

func TestHealth(t *testing.T) {
	path := buildFrom(t, watches)
	s, err := openSite(path)
	if err != nil {
		t.Fatal(err)
	}
	w, log := ask(t, s, "/health")
	if w.Code != 200 || w.Body.String() != `{"status":"ok","pages":7,"index":"`+s.id+`"}`+"\n" || log != "" {
		t.Errorf("%d %s: %s", w.Code, w.Body, log)
	}
	// So someone who sends a new index can see when it is there.
	expect(t, 0, []string{"info", path}, "7 documents, ", ", index "+s.id+"\n")
	if other := openFrom(t, `[{"url": "a", "title": "A"}]`); len(s.id) != 32 || other.id == s.id {
		t.Errorf("the identities are %q and %q", s.id, other.id)
	}
}

func TestHandler(t *testing.T) {
	s := openFrom(t, watches)
	for _, c := range []struct {
		target string
		status int
		body   string
		log    []string
	}{
		{"/api/search?query=diving&limit=1", 200, `{"total":2,"results":[{"id":0,"url":"/diver/",`, []string{"        2 found  ", ` ms  "diving"` + "\n"}},
		{"/api/search?query=", 200, `{"total":0,"results":[],"facets":{},"index":"` + s.id + `"}`, []string{"0 found"}},
		{"/api/search?query=+", 200, `{"total":0,"results":[],"facets":{},"index":"` + s.id + `"}`, []string{"0 found"}},
		{"/api/search?query=&filter=brand:Omega", 200, `{"total":1,"results":[{"id":1,"url":"/moon/",`, []string{"1 found", "  brand:Omega\n"}},
		{"/api/search?limit=0", 200, `{"total":7,"results":[],"facets":{"brand":{"Omega":1,"Rolex":2},`, []string{"7 found", "  every page\n"}},
		{"/api/search?offset=6&language=en-GB", 200, `{"total":3,"results":[],`, []string{"every page  in en-gb  from 7\n"}},
		{"/api/search?limit=ten", 400, `{"error":"limit must be a whole number, from 0"}`, []string{"refused", "limit must be"}},
		{"/api/search?offset=-1", 400, `{"error":"offset must be a whole number, from 0"}`, nil},
		{"/api/search?limit=101", 400, `{"error":"limit is at most 100"}`, nil},
		{"/api/search?filter=Omega", 400, `{"error":"\"Omega\": a filter is a facet and a value, such as city:Geneva"}`, nil},
		{"/api/search?query=a&query=b", 400, `{"error":"query is there more than once"}`, nil},
		{"/api/search?limit=1&limit=1", 400, `{"error":"limit is there more than once"}`, nil},
		{"/api/search?query=%zz", 400, `{"error":"the request is not encoded as it should be"}`, nil},
		{"/api/search?query=" + strings.Repeat("x", 4000-len("query=")), 200, `{"total":0,`, nil},
		{"/api/search?query=" + strings.Repeat("x", 4001-len("query=")), 400, `{"error":"a request is at most 4000 bytes"}`, nil},
		{"/api/search?query=" + strings.Repeat("x", 4000), 400, `{"error":"a request is at most 4000 bytes"}`, nil},
		{"/search?query=diving", 404, `{"error":"searches are GET /api/search"}`, []string{"  searches are GET /api/search, not GET /search\n"}},
	} {
		w, log := ask(t, s, c.target)
		log = strings.Replace(log, "  slow", "", 1) // on a busy machine
		if w.Code != c.status || !strings.HasPrefix(w.Body.String(), c.body) || w.Header().Get("Content-Type") != "application/json" ||
			w.Header().Get("Access-Control-Allow-Origin") != "https://example.com" {
			t.Errorf("%.80s: %d %v\n%s", c.target, w.Code, w.Header(), w.Body)
		}
		for _, text := range c.log {
			if !strings.Contains(log, text) {
				t.Errorf("%.80s: the log does not say %q: %q", c.target, text, log)
			}
		}
	}
	var many []page
	for i := range 101 {
		many = append(many, page{URL: fmt.Sprint(i), Title: "A page", Language: "en"})
	}
	crowd, err := indexOf(many)
	if err != nil {
		t.Fatal(err)
	}
	for target, want := range map[string]int{"/api/search": 20, "/api/search?query=page": 20, "/api/search?limit=100": 100} {
		w, _ := ask(t, crowd, target)
		var a answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.Total != 101 || len(a.Results) != want {
			t.Errorf("%s: %d of %d, %v", target, len(a.Results), a.Total, err)
		}
	}
	for path, want := range map[string]int{"/api/search": 405, "/api/search.js": 405, "/health": 405, "/api": 404} {
		w := httptest.NewRecorder()
		handler(only(s), "", newLog(io.Discard, false, true, false)).ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != want || (w.Header().Get("Allow") == "GET, HEAD") != (want == 405) {
			t.Errorf("POST %s: %d %v", path, w.Code, w.Header())
		}
	}
	w := httptest.NewRecorder()
	handler(only(s), "", newLog(io.Discard, false, true, false)).ServeHTTP(w, httptest.NewRequest("GET", "/api/search", nil))
	if _, ok := w.Header()["Access-Control-Allow-Origin"]; ok {
		t.Error("lets other sites in without being asked")
	}
}

func TestFailedSearch(t *testing.T) {
	s, err := openSite(index(t, []goardex.Field{card, language}, card.Value([]byte("{"))))
	if err != nil {
		t.Fatal(err)
	}
	w, log := ask(t, s, "/api/search")
	if w.Code != 500 || w.Body.String() != `{"error":"the search failed"}`+"\n" || !strings.Contains(log, "failed") || !strings.Contains(log, "unexpected end of JSON") {
		t.Errorf("%d %s: %s", w.Code, w.Body, log)
	}
}

// late is a context that ends after it has been looked at a few times.
type late struct {
	context.Context
	left int
}

func (c *late) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// gone is the answer to someone who has left.
type gone struct{ http.ResponseWriter }

func (gone) Write([]byte) (int, error) { return 0, errors.New("gone") }

// A visitor can leave at any moment of a search.
func TestAbandoned(t *testing.T) {
	s := openFrom(t, watches)
	for _, words := range []string{"diving", "wacth"} {
		for looks := 0; ; looks++ {
			_, err := s.search(&late{t.Context(), looks}, question{words: words, limit: 10, explain: true})
			if err == nil {
				if looks < 3 {
					t.Errorf("a search looks only %d times", looks)
				}
				break
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var logged bytes.Buffer
	w := httptest.NewRecorder()
	handler(only(s), "", newLog(&logged, true, false, false)).ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/api/search?query=diving", nil))
	if w.Body.Len() != 0 || !strings.Contains(logged.String(), `"outcome":"abandoned","ms":`) {
		t.Errorf("%s: %s", w.Body, logged.String())
	}
	logged.Reset()
	handler(only(s), "", newLog(&logged, true, false, false)).ServeHTTP(gone{w}, httptest.NewRequest("GET", "/api/search?query=diving", nil))
	if !strings.Contains(logged.String(), `"outcome":"abandoned","ms":`) {
		t.Errorf("%s", logged.String())
	}
}

func TestLog(t *testing.T) {
	q := question{words: "a\x1b[31m\nb", filters: []string{"x:\ny"}, needs: []need{{"tags", []string{"a", "b\n"}}}, language: "f\n", offset: 1200}
	for _, words := range []bool{false, true} {
		var text, lines bytes.Buffer
		for _, log := range []*searchLog{newLog(&text, false, words, false), newLog(&lines, true, words, false)} {
			log.search(q, command.Event{Outcome: "found", Status: 200})
		}
		want := `  x:\ny  tags:a or b\n  in f\n  from 1,201` + "\n"
		if words {
			want = `  "a\x1b[31m\nb"` + want
		}
		if got := text.String(); !strings.HasSuffix(got, want) || strings.Contains(got, "31m") != words {
			t.Errorf("got %q, want %q", got, want)
		}
		var m map[string]any
		if err := json.Unmarshal(lines.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		if query, ok := m["query"]; ok != words || ok && query != q.words {
			t.Errorf("query is %q", query)
		}
		if m["offset"] != 1200.0 || m["language"] != "f\n" || m["filters"].([]any)[0] != "x:\ny" || m["filters"].([]any)[1] != "tags:a or b\n" {
			t.Errorf("%v", m)
		}
	}
}

// output can be read while the server writes it.
type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// serving starts the server, asks it something, and returns its log.
func serving(t *testing.T, path string, searches int, flags ...string) string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var log output
	code := make(chan int, 1)
	go func() {
		args := append([]string{"serve", path}, flags...)
		if !slices.Contains(flags, "-port") {
			args = append(args, "-listen", "127.0.0.1:0")
		}
		code <- program.Run(ctx, args, io.Discard, &log)
	}()
	address := ""
	for start := time.Now(); address == ""; time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("it did not start: %s", log.String())
		}
		s := log.String()
		if _, rest, ok := strings.Cut(s, `"address":"`); ok {
			address, _, _ = strings.Cut(rest, `"`)
		} else if _, rest, ok := strings.Cut(s, "http://"); ok {
			address, _, _ = strings.Cut(rest, "/")
		}
	}
	for range searches {
		r, err := http.Get("http://" + address + "/api/search?query=diving")
		if err != nil {
			t.Fatal(err)
		}
		var a answer
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil || a.Total != 2 {
			t.Errorf("%+v, %v", a, err)
		}
		r.Body.Close()
	}
	stop()
	if c := <-code; c != 0 {
		t.Errorf("exit code %d", c)
	}
	return log.String()
}

// A server reads all of a new index before it uses it.
func TestDamagedReload(t *testing.T) {
	path := buildFrom(t, watches)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(data, []byte(`{"id":0,"url":"/diver/"`))
	if at < 0 {
		t.Fatal("where is the page?")
	}
	data[at] = '!'
	damaged := write(t, "damaged.goardex", string(data))
	if _, err := openSite(damaged); err != nil {
		t.Errorf("Open finds it already: %v", err)
	}
	if _, err := openWhole(damaged); !errors.Is(err, goardex.ErrDamaged) || !strings.HasPrefix(err.Error(), damaged+": ") {
		t.Error(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second) // or a server that starts goes on
	defer stop()
	var stderr bytes.Buffer
	if code := program.Run(ctx, []string{"serve", damaged, "-port", "0"}, io.Discard, &stderr); code != 1 || !strings.HasPrefix(stderr.String(), "goardex: "+damaged+": damaged index") {
		t.Errorf("%d %s", code, stderr.String())
	}
}

// Wherever a file is damaged, opening it gives an error or a site.
func TestDamagedSite(t *testing.T) {
	data, err := os.ReadFile(buildFrom(t, `[
		{"url": "/v1/", "title": "Bezel", "site": "/v1/", "facets": {"tags": ["steel"]}}, {"url": "/v2/", "title": "Lunette", "language": "fr", "site": "/v2/"}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	refused := 0
	for at := range data {
		data[at] ^= 0x55
		if ix, err := goardex.Open(data); err == nil {
			if _, err := newSite(ix); err != nil {
				refused++
			}
		}
		data[at] ^= 0x55
	}
	if refused == 0 {
		t.Error("nothing is found out")
	}
}

func TestServe(t *testing.T) {
	path := buildFrom(t, watches)
	log := serving(t, path, 1)
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"msg":"serving"`) || !strings.Contains(lines[0], `"pages":7,"languages":["de","en","es","fr-ch","it"]`) ||
		!strings.Contains(lines[1], `"found":2`) || strings.Contains(log, "diving") || !strings.Contains(lines[2], `"msg":"stopped","searches":1,"refused":0,"failed":0`) {
		t.Errorf("%s", log)
	}
	if log := serving(t, path, 1, "-log-queries"); !strings.Contains(log, `"query":"diving"`) {
		t.Errorf("%s", log)
	}
	if log := serving(t, path, 1, "-log", "text"); !strings.Contains(log, "7 pages in de, en, es, fr-ch, it, ") || strings.Contains(log, "diving") ||
		!strings.Contains(log, ": 1 search, 0 refused, 0 failed.\n") {
		t.Errorf("%s", log)
	}
	if log := serving(t, path, 2, "-log", "text", "-quiet"); !strings.Contains(log, ": 2 searches, ") {
		t.Errorf("%s", log)
	}
	if log := serving(t, path, 1, "-port", "0"); !strings.Contains(log, `"address":"127.0.0.1:`) && !strings.Contains(log, `"address":"[::1]:`) {
		t.Errorf("%s", log)
	}
	expect(t, 2, []string{"serve", path, "-port", "80", "-listen", ":80"}, "leave out -port")
	expect(t, 2, []string{"serve", path, "-port", "65536"}, "goardex: -port is at most 65535")
	expect(t, 2, []string{"serve", path, "-log", "xml"}, `-log is text or json, not "xml"`)
	expect(t, 1, []string{"serve", "no such file"}, "no such file")
	expect(t, 1, []string{"serve", path, "-listen", "nowhere:x"}, "goardex: listen")
}
