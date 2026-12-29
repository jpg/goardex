// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jpg/goardex/cmd/internal/command"
)

const shop = `[
	{"url": "/", "title": "Home"},
	{"url": "/watches/", "title": "Watches"},
	{"url": "/watches/old/diver/", "title": "Diver", "facets": {"tags": ["steel", "old"], "size": ["40"]}, "meta": {"thumb": "/d.webp", "stars": 5}},
	{"url": "/watches/moon/", "title": "Moon", "facets": {"tags": ["gold", "old"]}},
	{"url": "/watches/new/", "title": "New", "facets": {"tags": ["steel", "new"]}},
	{"url": "/fr/", "title": "Accueil", "language": "fr"},
	{"url": "/fr/montres/", "title": "Montres", "language": "fr"},
	{"url": "/fr/montres/lune/", "title": "Lune", "language": "fr"}
]`

func TestPlaces(t *testing.T) {
	a, err := openFrom(t, shop).search(t.Context(), question{everything: true, limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range a.Results {
		got = append(got, strings.Join(r.Hierarchy, " » "))
	}
	want := "Home, Watches, Watches » Diver, Watches » Moon, Watches » New, Accueil, Montres, Montres » Lune"
	if strings.Join(got, ", ") != want {
		t.Errorf("%q", got)
	}
}

func TestFilters(t *testing.T) {
	s := openFrom(t, shop)
	for filters, want := range map[string]string{
		`{"tags": "steel"}`:                                "Diver New",
		`{"Tags": ["new", "gold"]}`:                        "Moon New",
		`{"tags": [["steel", "gold"], ["old"]]}`:           "Diver Moon",
		`{"tags": [["steel"], "old"]}`:                     "Diver",
		`{"tags": "steel", "size": ["40"], "brand": null}`: "Diver",
		`{"tags": [[]]}`:                                   "",
		`{"colour": "red"}`:                                "",
		`{"tags": []}`:                                     "", // no filter, and no words
		`{}`:                                               "",
		`null`:                                             "",
	} {
		w, log := ask(t, s, "/api/search?query=&filters="+url.QueryEscape(filters))
		var a answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", filters, w.Code, w.Body)
		}
		var got []string
		for _, r := range a.Results {
			got = append(got, r.Title)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s finds %q", filters, got)
		}
		if strings.Contains(filters, `gold"], [`) && !strings.HasSuffix(log, "  tags:steel or gold  tags:old\n") {
			t.Errorf("%s: the log says %q", filters, log)
		}
	}
	for _, filters := range []string{`{`, `"tags"`, `{"tags": 1}`, `{"tags": [["a"], [1]]}`, `{"tags": {"a": 1}}`} {
		if w, _ := ask(t, s, "/api/search?filters="+url.QueryEscape(filters)); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "filters are like") {
			t.Errorf("%s: %d %s", filters, w.Code, w.Body)
		}
	}
}

// The name of a facet can have a colon, and so can a value.
func TestColons(t *testing.T) {
	s := openFrom(t, `[
		{"url": "/a", "title": "A", "facets": {"made": ["in:Bern"]}}, {"url": "/b", "title": "B", "facets": {"made:in": ["Bern"]}},
		{"url": "/c", "title": "C", "facets": {"made": ["x"]}}, {"url": "/d", "title": "D", "facets": {"made:in:the": ["Alps"]}}
	]`)
	for filter, want := range map[string]string{
		"made:in:Bern": "/b", "MADE:In:Bern": "/b", "made:x": "/c", "made:in:the:Alps": "/d", "made:in": "", "made:in:": "", "madeinx:Bern": "", "x:made:in:Bern": "",
	} {
		if got := urls(t, s, question{everything: true, filters: []string{filter}}); got != want {
			t.Errorf("%s: %s", filter, got)
		}
	}
}

func TestMeta(t *testing.T) {
	for script, want := range map[string]string{
		`<script type="application/json" id="goardex-meta">{"a": "</b>", "n": [1]}</script>`: `{"a":"</b>","n":[1]}`,
		`<script id=goardex-meta>[1]</script>`:                                               `null`,
		`<script id=goardex-meta>{</script>`:                                                 `null`,
		`<script id=other>{"a": 1}</script>`:                                                 `null`,
	} {
		p, _ := readHTML(script + "<h1>A")
		var got strings.Builder
		if command.WriteJSON(&got, p.Meta); strings.TrimSpace(got.String()) != want || p.Title != "A" {
			t.Errorf("%s gives %s, %q", script, got.String(), p.Title)
		}
	}
}

func TestBase(t *testing.T) {
	out := filepath.Join(t.TempDir(), "site.goardex")
	expect(t, 0, []string{"build", "-base", "/shop/", "-o", out, write(t, "pages.json", shop)}, "8 pages")
	expect(t, 0, []string{"search", out, "moon"}, "\n   /shop/watches/moon/\n")

	// It goes before every address that does not say which site it is on.
	pages := write(t, "pages.json", `[{"url": "a/", "title": "A"}, {"url": "/b/", "title": "B"}, {"url": "https://example.org/c", "title": "C"}, {"url": "//example.org/d", "title": "D"}, {"url": "mailto:e", "title": "E"}]`)
	for base, want := range map[string]string{
		"":                     "//example.org/d /b/ a/ https://example.org/c mailto:e",
		"/":                    "//example.org/d /b/ a/ https://example.org/c mailto:e",
		"/shop":                "//example.org/d /shop/a/ /shop/b/ https://example.org/c mailto:e",
		"https://example.com/": "//example.org/d https://example.com/a/ https://example.com/b/ https://example.org/c mailto:e",
	} {
		expect(t, 0, []string{"build", "-base", base, "-o", out, pages}, "5 pages")
		s, err := openSite(out)
		if err != nil {
			t.Fatal(err)
		}
		if got := urls(t, s, question{everything: true}); got != want {
			t.Errorf("-base %q: %s", base, got)
		}
	}

	// A template that says where the site begins has the base in it.
	folder := t.TempDir()
	put(t, folder, "v1/a/index.html", `<meta name="goardex-site" content="/shop/v1/"><h1>A`)
	put(t, folder, "v2/a/index.html", `<meta name="goardex-site" content="/v2/"><h1>A`)
	for _, base := range []string{"/shop", "https://example.com/shop/"} {
		expect(t, 0, []string{"build", "-base", base, "-o", out, folder}, "2 pages")
		for _, v := range []string{"/shop/v1/", "/shop/v2/"} {
			expect(t, 0, []string{"search", out, "-site", v}, "1 found\n", v+"a/\n")
		}
	}
}

// A browser asks whether it still has the client of this goardex.
func TestClientIsFresh(t *testing.T) {
	h := client("")
	r := httptest.NewRequest("GET", "/api/search.js", nil)
	first := httptest.NewRecorder()
	h(first, r)
	r.Header.Set("If-None-Match", first.Header().Get("ETag"))
	again := httptest.NewRecorder()
	h(again, r)
	if first.Code != 200 || first.Body.String() != string(searchClient) || first.Header().Get("Cache-Control") != "no-cache" || again.Code != http.StatusNotModified {
		t.Errorf("%d %v, then %d", first.Code, first.Header(), again.Code)
	}
}

// The functions of the client, run by Node, give what Hugo 0.173's give.
func TestClient(t *testing.T) {
	s := openFrom(t, shop)
	server := httptest.NewServer(handler(only(s), "*", newLog(t.Output(), false, true, false)))
	defer server.Close()
	res, err := http.Get(server.URL + "/api/search.js")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if h := res.Header; res.StatusCode != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "text/javascript") || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("%d %v", res.StatusCode, h)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is not here")
	}
	file := write(t, "client.mjs", string(searchClient))
	record := `{"id":2,"pageId":2,"url":"/watches/old/diver/","pageUrl":"/watches/old/diver/","anchor":"","hierarchy":["Watches","Diver"],` +
		`"pageCrumbs":["Watches","Diver"],"localCrumbs":[],"title":"Diver","snippet":"","score":1,"meta":{"stars":5,"thumb":"/d.webp"},"facets":{"size":["40"],"tags":["steel","old"]}}`
	counts := `"facets":{"size":{"40":1},"tags":{"old":1,"steel":1}}`
	for call, want := range map[string]string{
		`client.init()`:                          ``,
		`client.search()`:                        `{"total":0,"results":[],"facets":{}}`,
		`client.list({ filters: { size: 40 } })`: `{"total":1,"results":[` + record + `],` + counts + `}`,
		`client.list({ filters: { size: 40 }, groupByPage: true })`: `{"total":1,"results":[{"pageId":2,"url":"/watches/old/diver/","hierarchy":["Watches","Diver"],"score":1,"hits":[` + record + `],"meta":{"stars":5,"thumb":"/d.webp"},"facets":{"size":["40"],"tags":["steel","old"]}}],` + counts + `}`,
		`client.filters()`:                                                                                `{"size":{"40":1},"tags":{"gold":1,"new":1,"old":2,"steel":2}}`,
		`client.search('mo').then(a => a.total)`:                                                          `2`,
		`french.search('mo').then(a => a.results[0].url)`:                                                 `"/fr/montres/"`,
		`client.list({ limit: 2, offset: 7 }).then(a => a.results.length)`:                                `1`,
		`many.list({ limit: 250, offset: 30 }).then(a => [a.total, a.results.length, a.results[249].id])`: `[300,250,279]`,
		`many.list({ limit: 500 }).then(a => a.results.length)`:                                           `300`,
		`changing.list({ limit: 250 }).then(a => [a.total, new Set(a.results.map(r => r.title)).size])`:   `[300,1]`,
		`client.search('x'.repeat(5000)).catch(e => e.message)`:                                           `"search: a request is at most 4000 bytes"`,
		`createSearch({ base: server + '/nowhere' }).filters().catch(e => e.message)`:                     `"search: searches are GET /api/search"`,
	} {
		script := `const [, file, server, large] = process.argv;
			const { createSearch } = await import(file);
			const client = createSearch({ base: server + '/api', language: '' }), french = createSearch({ base: server + '/api/', language: 'fr' });
			const many = createSearch({ base: large + '/api/' }), changing = createSearch({ base: large + '/changing/api/' });
			process.stdout.write(JSON.stringify(await ` + call + `) ?? '');`
		out, err := exec.Command(node, "--input-type=module", "-e", script, "file://"+filepath.ToSlash(file), server.URL, large(t)).CombinedOutput()
		if err != nil || string(out) != want {
			t.Errorf("%s: %v\n%s", call, err, out)
		}
	}
}

// TestHugo builds a small site with Hugo, and compares its own search client with
// ours, in two languages. The words are not among the differences that SPEC.md
// names. Run it with each new version of Hugo:
//
//	HUGO=$(which hugo) go test -v -run TestHugo ./cmd/goardex
func TestHugo(t *testing.T) {
	hugo := os.Getenv("HUGO")
	if hugo == "" {
		t.Skip("HUGO does not say where Hugo is")
	}
	folder := t.TempDir()
	facets := openHelp[strings.Index(openHelp, "\t{{ if in"):strings.Index(openHelp, "\n\nDo so too")]
	for name, text := range map[string]string{
		"hugo.toml": `baseURL = "https://example.com/"
			title = "Shop"
			defaultContentLanguage = "en"
			disableKinds = ["rss"]
			[languages.en]
			locale = "en"
			[languages.fr]
			locale = "fr-CH"
			[taxonomies]
			tag = "tags"
			brand = "brands"
			[languages.fr.permalinks.taxonomy]
			brands = "/marques/"
			[languages.fr.permalinks.term]
			brands = "/marques/:slug/"
			[search]
			enable = true
			facets = ["tags", "brands"]`,
		"layouts/all.html": `<!doctype html><html lang="{{ site.Language.Lang }}"><head>` + facets +
			`<meta name="description" content="{{ .Description }}">{{ with .Params.stars }}<script type="application/json" id="goardex-meta">{{ dict "stars" . | jsonify | safeJS }}</script>{{ end }}</head>
			{{ with site.SearchClient }}<nav data-client="{{ .RelPermalink }}"></nav>{{ end }}<main><h1>{{ .Title }}</h1>{{ .Content }}</main></html>`,
		"layouts/_build/search-meta.html":  `{{ with .Params.stars }}{{ return dict "stars" . }}{{ end }}`,
		"content/_index.en.md":             "---\ntitle: Home\n---\n",
		"content/_index.fr.md":             "---\ntitle: Accueil\n---\n",
		"content/watches/_index.en.md":     "---\ntitle: Collection\n---\nAll that we have.",
		"content/watches/_index.fr.md":     "---\ntitle: Collection\n---\nTout le stock.",
		"content/watches/moon.en.md":       "---\ntitle: Moonwatch\ntags: [steel, Old]\nbrands: [Omega & Co]\nstars: 5\n---\nWorn in space, by several astronauts.",
		"content/watches/moon.fr.md":       "---\ntitle: Montre lunaire\ntags: [steel, Old]\nbrands: [Omega & Co]\nstars: 5\n---\nPortée dans l'espace par des astronautes.",
		"content/watches/diver.en.md":      "---\ntitle: Diver\ndescription: For the deep\ntags: [steel, new]\nbrands: Rolex\n---\nA watch <b>for</b> water.",
		"content/watches/diver.fr.md":      "---\ntitle: Plongeuse\ndescription: Pour l'été\ntags: [steel, new]\nbrands: Rolex\n---\nUne montre d'été, étanche.",
		"content/watches/old/_index.en.md": "---\ntitle: Old ones\n---\n",
		"content/watches/old/_index.fr.md": "---\ntitle: Anciennes\n---\n",
		"content/watches/old/pocket.en.md": "---\ntitle: Pocket watch\ntags: [Old]\n---\nWith a chain.",
		"content/watches/old/pocket.fr.md": "---\ntitle: Montre de poche\ntags: [Old]\n---\nAvec une chaîne.",
	} {
		put(t, folder, name, strings.ReplaceAll(text, "\n\t\t\t", "\n"))
	}
	command := exec.Command(hugo)
	command.Dir = folder
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	public := filepath.Join(folder, "public")
	compare(t, public, "texts", "/", "en", "tags", "steel", "Old", "watch", "wat", "astronauts", "space worn", "deep", "watches", "astronaut", "chaining", "wacth", "astronuat", `"several astronauts"`, `"astronauts several"`)
	compare(t, public, "texts", "/fr/", "fr", "tags", "steel", "Old", "montre", "mont", "l'espace", "etanch", "chaîne", "astronaute", "montrse", "etnache", `"par des astronautes"`)
}

// TestHugoSite does the same with a site that is built already, such as your own,
// but does not compare titles and extracts. Say where the language is, what it is, a
// facet and two of its values, and words:
//
//	HUGO_SITE=public HUGO_SEARCH="/fr/ fr tags one two montre" go test -v -run TestHugoSite ./cmd/goardex
func TestHugoSite(t *testing.T) {
	if os.Getenv("HUGO_SITE") == "" {
		t.Skip("HUGO_SITE does not say where the site is")
	}
	args := strings.Fields(os.Getenv("HUGO_SEARCH"))
	compare(t, os.Getenv("HUGO_SITE"), "", args[0], args[1:]...)
}

// TestHugoSettings builds a site that says nothing to goardex, but has settings for Hugo's own
// search. The index on disk has them too, with the addresses of the live site.
func TestHugoSettings(t *testing.T) {
	hugo := os.Getenv("HUGO")
	if hugo == "" {
		t.Skip("HUGO does not say where Hugo is")
	}
	for _, where := range []string{"_search", "assets/find"} {
		folder := t.TempDir()
		for name, text := range map[string]string{
			"hugo.toml": `baseURL = "https://example.com/shop/"
				defaultContentLanguage = "en"
				defaultContentLanguageInSubdir = true
				[languages.en]
				[languages.fr]
				[permalinks.page]
				posts = "/:year/:slug/"
				[search]
				enable = true
				path = "` + where + `"
				facets = ["params.tags", "params.level"]
				[search.fields]
				title = 10
				content = 1
				[[search.excludes]]
				path = "/secret"`,
			"layouts/all.html":                `<!doctype html><html lang="{{ site.Language.Lang }}">{{ with site.SearchClient }}<nav data-client="{{ .RelPermalink }}"></nav>{{ end }}<main><h1>{{ .Title }}</h1>{{ .Content }}</main></html>`,
			"layouts/_build/search-meta.html": `{{ return dict "words" .WordCount }}`,
			"content/_index.en.md":            "---\ntitle: Home\n---\n",
			"content/_index.fr.md":            "---\ntitle: Accueil\n---\n",
			"content/secret.en.md":            "---\ntitle: Secret watch\n---\nNobody finds it.",
			"content/posts/_index.en.md":      "---\ntitle: Our journal\nlinkTitle: Journal\n---\n",
			"content/posts/first.en.md":       "---\ntitle: First watch\ndate: 2026-05-01\ntags: [ops, Diving]\nlevel: 2\n---\nA collection of straps.",
			"content/posts/second.en.md":      "---\ntitle: Second watch\ndate: 2026-06-01\ntags: ops\n---\nWith a dial.",
			"content/posts/first.fr.md":       "---\ntitle: Première montre\ndate: 2026-05-01\ntags: [ops, Diving]\n---\nDes bracelets.",
		} {
			put(t, folder, name, strings.ReplaceAll(text, "\n\t\t\t\t", "\n"))
		}
		command := exec.Command(hugo)
		command.Dir = folder
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		public := filepath.Join(folder, "public")
		index := filepath.Join(t.TempDir(), "site.goardex")
		expect(t, 0, []string{"build", "-o", index, public}, "7 pages in en, fr", "left out 9 pages that Hugo's search does not have")
		s, err := openSite(index)
		if err != nil {
			t.Fatal(err)
		}
		if w := (weights{Title: 10, Content: 1}); s.weights["en"] != w || s.weights["fr"] != w {
			t.Errorf("the weights are %v", s.weights)
		}
		// The live site is at /shop/, and the search is at /shop/api/.
		mux := http.NewServeMux()
		mux.Handle("/api/", handler(only(s), "", newLog(io.Discard, false, true, false)))
		mux.Handle("/", http.FileServer(http.Dir(public)))
		server := httptest.NewServer(http.StripPrefix("/shop", mux))
		askBoth(t, public, where, server.URL+"/shop", "settings", "/en/", "en", "params.tags", "ops", "Diving", "watch", "straps", "secret", "dial")
		askBoth(t, public, where, server.URL+"/shop", "settings", "/fr/", "fr", "params.tags", "ops", "Diving", "montre", "bracelets")
		server.Close()
	}
}

// compare asks about the part of a site that is at an address.
func compare(t *testing.T, public, texts, at string, args ...string) {
	t.Helper()
	w := &watched{folder: diskFolder(public)}
	if err := w.look(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(w.handler("site", newLog(io.Discard, false, true, false)))
	defer server.Close()
	askBoth(t, public, "_search", server.URL, texts, at, args...)
}

// askBoth runs testdata/hugo.mjs. Hugo's search is in the folder where.
func askBoth(t *testing.T, public, where, server, texts, at string, args ...string) {
	t.Helper()
	clients, err := filepath.Glob(filepath.Join(public, at, where, "client*.js"))
	if err != nil || len(clients) != 1 {
		t.Fatalf("Hugo's client is in %q, %v", clients, err)
	}
	theirs := write(t, "hugo.mjs", read(t, clients[0]))
	ours := write(t, "goardex.mjs", string(searchClient))
	out, err := exec.Command("node", append([]string{"testdata/hugo.mjs", theirs, ours, server, server + at + where + "/", texts, at}, args...)...).CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Error(err)
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// large is a server with 300 pages. At /changing/ it gets a new index after the first request.
func large(t *testing.T) string {
	pages := make([]page, 300)
	for i := range pages {
		pages[i] = page{URL: string(rune('a' + i)), Title: "A", Language: "en"}
	}
	s, err := indexOf(pages)
	if err != nil {
		t.Fatal(err)
	}
	for i := range pages {
		pages[i].Title = "B"
	}
	other, err := indexOf(pages)
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int64
	changes := func() *site { // the second request finds another index, as after SIGHUP
		if asked.Add(1) == 1 {
			return s
		}
		return other
	}
	log := newLog(t.Output(), true, false, false)
	mux := http.NewServeMux()
	mux.Handle("/", handler(only(s), "", log))
	mux.Handle("/changing/", http.StripPrefix("/changing", handler(changes, "", log)))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}
