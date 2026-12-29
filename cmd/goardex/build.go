// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/cmd/internal/command"
	"github.com/jpg/goardex/cmd/internal/lang"
	"github.com/jpg/goardex/internal/letters"
)

// page is a page in the JSON that build reads.
type page struct {
	URL         string                     `json:"url"`
	Title       string                     `json:"title"`
	Description string                     `json:"description"`
	Content     string                     `json:"content"`
	Language    string                     `json:"language"`
	Site        string                     `json:"site"` // see inSites
	Facets      map[string][]string        `json:"facets"`
	Meta        map[string]json.RawMessage `json:"meta"`
	Numbers     map[string]*float64        `json:"numbers"` // only for goarbell, which reads the same files

	place    []string // see placeAll
	unlisted bool     // see noindex

	// These are from Hugo's search settings, see takeSettings.
	listed  bool    // its search has the page
	order   [2]int  // among the pages
	base    string  // what the live site has before the address
	weights weights // all zero if the settings are not there
}

// The fields of an index that build makes. Each facet has a keyword field too,
// whose name starts with facetPrefix.
var (
	language = goardex.Keyword("language")
	card     = goardex.Stored("card")    // the page's result, as JSON
	weighing = goardex.Stored("weights") // if not the usual, the first page has those of each language, as JSON
	home     = goardex.Keyword("site")   // the address of the site that the page is in, if any page says it
)

const facetPrefix = "facets."

// Phrases need the positions of the words.

func title(langs ...goardex.Language) goardex.MultilingualField {
	return goardex.Multilingual("title", langs...).WithPositions()
}

func description(langs ...goardex.Language) goardex.MultilingualField {
	return goardex.Multilingual("description", langs...).WithPositions()
}

func content(langs ...goardex.Language) goardex.MultilingualField {
	return goardex.Multilingual("content", langs...).WithPositions()
}

// address has the words in a page's address. They say what a page is about, and the
// addresses of a site's main pages are short.
func address(langs ...goardex.Language) goardex.MultilingualField {
	return goardex.Multilingual("address", langs...)
}

const buildHelp = `Makes an index from a folder with a finished site, such as the one that Hugo writes:

	hugo && goardex build -o site.goardex public/

It reads the HTML and Markdown files there. Or it reads JSON files that each hold
a list of pages:

	[
	  {
	    "url": "/watches/diver/",
	    "title": "A diver from 1969",
	    "description": "Shown under the title in the results.",
	    "content": "The text of the page, without HTML.",
	    "language": "en",
	    "facets": {"brand": ["Rolex"], "tags": ["diving", "steel"]}
	  }
	]

A page can also have "meta", an object with anything that your search box shows,
such as {"thumb": "/diver.webp"}. In HTML, it is in an element of its own:

	<script type="application/json" id="goardex-meta">{"thumb": "/diver.webp"}</script>

If the site is not at the root of its domain, say where it is, such as -base /shop.
If it has Hugo's own search, there is no need: the address and the settings of that
are used. "goardex help open" has more.

Only url and title are required. Without a description, results show how the
content begins. Facets are what visitors can filter by. The language is English
unless you say, and one index can hold several. If it also holds several versions of
a site, say where the one with the page begins, such as "site": "/v1/". "numbers"
are for goarbell, which reads the same files, and are not used here.

	goardex build -o site.goardex en.json fr.json
`

func build(ctx context.Context, c *command.Command, args []string) error {
	out := c.String("o", "", "the index `file` to write (required)")
	base := c.String("base", "", "the `address` to put before that of each page, such as /shop; without this, what Hugo's search says")
	inputs, err := c.Take(args, 1, math.MaxInt)
	if err != nil {
		return err
	}
	if *out == "" {
		return c.Misused()
	}
	pages, notes, err := readPages(ctx, inputs)
	if err != nil {
		return err
	}
	for _, note := range notes {
		fmt.Fprintln(c.Stderr, note)
	}
	*base = strings.TrimSuffix(*base, "/")
	if c.Given("base") {
		withoutBase(pages)
		for i := range pages {
			pages[i].Site = below(strings.TrimSuffix(pathOf(*base), "/"), pages[i].Site)
		}
	}
	b, err := newBuilder(ctx, pages, *base)
	if err != nil {
		return err
	}
	size, err := command.Save(ctx, b, *out)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s: %s in %s, %s\n", *out, command.Count(len(pages), "page", "pages"), strings.Join(languagesOf(pages), ", "), command.BytesText(size))
	return nil
}

// readPages reads and tidies the pages of all the files.
func readPages(ctx context.Context, files []string) (all []page, notes []string, err error) {
	seen := map[string]bool{}
	for _, file := range files {
		read := readJSON
		if info, err := os.Stat(file); err == nil && info.IsDir() {
			read = func(name string) ([]page, error) {
				pages, more, err := readFolder(until{ctx, diskFolder(name)})
				notes = append(notes, more...)
				return pages, err
			}
		}
		pages, err := read(file)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", file, err)
		}
		for i := range pages {
			p := &pages[i]
			switch {
			case p.URL == "" || p.Title == "":
				return nil, nil, fmt.Errorf("%s: page %d (%q, %q) needs a url and a title", file, i+1, p.URL, p.Title)
			case seen[under("/", p.URL)]:
				return nil, nil, fmt.Errorf("%s: page %d: a page before it is also at %s", file, i+1, p.URL)
			}
			seen[under("/", p.URL)] = true
			if p.Language = lang.Tag(p.Language); p.Language == "" {
				p.Language = "en"
			}
			p.Site = siteAt(p.Site)
			p.Facets = lowerNames(p.Facets)
		}
		all = append(all, pages...)
	}
	if len(all) == 0 {
		return nil, nil, errors.New("there are no pages")
	}
	return all, notes, nil
}

// until is a folder that can be read until ctx ends.
type until struct {
	ctx context.Context
	fs.FS
}

func (u until) Open(name string) (fs.File, error) {
	if err := u.ctx.Err(); err != nil {
		return nil, err
	}
	return u.FS.Open(name)
}

// whole is an address that says which site it is on.
var whole = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*:|//)`)

// under puts a base before an address, unless that says which site it is on.
func under(base, address string) string {
	if base == "" || whole.MatchString(address) {
		return address
	}
	return strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(address, "/")
}

func readJSON(file string) ([]page, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var pages []page
	return pages, command.ReadJSON(data, &pages)
}

// lowerNames puts the names of facets in lower case, as Hugo does, and leaves
// out empty values.
func lowerNames(facets map[string][]string) map[string][]string {
	out := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(facets)) {
		for _, value := range facets[name] {
			if value != "" {
				name := strings.ToLower(name)
				out[name] = append(out[name], value)
			}
		}
	}
	return out
}

func languagesOf(pages []page) []string {
	names := map[string]bool{}
	for _, p := range pages {
		names[p.Language] = true
	}
	return slices.Sorted(maps.Keys(names))
}

// withoutBase forgets where Hugo says that the live site is.
func withoutBase(pages []page) {
	for i := range pages {
		pages[i].base = ""
	}
}

// weightsOf has the weights of each language that has others than the usual. A site for each
// version or role can have its own too, and then the first one counts.
func weightsOf(pages []page) map[string]weights {
	all := map[string]weights{}
	for _, p := range pages {
		if _, ok := all[p.Language]; !ok && p.weights != (weights{}) {
			all[p.Language] = p.weights
		}
	}
	maps.DeleteFunc(all, func(_ string, w weights) bool { return w == usual })
	return all
}

// newBuilder puts base before the address of each page.
func newBuilder(ctx context.Context, pages []page, base string) (*goardex.Builder, error) {
	facets, sites := map[string]bool{}, false
	for _, p := range pages {
		sites = sites || p.Site != ""
		for name := range p.Facets {
			facets[name] = true
		}
	}
	var langs []goardex.Language
	for _, name := range languagesOf(pages) {
		langs = append(langs, lang.Of(name))
	}
	fields := []goardex.Field{title(langs...), description(langs...), content(langs...), address(langs...), language, card}
	if sites {
		fields = append(fields, home)
	}
	others := weightsOf(pages)
	if len(others) > 0 {
		fields = append(fields, weighing)
	}
	for _, name := range slices.Sorted(maps.Keys(facets)) {
		fields = append(fields, goardex.Keyword(facetPrefix+name))
	}
	b, err := goardex.NewBuilder(fields...)
	if err != nil {
		return nil, err
	}
	placeAll(pages)
	for i, p := range pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		base := base + p.base
		snippet := p.Description
		if snippet == "" {
			snippet = p.Content
		}
		// Strings, and what was JSON, always turn into JSON.
		result, _ := json.Marshal(result{URL: under(base, p.URL), Hierarchy: p.place, Title: p.Title, Snippet: beginning(snippet), Meta: p.Meta, Facets: p.Facets})
		l := lang.Of(p.Language)
		values := []goardex.Value{
			title(langs...).Value(l, p.Title),
			description(langs...).Value(l, p.Description),
			content(langs...).Value(l, p.Content),
			address(langs...).Value(l, addressWords(p.URL)),
			language.Value(p.Language),
			card.Value(result),
		}
		if p.Site != "" {
			values = append(values, home.Value(base+p.Site))
		}
		if i == 0 && len(others) > 0 {
			raw, _ := json.Marshal(others) // numbers always turn into JSON
			values = append(values, weighing.Value(raw))
		}
		for name, v := range p.Facets {
			values = append(values, goardex.Keyword(facetPrefix+name).Value(v...))
		}
		if err := b.Add(values...); err != nil {
			return nil, fmt.Errorf("%s: %w", p.URL, err)
		}
	}
	return b, nil
}

// addressWords has the names in an address, without a file's extension.
func addressWords(address string) string {
	name := pathOf(address)
	return strings.Map(func(r rune) rune {
		if letters.IsLetter(r) || unicode.IsNumber(r) || letters.IsMark(r) {
			return r
		}
		return ' '
	}, strings.TrimSuffix(name, path.Ext(name)))
}

// beginning is the first words of a text, up to 160 characters.
func beginning(text string) string {
	const most = 160
	var b strings.Builder
	n := 0
	for word := range strings.FieldsSeq(text) {
		size := utf8.RuneCountInString(word)
		if n > 0 && n+1+size > most || size > most {
			if n < most/2 { // a very long word, or a script without spaces
				if n > 0 {
					b.WriteByte(' ')
					n++
				}
				b.WriteString(firstLetters(word, most-n))
			}
			return b.String() + "…"
		}
		if n > 0 {
			b.WriteByte(' ')
			n++
		}
		b.WriteString(word)
		n += size
	}
	return b.String()
}

// firstLetters is up to n characters of a word that has more. A letter keeps its marks.
func firstLetters(word string, n int) string {
	start := []rune(word[:min(len(word), utf8.UTFMax*(n+1))])
	for n > 0 && letters.IsMark(start[n]) {
		n--
	}
	return string(start[:n])
}
