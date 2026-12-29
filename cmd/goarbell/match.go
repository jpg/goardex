// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/cmd/internal/command"
	"github.com/jpg/goardex/cmd/internal/lang"
	"github.com/jpg/goardex/goarbell"
)

// page is a page in the JSON that goardex build reads. No wish can ask about meta and site.
type page struct {
	URL         string                     `json:"url"`
	Title       string                     `json:"title"`
	Description string                     `json:"description"`
	Content     string                     `json:"content"`
	Language    string                     `json:"language"`
	Facets      map[string][]string        `json:"facets"`
	Numbers     map[string]*float64        `json:"numbers"` // null is as good as nothing
	Meta        map[string]json.RawMessage `json:"meta"`
	Site        string                     `json:"site"`
}

// answer says who wants a page.
type answer struct {
	URL     string   `json:"url,omitempty"`
	Total   int      `json:"total"`
	Results []result `json:"results"`
}

type result struct {
	ID  uint32 `json:"id"` // until the index is built again
	Key string `json:"key"`
}

// everyone is a limit that leaves nobody out.
const everyone = math.MaxInt

// book is an open index that build made.
type book struct {
	ix     *goarbell.Index
	size   int // in bytes
	fields []goarbell.FieldInfo
}

func readIndex(path string) (*goarbell.Index, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	ix, err := goarbell.Open(data)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", path, err)
	}
	return ix, len(data), nil
}

func openBook(path string) (*book, error) {
	ix, size, err := readIndex(path)
	if err != nil {
		return nil, err
	}
	b := &book{ix, size, ix.Fields()}
	for _, f := range b.fields {
		field := fieldOf(f.Name)
		if field == nil || !ix.Has(language) {
			return nil, fmt.Errorf("%s: goarbell build did not make this index", path)
		}
		err := ix.Check(field)
		if errors.Is(err, goardex.ErrAnalyzer) {
			err = fmt.Errorf("another version of goarbell made it, so build it again: %w", err)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return b, nil
}

// values returns what a page has in the fields that somebody asks about.
func (b *book) values(p page) ([]goardex.Value, error) {
	tag := lang.Tag(p.Language)
	if tag == "" {
		tag = "en"
	}
	facets, lower := map[string][]string{}, map[string][]string{}
	for name, values := range p.Facets {
		name = strings.ToLower(name)
		for _, v := range values {
			facets[name] = append(facets[name], v)
			lower[name] = append(lower[name], strings.ToLower(v))
		}
	}
	numbers, err := smallNames(p.Numbers)
	if err != nil {
		return nil, err
	}
	wording := wordingOf(tag)
	out := []goardex.Value{language.Value(languagesOfPage(tag)...)}
	for _, f := range b.fields {
		prefix, name, _ := strings.Cut(f.Name, ".")
		switch prefix += "."; {
		case prefix == textPrefix && name == wording:
			out = append(out, textField(prefix, name, false).Value(p.Title, p.Description, p.Content))
		case prefix == titlePrefix && name == wording:
			out = append(out, textField(prefix, name, false).Value(p.Title))
		case prefix == facetPrefix && facets[name] != nil:
			out = append(out, goardex.Keyword(f.Name).Value(facets[name]...))
		case prefix == lowerPrefix && lower[name] != nil:
			out = append(out, goardex.Keyword(f.Name).Value(lower[name]...))
		case prefix == numberPrefix && numbers[name] != nil:
			out = append(out, goardex.Float64(f.Name).Value(*numbers[name]))
		}
	}
	return out, nil
}

// match says who wants a page. If only is not nil, nobody else counts.
func (b *book) match(p page, only *goaring.Bitmap, offset, limit int) (*answer, error) {
	values, err := b.values(p)
	if err != nil {
		return nil, err
	}
	found, err := b.ix.Match(nil, values...)
	if err != nil {
		return nil, err
	}
	if only != nil {
		goaring.And(found, found, only)
	}
	a := &answer{URL: p.URL, Total: int(found.Count()), Results: []result{}}
	at := found.Cursor()
	if first, ok := found.Select(uint64(offset)); ok {
		at.Seek(first)
		for id, ok := at.Next(); ok && len(a.Results) < limit; id, ok = at.Next() {
			key, _ := b.ix.Key(id) // Match gives only wishes that there are
			a.Results = append(a.Results, result{id, key})
		}
	}
	return a, nil
}

const matchHelp = `Lists who wants each of the pages in JSON files, the same files that goardex build
reads:

	[
	  {
	    "url": "/watches/diver/",
	    "title": "A diver from 1969",
	    "content": "The text of the page, without HTML.",
	    "facets": {"brand": ["Rolex"], "tags": ["diving", "steel"]},
	    "numbers": {"year": 1969}
	  }
	]

goardex does not use the numbers. They are what the ranges of a wish are about.

	goarbell match wishes.goarbell new.json

To see why somebody does or does not want a page:

	goarbell match wishes.goarbell new.json -key ann -explain
`

func match(_ context.Context, c *command.Command, args []string) error {
	limit := c.Int("limit", 10, "show at most this `many` wishes for each page; with -json, all unless you say")
	offset := c.Int("offset", 0, "leave out this `many` of the first wishes")
	key := c.String("key", "", "look only at the wish with this `key`")
	why := c.Bool("explain", false, "show what each wish asks for, and whether the page has it")
	asJSON := c.Bool("json", false, "print the answer that serve would give, on a line for each page")
	args, err := c.Take(args, 2, math.MaxInt)
	if err != nil {
		return err
	}
	if *limit < 0 || *offset < 0 {
		return c.Refuse("-limit and -offset cannot be negative")
	}
	if *asJSON && *why {
		return c.Refuse("-json does not show what a wish asks for, so leave out -explain")
	}
	if *asJSON && !c.Given("limit") {
		*limit = everyone
	}
	b, err := openBook(args[0])
	if err != nil {
		return err
	}
	var only *goaring.Bitmap
	if c.Given("key") {
		id, err := b.ix.Lookup(*key)
		if err != nil {
			return fmt.Errorf("%q: %w", *key, err)
		}
		only = goaring.Of(id)
	}
	shown := 0
	for _, file := range args[1:] {
		pages, err := readJSON[[]page](file)
		if err != nil {
			return err
		}
		for i, p := range pages {
			if p.URL == "" || p.Title == "" {
				return fmt.Errorf("%s: page %d (%q, %q) needs a url and a title", file, i+1, p.URL, p.Title)
			}
			if err := b.print(c.Stdout, p, only, printing{*offset, *limit, *why, *asJSON, shown > 0}); err != nil {
				return fmt.Errorf("%s: page %d: %w", file, i+1, err)
			}
			shown++
		}
	}
	return nil
}

// printing says what match prints for a page.
type printing struct {
	offset, limit int
	why, asJSON   bool
	another       bool // whether another page came before
}

// print says who wants a page.
func (b *book) print(w io.Writer, p page, only *goaring.Bitmap, how printing) error {
	a, err := b.match(p, only, how.offset, how.limit)
	if err != nil {
		return err
	}
	if how.asJSON {
		return command.WriteJSON(w, a)
	}
	if how.another {
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "%s\n%s\n%s\n", p.Title, p.URL, wishesText(a.Total))
	if only != nil && how.why && a.Total == 0 { // say why not
		id, _ := only.Min()
		key, _ := b.ix.Key(id) // Lookup found it
		a.Results = []result{{id, key}}
	}
	for _, r := range a.Results {
		fmt.Fprintf(w, "  %s\n", r.Key)
		if how.why {
			values, _ := b.values(p) // match has checked it all
			e, _ := b.ix.Explain(r.ID, values...)
			explain(w, *e)
		}
	}
	if more := a.Total - how.offset - len(a.Results); more > 0 && len(a.Results) > 0 {
		fmt.Fprintf(w, "  and %s more\n", command.Number(more))
	}
	return nil
}

// explain prints what a wish asks for.
func explain(w io.Writer, e goarbell.Explanation) {
	parts := e.Parts
	if e.Name != "all of" {
		parts = []goarbell.Explanation{e}
	}
	for _, p := range parts {
		either := p.Parts
		if len(either) == 0 {
			either = []goarbell.Explanation{p}
		}
		// Without a language, a wish asks for its words in each, or that the page has none in
		// that language. Those of other languages are beside the point.
		elsewhere := func(p goarbell.Explanation) bool {
			return strings.HasPrefix(p.Name, "not: "+textPrefix) && strings.HasSuffix(p.Name, " has a value")
		}
		if slices.ContainsFunc(either, func(p goarbell.Explanation) bool { return elsewhere(p) && p.Match }) {
			continue
		}
		var names []string
		for _, p := range either {
			if !elsewhere(p) {
				names = append(names, p.Name)
			}
		}
		met := "yes"
		if !p.Match {
			met = "no "
		}
		if len(names) == 0 {
			names = []string{"its query has words in this language"}
		}
		fmt.Fprintf(w, "    %s  %s\n", met, strings.Join(names, ", or "))
	}
}
