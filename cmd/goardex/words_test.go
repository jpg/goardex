// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/cmd/internal/lang"
)

// urls are the addresses that a search finds, sorted.
func urls(t *testing.T, s *site, q question) string {
	t.Helper()
	q.limit = 100
	a, err := s.search(t.Context(), q)
	if err != nil {
		return err.Error()
	}
	var out []string
	for _, r := range a.Results {
		out = append(out, r.URL)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestNamesAndScripts(t *testing.T) {
	s := openFrom(t, `[
		{"url": "/compose", "title": "Compose", "content": "Put compose.yaml beside max_connections and v1.2."},
		{"url": "/apart", "title": "Apart", "content": "Some yaml here, and there we compose."},
		{"url": "/th", "title": "นาฬิกาดำน้ำ", "language": "th"},
		{"url": "/ja", "title": "腕時計", "content": "東京で買う", "language": "ja"},
		{"url": "/pt", "title": "Informações", "language": "pt-BR"}
	]`)
	for _, c := range []struct{ words, want string }{
		{"compose.yaml ", "/apart /compose"},
		{"yaml", "/apart /compose"},
		{`"compose.yaml"`, "/compose"},
		{"connections", "/compose"},
		{"max_connections", "/compose"},
		{"max_con", "/compose"},
		{"1.2 ", ""},
		{"นาฬิกา", "/th"},
		{"ดำน้ำ ", "/th"},
		{"時計 ", "/ja"},
		{"腕 ", "/ja"},
		{"計 ", "/ja"},
		{`"腕"`, "/ja"},
		{`"東京"`, "/ja"},
		{"京東 ", ""},
		{"informacoes ", "/pt"},
		{"informações ", "/pt"},
		{"informacao ", "/pt"},
		{"informac\u0327o\u0303es ", "/pt"},
		{"ＣＯＭＰＯＳＥ ", "/apart /compose"},
	} {
		if got := urls(t, s, question{words: c.words}); got != c.want {
			t.Errorf("%s: %q, want %q", c.words, got, c.want)
		}
	}
	// The page with the very name comes first.
	a, err := s.search(t.Context(), question{words: "compose.yaml ", limit: 1})
	if err != nil || a.Results[0].URL != "/compose" {
		t.Errorf("%+v, %v", a, err)
	}
}

// "pt" is for every kind of Portuguese, and a kind that the site does not have gets the rest.
func TestRegions(t *testing.T) {
	s := openFrom(t, `[
		{"url": "/br", "title": "Relógio", "language": "pt_BR"}, {"url": "/pt", "title": "Relógio", "language": "pt-PT"},
		{"url": "/en", "title": "Relógio", "language": "en"}, {"url": "/fr", "title": "Relógio", "language": "fr"}
	]`)
	for language, want := range map[string]string{
		"": "/br /en /fr /pt", "pt": "/br /pt", "pt-br": "/br", "pt-pt": "/pt", "pt-ao": "/br /pt", "fr-ch": "/fr", "de": "", "de-ch": "",
	} {
		for _, q := range []question{{words: "relógio "}, {everything: true}} {
			q.language = language
			if got := urls(t, s, q); got != want {
				t.Errorf("%s: %q, want %q", language, got, want)
			}
		}
	}
}

func TestSites(t *testing.T) {
	page := func(meta string) *fstest.MapFile {
		return file(meta + "<title>Diving</title><h1>Diving</h1><p>Watch</p>")
	}
	pages, _, err := readFolder(fstest.MapFS{
		"index.html": page(""), "a/index.html": page(""), "_search/client.js": file(""), "v2/docs/_search/index.html": page(""), // a page that is only called that

		"v1/index.html": page(""), "v1/a/index.html": page(""), "v1/_search/client.js": file(""),
		"v2/a/index.html": page(`<meta name="goardex-site" content="https://example.com/v2/">`), "v2/b/index.html": page(""),
	})
	if err != nil {
		t.Fatal(err)
	}
	placeAll(pages)
	b, err := newBuilder(t.Context(), pages, "https://example.com/shop")
	if err != nil {
		t.Fatal(err)
	}
	s := siteOf(t, b)
	const at = "https://example.com/shop"
	for site, want := range map[string]string{
		"/shop/":                       at + "/ " + at + "/a/",
		"/shop/v1/":                    at + "/v1/ " + at + "/v1/a/",
		"shop/v1":                      at + "/v1/ " + at + "/v1/a/",
		"https://example.com/shop/v2/": at + "/v2/a/ " + at + "/v2/b/ " + at + "/v2/docs/_search/",
		"/v1/":                         `no page says that it is in a site at /v1/; "goardex help open" has the line that does`,
	} {
		for _, q := range []question{{words: "diving"}, {words: "divnig"}, {everything: true}} {
			q.site = site
			if got := urls(t, s, q); got != want {
				t.Errorf("%s: %q, want %q", site, got, want)
			}
		}
	}
	for _, p := range pages {
		if p.URL == "/v1/a/" && len(p.place) != 1 {
			t.Errorf("%s is below another site: %q", p.URL, p.place)
		}
	}

	// Another site can have more languages, or call them otherwise.
	languages := openFrom(t, `[
		{"url": "/v1/", "title": "Relógio", "language": "pt", "site": "/v1/"}, {"url": "/v2/", "title": "Relógio", "language": "pt-br", "site": "/v2/"},
		{"url": "/v2/en/", "title": "Clock", "language": "en", "site": "/v2/"}
	]`)
	for _, q := range []question{
		{words: "relógio ", language: "pt-br", site: "/v1/"}, {everything: true, language: "pt-br", site: "/v1/"}, {words: "relogoi ", language: "pt-br", site: "/v1/"},
		{words: "relógio ", site: "/v1/"}, {everything: true, language: "en", site: "/v1/"},
	} {
		if got, want := urls(t, languages, q), map[bool]string{false: "/v1/"}[q.language == "en"]; got != want {
			t.Errorf("%+v: %q, want %q", q, got, want)
		}
	}

	// On this machine the address can be longer than the folder knows.
	if b, err = newBuilder(t.Context(), pages, ""); err != nil {
		t.Fatal(err)
	}
	s = siteOf(t, b)
	if got := urls(t, s, question{everything: true, site: "/shop/v1/"}); !strings.HasPrefix(got, "no page says") {
		t.Error(got)
	}
	s.pages = pages
	if got := urls(t, s, question{everything: true, site: "/shop/v1/"}); got != "/v1/ /v1/a/" {
		t.Error(got)
	}
	w, log := ask(t, s, "/api/search?query=diving&site=/v1/")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"total":2`) || !strings.Contains(log, "  at /v1/") {
		t.Errorf("%d %s\n%s", w.Code, w.Body, log)
	}

	// Most sites are only one, and need say nothing.
	if s := openFrom(t, watches); s.ix.Has(home) {
		t.Error("the index has sites")
	}
	expect(t, 0, []string{"search", buildFrom(t, `[{"url": "/v1/a", "title": "Bezel", "site": "v1"}, {"url": "/a", "title": "Bezel"}]`), "bezel", "-site", "/v1/"}, "1 found")
}

// A file says how its words were made, so an older one is searched in that way.
func TestAnalyzersOfFiles(t *testing.T) {
	made := func(l goardex.Language) *goardex.Builder {
		all := []goardex.Language{l}
		b, err := goardex.NewBuilder(title(all...), description(all...), content(all...), language, card)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Add(title(all...).Value(l, "Les montres de plongée"), language.Value(l.Name), card.Value([]byte(`{"url": "/a"}`))); err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, l := range []goardex.Language{
		{Name: "fr", Analyzer: french.Analyzer}, {Name: "en", Analyzer: english.Analyzer}, {Name: "pl", Analyzer: standard.Analyzer},
		lang.Of("fr"), lang.Of("pl"), lang.Of("xx"),
	} {
		s := siteOf(t, made(l))
		if got := urls(t, s, question{words: "montres "}); got != "/a" {
			t.Errorf("%s: %q", l.Analyzer.Name(), got)
		}
	}

	var file strings.Builder
	if _, err := made(goardex.Language{Name: "fr", Analyzer: later{french.Analyzer}}).WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	if _, err := openSite(write(t, "later", file.String())); !errors.Is(err, goardex.ErrAnalyzer) || !strings.Contains(err.Error(), "build it again") {
		t.Error(err)
	}
}

type later struct{ analysis.Analyzer }

func (later) Version() uint32 { return 1000 }

// What a search finds is marked too, in every script.
func TestMarks(t *testing.T) {
	pages := []page{
		{URL: "/a", Title: "Informações", Content: "Put compose.yaml there.", Language: "pt"},
		{URL: "/b", Title: "腕時計", Language: "ja"},
	}
	b, err := newBuilder(t.Context(), pages, "")
	if err != nil {
		t.Fatal(err)
	}
	s := siteOf(t, b)
	s.pages = pages
	for words, want := range map[string]string{
		"informacoes ": "[Informações] Put compose.yaml there.", "yaml ": "Informações Put compose.[yaml] there.", "腕時計 ": "[腕時計] ", "時計 ": "腕[時計] ",
	} {
		a, err := s.search(t.Context(), question{words: words, limit: 1, extract: true})
		if err != nil || len(a.Results) != 1 {
			t.Errorf("%s: %+v, %v", words, a, err)
			continue
		}
		if got := joined(a.Results[0].Heading) + " " + joined(a.Results[0].Extract); got != want {
			t.Errorf("%s: %s, want %s", words, got, want)
		}
	}
}
