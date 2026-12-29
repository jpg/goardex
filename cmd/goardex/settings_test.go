// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jpg/goardex"
)

// said is a folder's pages as one line each, with what Hugo's settings give them.
func said(t *testing.T, folder fs.FS) (lines, notes []string, pages []page) {
	t.Helper()
	pages, notes, err := readFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		lines = append(lines, fmt.Sprintf("%s%s in %s: %s %v %s", p.base, p.URL, p.Site, strings.Join(p.place, " » "), p.Facets, p.Meta))
	}
	return lines, notes, pages
}

func lined(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n%s", what, strings.Join(got, "\n"))
	}
}

// A site with two languages, as Hugo writes it for https://example.com/shop/.
func hugoShop() fstest.MapFS {
	return fstest.MapFS{
		"en/index.html":          file("<html lang=en><h1>Home"),
		"en/2026/été/index.html": file("<html lang=en><h1>Diver"),
		"en/moon/index.html":     file(`<html lang=en><meta name="goardex:brand" content="Omega"><script id="goardex-meta">{"own": 1}</script><h1>Moon`),
		"en/secret/index.html":   file("<html lang=en><h1>Secret"),
		"en/_search/meta.json": file(`{"v":1, "fields": ["title", "content", "headings"], "weights": [10, 1, 3], "pages": [
			["/shop/en/", ["Home"]], ["/shop/en/2026/%C3%A9t%C3%A9/", ["Watches", "Diver"]], ["/shop/en/moon/", ["Watches", "Moon"]], ["/shop/en/gone/", ["Gone"]]],
			"facetsFile": "f_0a.json", "metaBuckets": ["m_0.json", "m_1.json"], "inline": {"w": [], "p": []}}`),
		"en/_search/f_0a.json": file(`{"brand": {"Rolex": [1, 1]}, "params.tags": {"old": [1, 1], "deep": [1, 0]}}`),
		"en/_search/m_0.json":  file(`[null, {"stars": 5}]`),
		"en/_search/m_1.json":  file(`[{"stars": 4}, null]`),
		"fr/index.html":        file("<html lang=fr><h1>Accueil"),
		"fr/lune/index.html":   file("<html lang=fr><h1>Lune"),
		"fr/_search/meta.json": file(`{"v":1,"pages":[["/shop/fr/",["Accueil"]],["/shop/fr/lune/",null]]}`),
		"data/meta.json":       file(`{"a": 1}`), // something else
		"data/index.html":      file("<h1>Data"),
	}
}

func TestSettings(t *testing.T) {
	folder := hugoShop()
	lines, notes, pages := said(t, folder)
	lined(t, "pages", lines,
		"/shop/en/ in /en/: Home map[] map[]",
		`/shop/en/2026/%C3%A9t%C3%A9/ in /en/: Watches » Diver map[params.tags:[deep old]] map[stars:5]`,
		`/shop/en/moon/ in /en/: Watches » Moon map[brand:[Omega] params.tags:[old]] map[own:1]`,
		"/shop/fr/ in /fr/: Accueil map[] map[]",
		"/shop/fr/lune/ in /fr/:  map[] map[]", // its place comes later
		"/shop/data/ in :  map[] map[]")
	lined(t, "notes", notes, "left out 1 page that Hugo's search does not have")
	s, err := indexOf(pages)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]weights{"en": {Title: 10, Content: 1}}; !maps.Equal(s.weights, want) {
		t.Errorf("weights %v", s.weights)
	}
	for words, want := range map[string]int{"moon": 1, "secret": 0, "params.tags:old": 2, "title:diver": 1} {
		if a, err := s.search(t.Context(), question{words: words}); err != nil || a.Total != want {
			t.Errorf("%q finds %v, %v", words, a, err)
		}
	}

	// What cannot be used is as if it were not there, but for the site that it is about.
	for name, test := range map[string]struct{ text, note string }{
		"en/_search/meta.json": {`{"v":2,"pages":[]}`, "en/_search/meta.json: it has version 2, and this goardex knows only 1, so Hugo's search settings are not used"},
		"en/_search/f_0a.json": {`{"brand": {"Rolex": [1, 3]}}`, "its parts do not fit together"},
		"en/_search/m_0.json":  {`[null]`, "its parts do not fit together"},
		"en/_search/m_1.json":  {`[`, "unexpected end of JSON input"},
		"fr/_search/meta.json": {`{"v":1,"pages":[["/fr/nowhere/",[]]]}`, "its pages are not in this folder"},
	} {
		folder := hugoShop()
		folder[name] = file(test.text)
		lines, notes, _ := said(t, folder)
		all := strings.Join(lines, "\n")
		if len(notes) == 0 || !strings.Contains(notes[0], test.note) {
			t.Errorf("%s: %q", name, notes)
		}
		if strings.HasPrefix(name, "en/") != strings.Contains(all, "/secret/ in /en/: ") || !strings.Contains(all, "/lune/ in /fr/: ") {
			t.Errorf("%s:\n%s", name, all)
		}
	}
	for text, note := range map[string]string{
		`{"v":`: "unexpected end", `{"v":1,"pages":{}}`: "cannot unmarshal", `{"v":1,"pages":[["/shop/en/",[]]],"weights":[1]}`: "do not fit", `{"v":1}`: "not in this folder",
		`{"v":1,"facetsFile":"gone.json"}`: "gone.json",
	} {
		folder := hugoShop()
		folder["en/_search/meta.json"] = file(text)
		if _, notes, _ := said(t, folder); len(notes) != 1 || !strings.Contains(notes[0], note) {
			t.Errorf("%s: %q", text, notes)
		}
	}
	folder = fstest.MapFS{"index.html": file("<h1>Home"), "_search/meta.json": file(`{"v":2}`)}
	lines, notes, _ = said(t, folder)
	if len(notes) != 1 || lines[0] != "/ in /:  map[] map[]" {
		t.Errorf("%q %q", lines, notes)
	}
}

func TestSettingsPlaces(t *testing.T) {
	home, guide := file("<h1>Home"), file("<h1>Guide")
	for name, test := range map[string]struct {
		folder fstest.MapFS
		want   string
	}{
		"at the root": {fstest.MapFS{"index.html": home, "guide.html": guide, "_search/meta.json": file(`{"v":1,"pages":[["/",[]],["/guide.html",[]]]}`)},
			"/ in /, /guide.html in /"},
		"deep below a domain": {fstest.MapFS{"index.html": home, "guide/index.html": guide, "a/b/meta.json": file(`{"v":1,"pages":[["/x/y/",[]],["/x/y/guide/",[]]]}`)},
			"/x/y/ in /, /x/y/guide/ in /"},
		"a domain for each language": {fstest.MapFS{"en/index.html": home, "en/guide/index.html": guide, "en/_search/meta.json": file(`{"v":1,"pages":[["/",[]],["/guide/",[]]]}`)},
			"/en/ in /en/, /en/guide/ in /en/"},
		"versions": {fstest.MapFS{"index.html": home, "v1/index.html": home, "v1/old/index.html": guide,
			"_search/meta.json": file(`{"v":1,"pages":[["/",[]]]}`), "v1/_search/meta.json": file(`{"v":1,"pages":[["/v1/",[]]]}`)},
			"/ in /, /v1/ in /v1/"},
		"a tag that Hugo's search has": {fstest.MapFS{"tags/a/index.html": home, "x/index.html": guide, "_search/meta.json": file(`{"v":1,"pages":[["/tags/a/",[]],["/x/",[]]]}`),
			"tags/a/index.xml": file("<rss><channel><link>https://example.com/tags/a/</link><item><link>https://example.com/x/</link></item></channel></rss>")},
			"/tags/a/ in /, /x/ in /"},
		"each with a base of its own": {fstest.MapFS{"en/index.html": home, "en/x/index.html": file(`<meta name="goardex-site" content="/shop/en/"><h1>X`), "fr/index.html": home, "fr/y/index.html": file(`<meta name="goardex-site" content="/magasin/fr/"><h1>Y`),
			"en/_search/meta.json": file(`{"v":1,"pages":[["/shop/en/",[]],["/shop/en/x/",[]]]}`), "fr/_search/meta.json": file(`{"v":1,"pages":[["/magasin/fr/",[]],["/magasin/fr/y/",[]]]}`)},
			"/shop/en/ in /en/, /shop/en/x/ in /en/, /magasin/fr/ in /fr/, /magasin/fr/y/ in /fr/"},
		"a site without pages to find": {fstest.MapFS{"index.html": home, "v1/index.html": home, "v1/old/index.html": guide,
			"_search/meta.json": file(`{"v":1,"pages":[["/",[]]]}`), "v1/_search/meta.json": file(`{"v":1,"pages":[]}`)},
			"/ in /"},
		// Hugo's search knows it, and so it says where the others are.
		"a page that opts out": {fstest.MapFS{"index.html": file(`<meta name="goardex" content="none"><h1>Home`), "guide/index.html": guide,
			"_search/meta.json": file(`{"v":1,"pages":[["/",[]],["/guide/",[]]]}`)},
			"/guide/ in /"},
		"only pages that opt out are known": {fstest.MapFS{"index.html": file(`<meta name="goardex" content="none"><h1>Home`), "v1/index.html": guide,
			"_search/meta.json": file(`{"v":1,"pages":[["/",[]]]}`), "v1/_search/meta.json": file(`{"v":1,"pages":[["/v1/",[]]]}`)},
			"/v1/ in /v1/"},
	} {
		pages, notes, err := readFolder(test.folder)
		if slices.ContainsFunc(notes, func(note string) bool { return strings.Contains(note, "not used") }) {
			t.Errorf("%s: %q", name, notes)
		}
		var got []string
		for _, p := range pages {
			got = append(got, p.base+p.URL+" in "+p.Site)
		}
		if err != nil || strings.Join(got, ", ") != test.want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}

func TestSettingsWeights(t *testing.T) {
	for _, test := range []struct {
		fields string
		values []float64
		want   weights
	}{
		{"title content description headings", []float64{5, 1, 2, 3}, usual},
		{"title content", []float64{2, 1}, weights{Title: 2, Content: 1}},
		{"title description", []float64{2.5, 1}, weights{Title: 2.5, Description: .25}},
		{"content description", []float64{1, 4}, weights{Content: 1, Description: 1}},
		{"keywords", []float64{1}, usual},
	} {
		if got := (&hugoSearch{Fields: strings.Fields(test.fields), Weights: test.values}).weights(); got != test.want {
			t.Errorf("%s: %v", test.fields, got)
		}
	}
	// A part that a site leaves out is not searched, unless someone asks for titles.
	for _, test := range []struct {
		w    weights
		want map[string]int
	}{
		{weights{Title: 5}, map[string]int{"head": 1, "body": 0, "summary": 0, "title:head": 1, `"head line"`: 1, "sub head": 0}},
		{weights{Content: 1}, map[string]int{"head": 0, "body": 1, "summary": 0, "title:head": 1, "body text": 1}},
	} {
		s, err := indexOf([]page{{URL: "/x/", Title: "Head line", Description: "Summary", Content: "Body text", Language: "en", weights: test.w}})
		if err != nil {
			t.Fatal(err)
		}
		for words, want := range test.want {
			if a, err := s.search(t.Context(), question{words: words}); err != nil || a.Total != want {
				t.Errorf("%v: %q finds %v, %v", test.w, words, a, err)
			}
		}
	}
}

// An index whose weights are no good.
func TestSettingsDamaged(t *testing.T) {
	for want, value := range map[string]goardex.Value{"weights: ": weighing.Value([]byte("{")), "another type": goardex.Keyword(weighing.Name()).Value("x")} {
		var field goardex.Field = weighing
		if want == "another type" {
			field = goardex.Keyword(weighing.Name())
		}
		b, err := goardex.NewBuilder(language, card, field)
		if err == nil {
			err = b.Add(language.Value("en"), card.Value([]byte("{}")), value)
		}
		if err != nil {
			t.Fatal(err)
		}
		var saved bytes.Buffer
		if _, err := b.WriteTo(&saved); err != nil {
			t.Fatal(err)
		}
		ix, err := goardex.Open(saved.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := newSite(ix); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestSettingsUnreadable(t *testing.T) {
	folder := hugoShop()
	bad := errors.New("bad disk")
	if _, _, err := readFolder(unreadable{folder, "en/_search/meta.json", bad}); !errors.Is(err, bad) {
		t.Error(err)
	}
	if _, _, err := readFolder(unreadable{folder, "en/_search/meta.json", fs.ErrNotExist}); err != nil {
		t.Error(err)
	}
}

type unreadable struct {
	fstest.MapFS
	name string
	err  error
}

func (u unreadable) ReadFile(name string) ([]byte, error) {
	if name == u.name {
		return nil, u.err
	}
	return u.MapFS.ReadFile(name)
}

// The commands say what they leave out, and the addresses are those of the live site
// unless the user gives others.
func TestSettingsCommands(t *testing.T) {
	folder := t.TempDir()
	for name, f := range hugoShop() {
		put(t, folder, name, string(f.Data))
	}
	out := filepath.Join(t.TempDir(), "site.goardex")
	expect(t, 0, []string{"build", "-o", out, folder}, "left out 1 page that", "6 pages in en, fr")
	expect(t, 0, []string{"search", out, "-site", "/shop/fr/", "lune"}, "\n   /shop/fr/lune/\n")
	expect(t, 0, []string{"build", "-base", "https://example.com", "-o", out, folder}, "6 pages")
	expect(t, 0, []string{"search", out, "lune"}, "\n   https://example.com/fr/lune/\n")

	ctx, stop := context.WithCancel(t.Context())
	stop()
	var said bytes.Buffer
	if code := program.Run(ctx, []string{folder, "-no-browser", "-port", "0"}, &said, &said); code != 0 || !strings.Contains(said.String(), "left out 1 page that") {
		t.Errorf("%d %s", code, &said)
	}

	// Another setting alone is a change.
	w := &watched{folder: diskFolder(folder)}
	look := func(want string) {
		t.Helper()
		if err := w.look(); err != nil {
			t.Fatal(err)
		}
		a, err := w.live.Load().search(t.Context(), question{words: "diver", limit: 1})
		if err != nil || a.Results[0].URL != "/en/2026/%C3%A9t%C3%A9/" || strings.Join(a.Results[0].Hierarchy, " » ") != want {
			t.Errorf("%+v, %v", a, err)
		}
	}
	look("Watches » Diver")
	put(t, folder, "en/_search/meta.json", `{"v":1,"pages":[["/shop/en/2026/%C3%A9t%C3%A9/",["Clocks","Diver"]]]}`)
	look("Clocks » Diver")
}
