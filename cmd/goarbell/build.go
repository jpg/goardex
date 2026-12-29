// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/cmd/internal/command"
	"github.com/jpg/goardex/cmd/internal/lang"
	"github.com/jpg/goardex/goarbell"
)

// wish is a wish in the JSON that build reads.
type wish struct {
	Key      string          `json:"key"`
	Query    string          `json:"query"`
	Language string          `json:"language"`
	Filter   []string        `json:"filter"`
	Without  []string        `json:"without"`
	Ranges   map[string]span `json:"ranges"`
}

type span struct {
	From *float64 `json:"from"`
	To   *float64 `json:"to"`
}

// The fields of an index that build makes. A page has its words in one of the text fields, by
// its language, and its title in another if a wish asks for words there. Each facet that
// somebody asks about has a keyword field, and each number a number field. Their names start
// with these.
const (
	textPrefix   = "text." // the title, description and content of a page
	titlePrefix  = "title."
	facetPrefix  = "facets."
	lowerPrefix  = "lower." // the values of a facet in small letters, for queries
	numberPrefix = "numbers."
)

var language = goardex.Keyword("language")

// fieldOf returns the field that has this name in the indexes of build, or nil if none does.
func fieldOf(name string) goardex.Field {
	if name == language.Name() {
		return language
	}
	prefix, rest, _ := strings.Cut(name, ".")
	switch prefix += "."; prefix {
	case textPrefix, titlePrefix:
		if slices.Contains(wordings, rest) {
			return textField(prefix, rest, false)
		}
	case facetPrefix, lowerPrefix:
		return goardex.Keyword(name)
	case numberPrefix:
		return goardex.Float64(name)
	}
	return nil
}

const buildHelp = `Makes an index from JSON files that each hold a list of wishes:

	[
	  {
	    "key": "ann",
	    "query": "diving watch",
	    "language": "en",
	    "filter": ["brand:Rolex", "brand:Omega", "tags:steel"],
	    "without": ["tags:replica"],
	    "ranges": {"year": {"from": 1960, "to": 1969}}
	  }
	]

A wish is a saved search. query, language and filter mean what they do in goardex:
a page needs every word, in its title, description or content, and one of the
values given for each facet. Two more are only here. A page can have none of the
values in without, and each of the ranges needs a number of the page.

key names the wish, and no two are alike. A person with several wishes needs a key
for each. Only key is required, and one thing to ask for. Without a language, pages
of every language will do, and each finds the words in its own way.

A query can also have these:

	"diving watch"            the words side by side, in this order
	-quartz                   not this word; also -"rose gold" and -brand:Rolex
	steel OR gold             either word; also steel | gold
	brand:Rolex               a value of a facet; also brand:"Patek Philippe"
	title:diver               a word in the title

A name before a colon is a facet if some wish has it in filter or without, or if you
say so with -facets brand,tags. A query cannot have a word that is not finished,
such as div*.

	goarbell build -o wishes.goarbell ann.json ben.json
`

func build(ctx context.Context, c *command.Command, args []string) error {
	out := c.String("o", "", "the index `file` to write (required)")
	facets := c.String("facets", "", "the `names` of facets that can stand before a colon in a query, with commas between them")
	languages := c.String("languages", "", "the `languages` of the pages, such as en,fr. The index is then smaller and faster if there are wishes without a language")
	empty := c.Bool("allow-empty", false, "make an index even if there are no wishes")
	inputs, err := c.Take(args, 1, math.MaxInt)
	if err != nil {
		return err
	}
	if *out == "" {
		return c.Misused()
	}
	wishes, err := readWishes(inputs)
	if err != nil {
		return err
	}
	if len(wishes) == 0 && !*empty {
		return errors.New("there are no wishes; if that is right, say -allow-empty")
	}
	p := newPlan(wishes, *facets, *languages)
	b, err := p.builder(ctx, wishes)
	if err != nil {
		return err
	}
	for _, note := range p.notes {
		fmt.Fprintln(c.Stderr, note)
	}
	size, err := command.Save(ctx, b, *out)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s: %s, %s\n", *out, wishesText(len(wishes)), command.BytesText(size))
	return nil
}

// readWishes reads and checks the wishes of all the files.
func readWishes(files []string) ([]wish, error) {
	var all []wish
	seen := map[string]bool{}
	for _, file := range files {
		wishes, err := readJSON[[]wish](file)
		if err != nil {
			return nil, err
		}
		for i, w := range wishes {
			switch {
			case w.Key == "":
				return nil, fmt.Errorf("%s: wish %d needs a key", file, i+1)
			case seen[w.Key]:
				return nil, fmt.Errorf("%s: wish %d: a wish before it also has the key %q", file, i+1, w.Key)
			}
			seen[w.Key] = true
		}
		all = append(all, wishes...)
	}
	return all, nil
}

func readJSON[T any](file string) (T, error) {
	var v T
	data, err := os.ReadFile(file)
	if err != nil {
		return v, err
	}
	if err := command.ReadJSON(data, &v); err != nil {
		return v, fmt.Errorf("%s: %w", file, err)
	}
	return v, nil
}

// plan is what the wishes of an index ask about.
type plan struct {
	facets []string // the names that can stand before a colon in a query
	// The languages of the pages, if they are known, and those whose words a wish without a
	// language needs.
	languages, wordings []string

	fields map[string]goardex.Field // by name
	notes  []string
	noted  map[string]bool // see noteName
}

func newPlan(wishes []wish, facets, languages string) *plan {
	p := &plan{fields: map[string]goardex.Field{}, wordings: wordings}
	p.declare(language)
	if p.languages = listed(languages); len(p.languages) > 0 {
		p.wordings = nil
		for i, tag := range p.languages {
			p.languages[i] = lang.Tag(tag)
			p.wordings = append(p.wordings, wordingOf(p.languages[i]))
		}
		slices.Sort(p.wordings)
		p.wordings = slices.Compact(p.wordings)
	}
	names := map[string]bool{}
	for _, name := range listed(facets) {
		names[strings.ToLower(name)] = true
	}
	for _, w := range wishes {
		for _, f := range slices.Concat(w.Filter, w.Without) {
			name, _, _ := strings.Cut(f, ":")
			names[strings.ToLower(name)] = true
		}
	}
	delete(names, "")
	p.facets = slices.Sorted(maps.Keys(names))
	return p
}

// listed returns the names in a text such as "en, fr".
func listed(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

// declare adds a field that a wish asks about.
func (p *plan) declare(f goardex.Field) { p.fields[f.Name()] = f }

// builder makes every filter twice, because it needs the fields of them all before the first
// goes in, and to keep the filters of many wishes would take gigabytes.
func (p *plan) builder(ctx context.Context, wishes []wish) (*goarbell.Builder, error) {
	for _, w := range wishes {
		if _, err := p.compile(w); err != nil {
			return nil, fmt.Errorf("%s: %w", w.Key, err)
		}
	}
	var fields []goardex.Field
	for _, name := range slices.Sorted(maps.Keys(p.fields)) {
		fields = append(fields, p.fields[name])
	}
	b, err := goarbell.NewBuilder(fields...)
	if err != nil {
		return nil, err
	}
	for _, w := range wishes {
		f, _ := p.compile(w) // as before
		if err := errors.Join(ctx.Err(), b.Set(w.Key, f)); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// compile turns a wish into a filter.
func (p *plan) compile(w wish) (goardex.Filter, error) {
	var all []goardex.Filter
	tag := lang.Tag(w.Language)
	if tag != "" {
		all = append(all, language.In(languagesOfWish(tag)...))
	}
	if strings.TrimSpace(w.Query) != "" {
		found, err := p.search(w.Query, tag)
		if err != nil {
			return goardex.Filter{}, err
		}
		all = append(all, found...)
	}

	for _, given := range []struct {
		list []string
		not  bool
	}{{w.Filter, false}, {w.Without, true}} {
		values := map[string][]string{}
		for _, f := range given.list {
			name, value, _ := strings.Cut(f, ":")
			if name == "" || value == "" {
				return goardex.Filter{}, fmt.Errorf("%q: a filter is a facet and a value, such as city:Geneva", f)
			}
			name = facetPrefix + strings.ToLower(name)
			values[name] = append(values[name], value)
		}
		for name, v := range values {
			f := goardex.Keyword(name)
			p.declare(f)
			filter := f.In(v...)
			if given.not {
				filter = goardex.Not(filter)
			}
			all = append(all, filter)
		}
	}

	ranges, err := smallNames(w.Ranges)
	if err != nil {
		return goardex.Filter{}, err
	}
	for name, s := range ranges {
		var low, high goardex.Bound[float64]
		if s.From != nil {
			low = goardex.Including(*s.From)
		}
		if s.To != nil {
			high = goardex.Including(*s.To)
		}
		switch {
		case s.From == nil && s.To == nil:
			return goardex.Filter{}, fmt.Errorf("the range of %q needs from, to or both", name)
		case s.From != nil && s.To != nil && *s.From > *s.To:
			return goardex.Filter{}, fmt.Errorf("the range of %q goes from %v down to %v", name, *s.From, *s.To)
		}
		f := goardex.Float64(numberPrefix + name)
		p.declare(f)
		all = append(all, f.Range(low, high))
	}
	if len(all) == 0 {
		return goardex.Filter{}, errors.New("it asks for nothing, so every page would match")
	}
	return goardex.And(all...), nil
}

// smallNames puts the names of numbers in small letters, as those of facets are.
func smallNames[T any](numbers map[string]T) (map[string]T, error) {
	out := make(map[string]T, len(numbers))
	for name, n := range numbers {
		small := strings.ToLower(name)
		if _, ok := out[small]; ok {
			return nil, fmt.Errorf("the number %q is there twice, in small and in large letters", small)
		}
		out[small] = n
	}
	return out, nil
}
