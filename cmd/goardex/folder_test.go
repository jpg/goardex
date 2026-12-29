// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/cmd/internal/lang"
	"github.com/jpg/goardex/highlight"
)

func TestReadHTML(t *testing.T) {
	for _, c := range []struct{ html, title, description, content, language string }{
		{`<!doctype html><html lang=fr-CH><head><title>Montres | Site</title><meta name="Description" content="Tout sur
			l&#39;heure"></head><body><header><h1>Site</h1></header><nav>Menu</nav><main><h1>Les <em>mon</em>tres</h1>
			<p>Une <b>m</b>ontre<br>suisse &amp; belle<p>Deux</main><footer>Fin</footer>`,
			"Les montres", "Tout sur l'heure", "Une montre suisse & belle Deux", "fr-CH"},
		{`<title>Only a title</title><p>Text`, "Only a title", "", "Text", ""},
		{`<title>A | Site</title><meta property='og:title' content='A'><h1> </h1><p>Text`, "A", "", "Text", ""},
		{`<h1>One</h1>a<h1>Two</h1>b`, "One", "", "a Two b", ""},
		{`<main></main>outside`, "", "", "outside", ""},
		{`<main>a</main>b<main>c</main></main>d`, "", "", "a c", ""},
		{`<aside>x</aside><main><aside>note</aside><header>by me</header>text</main>`, "", "", "note by me text", ""},
		{`a<svg><svg></svg>x</svg>b<svg/>c<div hidden><p>x</div>d<i aria-hidden="true">x</i>e<p hidden>f`, "", "", "a b c de", ""},
		// The end of what is hidden can be left out.
		{`<p hidden>x <b>x</b><p>a<p aria-hidden=true>x<div>b</div><div><p hidden>x</div>c<p HIDDEN>x<hr>d`, "", "", "a b c d", ""},
		{`<ul><li hidden>x<ul><li>x</ul>x<li>a<li hidden>x</ul>b<dl><dt hidden>x<dd>c<dd hidden>x<dt>d</dl>`, "", "", "a b c d", ""},
		{`<table><thead hidden><tr><th>x<tbody><tr hidden><td>x<table><tr><td>x</table>x<tr><td hidden>x<td>a<th hidden>x</table>b`, "", "", "a b", ""},
		{`<table><tr><td hidden>x</div></span>x</td><td>a</td></tr></tr></table><div hidden><table><td>x</div>x</table>x</div>b`, "", "", "a b", ""},
		{`<h1 hidden>x</h1><h1>Seen</h1><main hidden>x<h1>x</h1></main><main>a<p hidden>x</main>b`, "Seen", "", "a", ""},
		{`<body hidden><p>a<p hidden=until-found>b<input type=hidden value=x>c<div data-hidden>d</div>`, "", "", "a b c d", ""},
		// Tags in a title are part of it, and one in a picture is not the page's.
		{`<title>The <main> &amp; <b> elements</title>a<svg><title>x</title><title/></svg>b<title>x</title>`, "The <main> & <b> elements", "", "a b", ""},
		// The heading before the main element is the last choice, but not if that is empty.
		{`<h1>Site</h1><title>A</title><main>a</main>`, "A", "", "a", ""},
		{`<h1>One</h1><main>a</main><main>b</main>`, "One", "", "a b", ""},
		{`<h1>One</h1><title>x</title><main> </main>a`, "One", "", "a", ""},
		{`<main><h1>Only</h1></main><section>outside</section>`, "Only", "", "", ""},
		{`<title>Status</title><meta http-equiv="refresh" content=" 300 ">up`, "Status", "", "up", ""},
		{`a<script>if (a < b) "</div>"</script>b<STYLE>x</style >c<!-- <p>x -->d<?php x ?>`, "", "", "abcd", ""},
		{`1 < 2 <3 </> <a title="a > b" href=x>y</a>`, "", "", "1 < 2 <3 y", ""},
		{`a<`, "", "", "a<", ""},
		{`a<script>never ends`, "", "", "a", ""},
		{`a<div class="never ends`, "", "", "a", ""},
		{`a<div`, "", "", "a", ""},
		{"a\xffb", "", "", "ab", ""},
	} {
		p, ok := readHTML(c.html)
		if !ok || p.Title != c.title || p.Description != c.description || p.Content != c.content || p.Language != c.language {
			t.Errorf("%s\ngives %+v", c.html, p)
		}
	}
	for _, to := range []string{"0; url=/new/", "0;/new/", "5 URL='/new/'"} {
		if _, ok := readHTML(`<title>x</title><meta http-equiv="Refresh" content="` + to + `"><p>gone`); ok {
			t.Errorf("reads a page that sends its visitors elsewhere, with %s", to)
		}
	}
	if _, ok := readHTML(`<meta name="goardex" content="none"><title>x</title>`); ok {
		t.Error("reads a page that asks to be left out")
	}
	for range tags("<p>a") {
		break
	}
	for range tags("a<p>") {
		break
	}
	for range tags("<1") {
		break
	}
}

func TestReadMarkdown(t *testing.T) {
	for _, c := range []struct{ text, title, description, content string }{
		{"---\ntitle: \"A 'title'\"\ndescription: 'About'\ntags:\n  - x\ndraft: false\n---\n# Heading\n\ntext", "A 'title'", "About", "Heading text"},
		{"+++\r\ntitle = 'A'\r\n+++\r\ntext", "A", "", "text"},
		{"---\nnever ends", "", "", "never ends"},
		{"---\ntitle: \"The \\\"C#\\\" \\d\" # new\ndescription: 'It''s #1' #x\n---\n", `The \"C#\" \d`, "It's #1", ""},
		{"---\ntitle: C# for \"all\" # new\ndescription: >-\n  One\n\n  two: 2\nother: |\n  title: x\n---\n", `C# for "all"`, "One two: 2", ""},
		{"+++\ntitle = \"A \\\"b\\\"\"\n[[resources]]\ntitle = 'x'\ndraft = true\n+++\n", `A "b"`, "", ""},
		// Code is as it is written, and has no headings.
		{"```sh\n# Install\nx --all <demo> | tee _a_ [b](c)\n~~~\n````\n# Read [our `<a>` *guide*](https://example.com/) &amp; __notes__\n", "Read our <a> guide & notes", "", "# Install x --all <demo> | tee _a_ [b](c) ~~~"},
		{"- ~~~\n  `` a`b ``\n  ~~~~\nUse ``x `y` *z*`` or `<b>`, not ` this\n\n# Or ` that\n", "Or that", "", "`` a`b `` Use x `y` *z* or <b>, not this"},
		{"One\n===\n\n| a | b |\n|---|:-:|\n| 2*3 | **c**, __d__ |\n\n***\nend", "", "", "One a b 2 3 c, d end"},
		{"Before\n\n# The *title* #\n\n> A [link](https://example.com \"x\"), ![a picture](a.png) and `code`.\n\n- **one**\n- snake_case\n" +
			"```go\nfmt.Println()\n```\n{{< ref \"x\" >}} <b>bold</b> &amp; 1 < 2 <!-- no -->\n\n| a | b |",
			"The title", "", "Before A link, a picture and code. one snake_case fmt.Println() bold & 1 < 2 a b"},
	} {
		p, ok := readMarkdown(c.text)
		if !ok || p.Title != c.title || p.Description != c.description || p.Content != c.content {
			t.Errorf("%s\ngives %+v", c.text, p)
		}
	}
	for _, top := range []string{"---\ndraft: true\n---\n", "---\ndraft: True # until May\n---\n", "---\ndraft: \"true\"\n---\n", "+++\ndraft = true # until May\n+++\n"} {
		if _, ok := readMarkdown(top + "x"); ok {
			t.Errorf("reads a draft: %q", top)
		}
	}
	if p, _ := readMarkdown("---\nlang: pt_BR\n---\nx"); p.Language != "pt_BR" {
		t.Errorf("%+v", p)
	}
}

// failing is a folder in which some names cannot be used.
type failing struct {
	fstest.MapFS
	open, info string
	err        error
}

func (f failing) Open(name string) (fs.File, error) {
	if name == f.open {
		return nil, f.err
	}
	return f.MapFS.Open(name)
}

func (f failing) ReadFile(name string) ([]byte, error) {
	if name == f.open {
		return nil, f.err
	}
	return f.MapFS.ReadFile(name)
}

func (f failing) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.open {
		return nil, f.err
	}
	entries, err := f.MapFS.ReadDir(name)
	for i, e := range entries {
		if e.Name() == f.info {
			entries[i] = badInfo{e, f.err}
		}
	}
	return entries, err
}

type badInfo struct {
	fs.DirEntry
	err error
}

func (b badInfo) Info() (fs.FileInfo, error) { return nil, b.err }

func file(text string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(text)} }

func TestReadFolder(t *testing.T) {
	files := fstest.MapFS{
		"index.html": file("\ufeff<h1>Home</h1>"), "a/index.html": file("<html lang=de><h1>Ä"), "a b.HTM": file("text"),
		"notes/x.md": file("# X"), "404.html": file("x"), "fr/404.html": file("x"), "blog/page/2/index.html": file("x"), "page/one/index.html": file("<h1>One"),
		"guide/index.html": file("text"), "notes/_index.md": file("text"), "sub/x/index.htm": file("text"),
		"empty.html": file("<nav>x</nav>"), "a.css": file("x"), ".git/x.html": file("x"), ".hidden.html": file("x"), "node_modules/x.md": file("x"),
	}
	pages, _, err := readFolder(files)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range pages {
		got = append(got, p.URL+" "+p.Title+" "+p.Language)
	}
	want := "/a/ Ä de, /a%20b.HTM a b en, /guide/ guide en, / Home en, /notes/_index.md notes en, /notes/x.md X en, /page/one/ One en, /sub/x/index.htm x en"
	if strings.Join(got, ", ") != want {
		t.Errorf("got %s", strings.Join(got, ", "))
	}

	if _, _, err := readFolder(fstest.MapFS{"a.txt": file("x")}); err == nil || !strings.Contains(err.Error(), "there are no HTML or Markdown pages") {
		t.Error(err)
	}
	bad := errors.New("bad")
	for _, f := range []failing{{open: "."}, {open: "index.html"}, {info: "x.md"}} {
		f.MapFS, f.err = files, bad
		if _, _, err := readFolder(f); !errors.Is(err, bad) {
			t.Errorf("%+v", err)
		}
		if f.err = fs.ErrNotExist; f.open != "." { // it went just now
			if pages, _, err := readFolder(f); err != nil || len(pages) != 7 {
				t.Errorf("%d pages, %v", len(pages), err)
			}
		}
	}
}

func TestUnlisted(t *testing.T) {
	hidden := `<meta name="ROBOTS" content="NoIndex, nofollow"><h1>x`
	folder := fstest.MapFS{
		"a/index.html": file(`<meta name="robots" content="index, follow"><h1>A`), "a/_print/index.html": file(hidden), "b.html": file(hidden),
		"a/index.md": file("# A"), "a.md": file("# A"), "b.html.md": file("# B"), "b.md": file("# B"), "c.md": file("# C"),
		"d.HTML": file(hidden), "d.md": file("# D"), "e/index.htm": file(hidden), "e.md": file("# E"),
	}
	check := func(want string) {
		t.Helper()
		pages, _, err := readFolder(folder)
		var got []string
		for _, p := range pages {
			got = append(got, p.URL)
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Error(got, err)
		}
	}
	check("/a/ /c.md")
	folder["a/index.html"] = file(hidden)
	delete(folder, "c.md")
	check("/a/_print/ /a/ /b.html /d.HTML /e/index.htm") // a site that is being tried out
}

// What is kept of a page must not keep all of it in memory.
func TestPagesAreSmall(t *testing.T) {
	folder := fstest.MapFS{}
	for i := range 64 {
		folder[fmt.Sprint(i, ".html")] = file("")
	}
	big := `<html lang=en><meta name="description" content="x"><meta name="goardex:brand" content="Omega"><h1>x</h1><!--` + strings.Repeat("x", 1<<20) + "-->"
	heap := func() int64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	pages, _, err := readFolder(same{folder, big})
	if used := heap() - before; err != nil || len(pages) != 64 || used > 8<<20 {
		t.Errorf("%d pages keep %d bytes, %v", len(pages), used, err)
	}
	runtime.KeepAlive(pages)
}

// same is a folder in which every file has the same text, read anew each time.
type same struct {
	fstest.MapFS
	text string
}

func (s same) ReadFile(string) ([]byte, error) { return []byte(s.text), nil }

// The folder is as Hugo writes one for https://example.com/shop/.
func TestTaxonomies(t *testing.T) {
	list := func(folder string, items ...string) *fstest.MapFile {
		text := `<?xml version="1.0"?><rss xmlns:atom="http://www.w3.org/2005/Atom"><channel><title>x on Site</title>
			<link>https://example.com/shop` + folder + `</link><atom:link href="https://example.com/shop` + folder + `index.xml"/>`
		for i := 0; i < len(items); i += 2 {
			text += "<item><title>" + items[i+1] + "</title><link>https://example.com/shop" + items[i] + "</link></item>"
		}
		return file(text + "</channel></rss>")
	}
	folder := fstest.MapFS{
		"index.html": file("<h1>Home"), "index.xml": list("/", "/w/1/", "One", "/tags/steel/", "Steel"),
		"w/index.html": file("<h1>Watches"), "w/index.xml": list("/w/", "/w/1/", "One", "/w/été/", "Two", "/w/old/", "Old"),
		"w/old/index.html": file("<h1>Old"), "w/old/index.xml": list("/w/old/", "/w/old/3/", "Three"), // a section in a section
		"w/old/3/index.html":        file("<h1>Three"),
		"w/1/index.html":            file("<h1>One"),
		"w/été/index.html":          file("<h1>Two"),
		"tags/index.html":           file("<h1>Tags"),
		"tags/index.xml":            list("/tags/", "/tags/steel/", "Steel", "/tags/dive-watch/", "Dive &amp; watch", "/tags/gone/", "Gone", "/tags/", "itself"),
		"tags/steel/index.html":     file("<h1>Steel"),
		"tags/steel/index.xml":      list("/tags/steel/", "/w/1/", "One", "/w/%C3%A9t%C3%A9/", "Two", "/w/gone/", "Gone"),
		"tags/dive-watch/index.xml": list("/tags/dive-watch/", "/w/1/", "One"),
		"bad/index.xml":             file("<rss><chan"),
		"elsewhere/index.xml":       list("/other/", "/w/1/", "One"),
		"strange/index.xml":         file("<rss><channel><link>http://[</link></channel></rss>"),
	}
	check := func(one, two string) {
		t.Helper()
		pages, _, err := readFolder(folder)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, p := range pages {
			got[p.Title] = fmt.Sprint(p.Facets)
		}
		want := map[string]string{"Home": "map[]", "Watches": "map[]", "Old": "map[]", "Three": "map[]", "One": one, "Two": two}
		if !maps.Equal(got, want) {
			t.Errorf("got %v", got)
		}
	}
	check("map[tags:[Steel Dive & watch]]", "map[tags:[Steel]]")
	folder["w/1/index.html"] = file(`<meta name="Goardex:Tags" content="steel"><meta name="goardex:brand" content=" Omega &amp;  Co ">
		<meta name="goardex:brand" content="Omega & Co"><meta name="goardex:brand" content=""><meta name="goardex:" content="x"><h1>One`)
	check("map[brand:[Omega & Co] tags:[steel]]", "map[]") // what pages say goes before the feeds
	folder["w/1/index.html"] = file("<h1>One")
	delete(folder, "tags/index.xml") // then only values that have a page
	check("map[tags:[Steel]]", "map[tags:[Steel]]")
}

func joined(list []highlight.Piece) string {
	var b strings.Builder
	for _, p := range list {
		if p.Match {
			b.WriteString("[" + p.Text + "]")
		} else {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func TestExtract(t *testing.T) {
	far := strings.Repeat("filler ", 60)
	for _, c := range []struct {
		language, title, content, snippet, words, heading, extract string
		misspelt                                                   mistakes
	}{
		{"en", "A dive", "Diving in water. Dive!", "", "dive", "A [dive]", "[Diving] in water. [Dive]!", nil},
		{"en", "A dive", "Diving in water.", "", "div", "A [dive]", "[Diving] in water.", nil},
		{"en", "Dive", "Water", "About water", "dive", "[Dive]", "About water", nil},
		{"en", "x", "nothing", "s", "", "x", "s", nil},
		{"en", "x", far + "one two. " + far, "", "two one", "x", "… " + strings.Repeat("filler ", 5) + "[one] [two]. " + strings.TrimSuffix(strings.Repeat("filler ", 22), " ") + " …", nil},
		{"en", "x", "one " + far + "Yes. Now one two " + far, "", "one two", "x", "… Now [one] [two] " + strings.TrimSuffix(strings.Repeat("filler ", 27), " ") + " …", nil},
		{"fr", "L'engagement", "Des engagements", "", "engagem", "[L'engagement]", "Des [engagements]", nil},
		{"en", "Date", "A watch. Watches!", "", "wacth dats", "[Date]", "A [watch]. [Watches]!", mistakes{{"en", "wacth"}: 1, {"en", "dats"}: 1}},
		{"en", "Date", "A watch", "s", "wacth", "Date", "s", mistakes{{"fr", "wacth"}: 1}},
		{"en", "Date", "Kubernetes", "", "kuberen", "Date", "[Kubernetes]", mistakes{{"en", "kuberen"}: 1}},
		// The snippet is only the beginning of the description.
		{"en", "x", "nothing", far + "one. " + far, "one", "x", "… " + strings.Repeat("filler ", 5) + "[one]. " + strings.TrimSuffix(strings.Repeat("filler ", 23), " ") + " …", nil},
	} {
		r := result{Snippet: beginning(c.snippet)}
		s := &site{languages: []goardex.Language{lang.Asking(lang.Of(c.language))}}
		s.extract(&r, page{Language: c.language, Title: c.title, Content: c.content, Description: c.snippet}, highlight.New(s.query(question{words: c.words}, s.languages, c.misspelt)))
		if h, e := joined(r.Heading), joined(r.Extract); h != c.heading || e != c.extract {
			t.Errorf("%q in %.40q:\n%s\n%s\nwant\n%s", c.words, c.content, h, e, c.extract)
		}
	}
}

func put(t *testing.T, folder, name, text string) {
	t.Helper()
	path := filepath.Join(folder, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
}

func TestOpen(t *testing.T) {
	opened := make(chan string, 1)
	oldBrowser, oldEvery := openBrowser, lookEvery
	openBrowser, lookEvery = func(address string) { opened <- address }, 5*time.Millisecond
	defer func() { openBrowser, lookEvery = oldBrowser, oldEvery }()

	folder := filepath.Join(t.TempDir(), "public")
	put(t, folder, "index.html", "<h1>Home</h1>")
	put(t, folder, "a/index.html", "<h1>A watch</h1>")
	put(t, folder, "a/style.css", "p {}")
	put(t, folder, "x/y.md", "# Y")
	put(t, folder, ".secret/x.txt", "x")

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	terminal, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	var log output
	code := make(chan int, 1)
	go func() { code <- program.Run(ctx, []string{folder, "-port", "0"}, terminal, &log) }()
	address := <-opened
	get := func(path string) (int, string, http.Header) {
		t.Helper()
		r, err := http.Get(address + path)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var b bytes.Buffer
		if _, err := b.ReadFrom(r.Body); err != nil {
			t.Fatal(err)
		}
		return r.StatusCode, b.String(), r.Header
	}
	for path, want := range map[string]string{
		"":                       "<title>goardex</title>",
		"api/folder":             `{"name":"public","pages":3,"version":1}`,
		"api/search?query=watc":  `"heading":[{"text":"A "},{"text":"watch","match":true}]`,
		"index.html":             "<h1>Home</h1>",
		"a":                      "<h1>A watch</h1>", // after a redirect
		"a/":                     "<h1>A watch</h1>",
		"x/y.md":                 "# Y",
		"a/style.css":            "p {}",
		"x/":                     "404 page not found",
		".secret/x.txt":          "404 page not found",
		"a/%2e%2e/.secret/x.txt": "404 page not found",
	} {
		status, body, _ := get(path)
		if !strings.Contains(body, want) || (status == 404) != strings.HasPrefix(want, "404") {
			t.Errorf("%q: %d %s", path, status, body)
		}
	}
	if _, _, h := get("api/search?query=watch"); !strings.HasPrefix(h.Get("Server-Timing"), "search;dur=") {
		t.Errorf("%v", h)
	}
	if _, _, h := get("x/y.md"); h.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("%v", h)
	}

	wait := func(text string) {
		t.Helper()
		for start := time.Now(); !strings.Contains(log.String(), text); time.Sleep(time.Millisecond) {
			if time.Since(start) > 10*time.Second {
				t.Fatalf("the log does not say %q: %s", text, log.String())
			}
		}
	}
	time.Sleep(20 * lookEvery) // it looks, and nothing has changed
	put(t, folder, "new.html", "<h1>New</h1>")
	wait("now 4 pages in en")
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	wait("kept the old index: ")
	time.Sleep(20 * lookEvery) // it says so once, not each time that it looks
	put(t, folder, "again.html", "<h1>Again</h1>")
	wait("now 1 page in en")
	if n := strings.Count(log.String(), "\n"); n > 8 { // deleting takes a few steps
		t.Errorf("%d lines:\n%s", n, log.String())
	}
	stop()
	if c := <-code; c != 0 {
		t.Errorf("exit code %d", c)
	}
}

// If a page cannot be read, goardex tries again, though nothing in the folder has changed.
func TestLookAgain(t *testing.T) {
	folder := fstest.MapFS{"a.html": file("<h1>A")}
	w := &watched{folder: folder}
	if err := w.look(); err != nil {
		t.Fatal(err)
	}
	folder["b.html"] = file("<h1>B")
	bad := errors.New("bad")
	for range 2 {
		w.folder = failing{MapFS: folder, open: "b.html", err: bad}
		if err := w.look(); !errors.Is(err, bad) || w.live.Load().ix.Len() != 1 || w.version.Load() != 1 {
			t.Errorf("%v, %d pages", err, w.live.Load().ix.Len())
		}
	}
	w.folder = folder
	for range 2 {
		if err := w.look(); err != nil || w.live.Load().ix.Len() != 2 || w.version.Load() != 2 {
			t.Errorf("%v, %d pages, version %d", err, w.live.Load().ix.Len(), w.version.Load())
		}
	}
}

// TestBrowsers uses the search page in the engines of Chrome, Firefox and Safari.
// It needs Node, and Playwright with its browsers:
//
//	npm install --prefix /tmp/browsers playwright && npx --prefix /tmp/browsers playwright install
//	PLAYWRIGHT=/tmp/browsers/node_modules/playwright go test -run TestBrowsers ./cmd/goardex
func TestBrowsers(t *testing.T) {
	playwright := os.Getenv("PLAYWRIGHT")
	if playwright == "" {
		t.Skip("PLAYWRIGHT does not say where Playwright is")
	}
	for _, engine := range []string{"chromium", "firefox", "webkit"} {
		t.Run(engine, func(t *testing.T) {
			folder := filepath.Join(t.TempDir(), "shop")
			put(t, folder, "diver/index.html", `<meta name="goardex:brand" content="Rolex"><meta name="goardex:tags" content="steel"><h1>Diver</h1>A watch for diving`)
			put(t, folder, "moon/index.html", `<meta name="goardex:brand" content="Rolex"><h1>Moon</h1>A watch`)
			put(t, folder, "été/index.html", `<meta name="goardex:brand" content="Omega"><meta name="goardex:tags" content="steel"><meta name="goardex:tags" content='a: &lt;b> &amp; "c"'><h1>Été</h1>A watch`)
			put(t, folder, "code.html", "<h1>&lt;img src=x onerror=alert(1)></h1>A script")
			w := &watched{folder: diskFolder(folder)}
			if err := w.look(); err != nil {
				t.Fatal(err)
			}
			log := newLog(t.Output(), false, true, false)
			server := httptest.NewServer(w.handler("shop", log))
			defer server.Close()
			ctx, stop := context.WithCancel(t.Context())
			looked := make(chan struct{})
			go func() { w.keepLooking(ctx, log); close(looked) }()
			defer func() { stop(); <-looked }()
			out, err := exec.Command("node", "testdata/browser.mjs", playwright, engine, server.URL, folder).CombinedOutput()
			if err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}

func TestOpenRefuses(t *testing.T) {
	expect(t, 1, []string{"open", "nowhere"}, "nowhere")
	expect(t, 1, []string{t.TempDir()}, "there are no HTML or Markdown pages to find in this folder")
	folder := t.TempDir()
	put(t, folder, "a.html", "<h1>A")
	taken := httptest.NewServer(nil)
	defer taken.Close()
	port := taken.URL[strings.LastIndex(taken.URL, ":")+1:]
	expect(t, 1, []string{folder, "-port", port}, "goardex: listen")

	// Any free port will do if the usual one is taken.
	old := usualPort
	defer func() { usualPort = old }()
	var number uint
	if _, err := fmt.Sscan(port, &number); err != nil {
		t.Fatal(err)
	}
	usualPort = number
	ctx, stop := context.WithCancel(t.Context())
	stop()
	var stdout bytes.Buffer
	if code := program.Run(ctx, []string{folder, "-no-browser"}, &stdout, &stdout); code != 0 || !strings.Contains(stdout.String(), "1 page, ready in") ||
		strings.Contains(stdout.String(), ":"+port) {
		t.Errorf("%d %s", code, stdout.String())
	}

	long := []page{{URL: "/", Title: "x", Language: strings.Repeat("x", 300)}}
	if _, err := indexOf(long); err == nil {
		t.Error("a language with too long a name")
	}
	put(t, folder, "a.html", "<html lang="+strings.Repeat("x", 300)+"><h1>A")
	expect(t, 1, []string{folder}, "a name is 1 to 255 bytes")

	h := onlyHere(http.NotFoundHandler())
	for host, want := range map[string]int{"localhost:80": 404, "localhost": 404, "127.0.0.1:8080": 404, "[::1]:80": 404, "example.com": 403, "10.0.0.1:80": 403} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		if h.ServeHTTP(w, r); w.Code != want {
			t.Errorf("%s: %d", host, w.Code)
		}
	}
}

func TestBuildFolder(t *testing.T) {
	folder := t.TempDir()
	put(t, folder, "a/index.html", "<h1>A diver</h1><p>Watch")
	out := filepath.Join(t.TempDir(), "site.goardex")
	expect(t, 0, []string{"build", "-o", out, folder}, "1 page in en")
	expect(t, 0, []string{"search", out, "watch"}, "1. A diver\n   /a/\n   Watch")
}

func TestBrowserCommand(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	openBrowser("http://localhost/") // there is no program for it, which does not matter
	for system, want := range map[string]string{"darwin": "open", "windows": "rundll32", "linux": "xdg-open", "freebsd": "xdg-open"} {
		if got := browserCommand(system, "x"); got[0] != want || got[len(got)-1] != "x" {
			t.Errorf("%s: %q", system, got)
		}
	}
}
