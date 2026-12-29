// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/cmd/internal/command"
	"github.com/jpg/goardex/cmd/internal/lang"
	"github.com/jpg/goardex/highlight"
	"github.com/jpg/goardex/syntax"
)

// answer has the shape of what search() returns in Hugo's search client.
type answer struct {
	Total   int      `json:"total"`
	Results []result `json:"results"`
	// Misspelt has the words that no page has, or hardly any, if the results have
	// similar ones.
	Misspelt []string `json:"misspelt,omitempty"`
	// Facets counts the matches that have each value of each facet. It is
	// missing if the site has no facets.
	Facets map[string]map[string]int `json:"facets,omitzero"`
	// Index says which index this comes from. Another can have the pages in another order.
	Index string `json:"index"`
}

type result struct {
	ID        goardex.Doc                `json:"id"` // until the index is built again
	URL       string                     `json:"url"`
	Hierarchy []string                   `json:"hierarchy"` // the titles of the pages above it, and its own
	Title     string                     `json:"title"`
	Snippet   string                     `json:"snippet"`
	Score     float64                    `json:"score"`
	Meta      map[string]json.RawMessage `json:"meta,omitempty"`
	Facets    map[string][]string        `json:"facets,omitempty"`

	// The title and the part of the text that has the words, for the search page
	// that comes with goardex.
	Heading []highlight.Piece `json:"heading,omitempty"`
	Extract []highlight.Piece `json:"extract,omitempty"`

	why *goardex.Explanation
}

// question is one search.
type question struct {
	// words are what someone typed, which SYNTAX.md describes. If everything is set
	// there are none, and every page matches.
	words      string
	everything bool
	// filters are of the form "facet:value". A page needs one of the values
	// given for each facet.
	filters []string
	// needs are filters too, as Hugo's client has them.
	needs         []need
	language      string // empty for all
	site          string // the address where it begins; empty for all
	offset, limit int
	explain       bool
	extract       bool // if the site has its pages
}

// site is an index that build made, ready to search. Any number of goroutines
// can use it at once.
type site struct {
	ix        *goardex.Index
	id        string // which build it is
	size      int    // in bytes
	cards     goardex.Column[[]byte]
	weights   map[string]weights            // of the languages that have others than the usual
	languages []goardex.Language            // with the analysers for asking
	homes     []string                      // of the sites that pages say they are in
	spoken    map[string][]goardex.Language // the languages of each of those
	addresses bool                          // whether it has the words of addresses, as files from before did not
	facets    []string
	values    map[string][]string // of each facet
	searchers sync.Pool
	pages     []page // if it was made from a folder just now
}

func languageNames(langs []goardex.Language) []string {
	var out []string
	for _, l := range langs {
		out = append(out, l.Name)
	}
	return out
}

func readIndex(path string) (*goardex.Index, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	ix, err := goardex.Open(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return ix, data, nil
}

// buildOf says which build an open file is from. FORMAT.md says where that is.
func buildOf(file []byte) string { return hex.EncodeToString(file[32:48]) }

// openWhole also reads all of the file, which openSite does not. A server would otherwise find
// out that it is damaged only when someone searches.
func openWhole(path string) (*site, error) {
	s, err := openSite(path)
	if err != nil {
		return nil, err
	}
	if err := s.ix.Verify(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func openSite(path string) (*site, error) {
	ix, data, err := readIndex(path)
	if err != nil {
		return nil, err
	}
	s, err := newSite(ix)
	if errors.Is(err, goardex.ErrAnalyzer) || errors.Is(err, goardex.ErrNoPositions) {
		err = fmt.Errorf("another version of goardex made it, so build it again: %w", err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	s.id, s.size = buildOf(data), len(data)
	return s, nil
}

func newSite(ix *goardex.Index) (*site, error) {
	cards, err := card.Column(ix)
	if err != nil || !ix.Has(language) {
		return nil, errors.New("goardex build did not make this index")
	}
	s := &site{ix: ix, cards: cards, values: map[string][]string{}}
	s.searchers.New = func() any { return ix.NewSearcher() }
	for _, f := range ix.Fields() {
		if name, ok := strings.CutPrefix(f.Name, "title."); ok {
			l, ok := lang.In(name, f)
			if !ok {
				return nil, fmt.Errorf("%w: %s is made with %s, version %d", goardex.ErrAnalyzer, f.Name, f.Analyzer, f.AnalyzerVersion)
			}
			if err := ix.Check(title(l), description(l), content(l)); err != nil {
				return nil, err
			}
			// Files from before there were phrases have no positions.
			if _, err := ix.NewSearcher().Count(context.Background(), title(l).In(l).Phrase("a b"), goardex.Filter{}); err != nil {
				return nil, err
			}
			s.languages = append(s.languages, lang.Asking(l))
			s.addresses = ix.Has(address(l))
		}
		if name, ok := strings.CutPrefix(f.Name, facetPrefix); ok {
			counts, err := goardex.Keyword(f.Name).Counts(ix)
			if err != nil { // another type of field, or damaged
				return nil, err
			}
			for _, c := range counts {
				s.values[name] = append(s.values[name], c.Value)
			}
			s.facets = append(s.facets, name)
		}
		if f.Name == weighing.Name() {
			all, err := weighing.Column(ix)
			if err != nil {
				return nil, err
			}
			raw, _ := all.At(0)
			if err := json.Unmarshal(raw, &s.weights); err != nil {
				return nil, fmt.Errorf("weights: %w", err)
			}
		}
		if f.Name == home.Name() {
			counts, err := home.Counts(ix)
			if err != nil {
				return nil, err
			}
			for _, c := range counts {
				s.homes = append(s.homes, c.Value)
			}
		}
	}
	s.spoken = map[string][]goardex.Language{}
	for _, h := range s.homes {
		found, err := ix.Search(context.Background(), goardex.Request{Query: goardex.Everything(0), Filter: home.In(h), Tally: []goardex.Tally{language.Tally(0)}})
		if err != nil {
			return nil, err
		}
		for _, l := range s.languages {
			if slices.ContainsFunc(found.Tallies[0].Values, func(c goardex.Count) bool { return c.Value == l.Name }) {
				s.spoken[h] = append(s.spoken[h], l)
			}
		}
	}
	return s, nil
}

// in returns the languages that a search is about, of those that the pages of a site have, or
// all pages if it has no home. "pt" is about "pt-br" and "pt-pt" too. If
// there is no "pt-br", it is about "pt", because a page may say either.
func (s *site) in(language, home string) []goardex.Language {
	all := s.languages
	if home != "" {
		all = s.spoken[home]
	}
	for language != "" {
		var found []goardex.Language
		for _, l := range all {
			if l.Name == language || strings.HasPrefix(l.Name, language+"-") {
				found = append(found, l)
			}
		}
		if len(found) > 0 {
			return found
		}
		at := strings.LastIndexByte(language, '-')
		if at < 0 {
			return nil
		}
		language = language[:at]
	}
	return all
}

// matchTyping finds every word that begins like this one, and favours pages with
// the very word. Together they weigh as much as any other word.
func matchTyping(f goardex.TextField, word string) goardex.Query {
	return f.MatchPrefix(word).Weight(.5).Optional(f.Match(word).Weight(.5))
}

// addressWeight is beside the weights of the other parts.
const addressWeight = 2

// weigh says what the parts of a page weigh in a language.
func (s *site) weigh(l goardex.Language) weights {
	if w, ok := s.weights[l.Name]; ok {
		return w
	}
	return usual
}

// anywhere looks for a text in each part of a page, or only in the title if the search
// says that.
func (s *site) anywhere(l goardex.Language, p syntax.Part, text string, match func(goardex.TextField, string) goardex.Query) goardex.Query {
	if p.Field == titleName {
		return match(title(l).In(l), text).Weight(cmp.Or(s.weigh(l).Title, usual.Title))
	}
	var parts []goardex.Query
	in := func(f goardex.MultilingualField, weight float64) {
		if weight > 0 {
			parts = append(parts, match(f.In(l), text).Weight(weight))
		}
	}
	w := s.weigh(l)
	in(title(l), w.Title)
	in(description(l), w.Description)
	in(content(l), w.Content)
	return goardex.Any(parts...)
}

// word looks for one of the words that a language finds in a part.
func (s *site) word(l goardex.Language, p syntax.Part, t analysis.Token) goardex.Query {
	match := goardex.TextField.Match
	text := p.Text[t.Start:t.End]
	if (p.Open || p.Begins) && t.End == len(p.Text) {
		match = matchTyping
	} else if lang.Alone(text) {
		match = goardex.TextField.MatchPrefix // see wide.pairs
	}
	q := s.anywhere(l, p, text, match)
	if p.Field == titleName || !s.addresses {
		return q
	}
	return q.Optional(match(address(l).In(l), text).Weight(addressWeight))
}

// joined favours titles that have two neighbours in a search as one word, so that "stateful
// set" finds StatefulSet first.
func (s *site) joined(l goardex.Language, search syntax.Search) []goardex.Query {
	var found []goardex.Query
	weight := s.weigh(l).Title
	if weight == 0 {
		return nil
	}
	before := ""
	for _, group := range search {
		p := group[0]
		if len(group) > 1 || p.Not || p.Quoted || p.Field != "" {
			before = ""
			continue
		}
		for _, t := range l.Analyzer.Analyze(nil, []byte(p.Text)) {
			word := p.Text[t.Start:t.End]
			if lang.InPairs(word) {
				before = ""
				continue
			}
			if before != "" {
				found = append(found, title(l).In(l).Match(before+word).Weight(weight))
			}
			before = word
		}
	}
	return found
}

// phrased reports whether a part is a phrase. Until its quotes are closed, it is only
// words, so that there are results to see meanwhile.
func phrased(p syntax.Part) bool { return p.Quoted && !p.Open }

// titleName can stand before a colon in a search, like the names of facets.
const titleName = "title"

// parse reads what someone typed.
func (s *site) parse(words string) syntax.Search {
	return syntax.Parse(words, append([]string{titleName}, s.facets...)...)
}

// isFacet reports whether a part asks for values of a facet. A facet can be called title
// too, and then it has its name to itself only in filters.
func isFacet(p syntax.Part) bool { return p.Field != "" && p.Field != titleName }

// ofFacet finds the pages with a value of a facet, in small or large letters. Like a word,
// the value can be unfinished.
func (s *site) ofFacet(p syntax.Part) goardex.Query {
	wanted := strings.ToLower(p.Text)
	var values []string
	for _, v := range s.values[p.Field] {
		if lower := strings.ToLower(v); lower == wanted || (p.Open || p.Begins) && strings.HasPrefix(lower, wanted) {
			values = append(values, v)
		}
	}
	return goardex.Keyword(facetPrefix + p.Field).In(values...).Score(0)
}

// mistakes says how many mistakes a word of a language has, if it has any.
type mistakes map[[2]string]int

func (m mistakes) in(l goardex.Language) func(word string) int {
	return func(word string) int { return m[[2]string{l.Name, word}] }
}

// mostMisspelt is how many words a search can have if it may have typing errors.
// Looking for similar words is slow, and a long nonsense text would take minutes.
const mostMisspelt = 10

// few results are so few that a word may have a typing error, even if some page has the
// same one.
const few = 3

// commoner is how many times as many pages must have similar words, to say that a word
// that some page has is a typing error.
const commoner = 100

// misspelt looks for the words that no page has, or hardly any, and for how many mistakes
// would explain that. It also returns those words, if pages have similar ones, and it is so
// in every language that has them, in their order.
func (s *site) misspelt(ctx context.Context, searcher *goardex.Searcher, q question, langs []goardex.Language, among goardex.Filter) (mistakes, []string, error) {
	m := mistakes{}
	known, similar := map[string]bool{}, map[string]bool{}
	var words []string
	search := s.parse(q.words)
	for _, l := range langs {
		type wanted struct {
			part  syntax.Part
			token analysis.Token
			alone bool // whether no other word will do in its place
		}
		var all []wanted
		for _, group := range search {
			for _, p := range group {
				if p.Not || isFacet(p) || phrased(p) {
					continue
				}
				for _, t := range l.Analyzer.Analyze(nil, []byte(p.Text)) {
					if lang.InPairs(p.Text[t.Start:t.End]) {
						continue // any other letter makes another word
					}
					all = append(all, wanted{p, t, len(group) == 1})
				}
			}
		}
		if len(all) > mostMisspelt {
			continue
		}
	next:
		for _, w := range all {
			text, query := w.part.Text[w.token.Start:w.token.End], s.word(l, w.part, w.token)
			if !slices.Contains(words, text) {
				words = append(words, text)
			}
			for n := range 3 {
				found, err := searcher.Count(ctx, query.Fuzzy(n), among)
				if err != nil {
					return nil, nil, err
				}
				if found > 0 {
					if n == 0 && found*commoner <= s.ix.Len() {
						others, err := searcher.Count(ctx, query.Fuzzy(1), among)
						if err != nil {
							return nil, nil, err
						}
						if others-found >= found*commoner {
							n = 1
						}
					}
					m[[2]string{l.Name, text}] = n
					known[text], similar[text] = known[text] || n == 0, similar[text] || n > 0
					continue next
				}
			}
			if w.alone {
				break // no page in this language can have every word
			}
		}
	}
	return m, slices.DeleteFunc(words, func(word string) bool { return known[word] || !similar[word] }), nil
}

// query asks for what someone typed, as SYNTAX.md describes. The words can be anywhere in
// the page. The last can be the beginning of a word, because its writer may not have
// finished. Each language finds the words in its own way, and looks only at the pages in
// that language.
func (s *site) query(q question, langs []goardex.Language, m mistakes) goardex.Query {
	if q.everything {
		return goardex.Everything(1)
	}
	search := s.parse(q.words)
	if len(search) == 0 {
		return goardex.Any()
	}
	// Words are only in pages of their language, but the rest can find others.
	others := slices.ContainsFunc(search, func(group []syntax.Part) bool {
		return slices.ContainsFunc(group, func(p syntax.Part) bool { return p.Not || isFacet(p) })
	})
	var queries []goardex.Query
	for _, l := range langs {
		query := search.Query(func(p syntax.Part) goardex.Query { return s.part(l, p, m) }).Optional(s.joined(l, search)...)
		if others {
			query = goardex.All(query, language.In(l.Name).Score(0))
		}
		queries = append(queries, query)
	}
	return goardex.Any(queries...)
}

// part asks for one part of a search, in the pages of a language.
func (s *site) part(l goardex.Language, p syntax.Part, m mistakes) goardex.Query {
	if isFacet(p) {
		return s.ofFacet(p)
	}
	if phrased(p) && !lang.Alone(p.Text) {
		return s.anywhere(l, p, p.Text, goardex.TextField.Phrase)
	}
	var words []goardex.Query
	found := l.Analyzer.Analyze(nil, []byte(p.Text))
	for _, t := range found {
		w := s.word(l, p, t)
		if n := m.in(l)(p.Text[t.Start:t.End]); n > 0 && !p.Not {
			w = w.Fuzzy(n).Optional(w.Weight(100)) // the very word first
		}
		words = append(words, w)
	}
	switch len(words) {
	case 0:
		return s.anywhere(l, p, p.Text, goardex.TextField.Match) // it has no words either
	case 1:
		return words[0]
	}
	if !lang.IsName(p.Text, found) {
		return goardex.All(words...)
	}
	// Pages that have them side by side come first.
	return goardex.All(words...).Optional(s.anywhere(l, p, p.Text, goardex.TextField.Phrase))
}

// errAsked is behind every error in what was asked.
var errAsked = errors.New("bad request")

type askedError string

func (e askedError) Error() string { return string(e) }
func (e askedError) Unwrap() error { return errAsked }

func asked(format string, args ...any) error { return askedError(fmt.Sprintf(format, args...)) }

// apart parts a filter such as "city:Geneva". The name of a facet can have a colon too.
func (s *site) apart(filter string) (facet, value string, ok bool) {
	for _, name := range s.facets {
		if n := len(name); n > len(facet) && n < len(filter) && filter[n] == ':' && strings.EqualFold(filter[:n], name) {
			facet, value, ok = name, filter[n+1:], true
		}
	}
	if !ok {
		facet, value, ok = strings.Cut(filter, ":")
	}
	return strings.ToLower(facet), value, ok
}

func (s *site) filter(q question, langs []goardex.Language, among goardex.Filter) (goardex.Filter, error) {
	filters := []goardex.Filter{among}
	if q.language != "" {
		filters = append(filters, language.In(languageNames(langs)...))
	}
	values := map[string][]string{}
	for _, f := range q.filters {
		name, value, ok := s.apart(f)
		if !ok {
			return goardex.Filter{}, asked("%q: a filter is a facet and a value, such as city:Geneva", f)
		}
		values[name] = append(values[name], value)
	}
	needs := q.needs
	for name, v := range values {
		needs = append(needs, need{name, v})
	}
	for _, n := range needs {
		field := goardex.Keyword(facetPrefix + strings.ToLower(n.facet))
		if !s.ix.Has(field) {
			return goardex.Or(), nil // no page has this facet
		}
		filters = append(filters, field.In(n.values...))
	}
	return goardex.And(filters...), nil
}

func (s *site) search(ctx context.Context, q question) (*answer, error) {
	begins, among := "", goardex.Filter{} // where the site begins that it is about, and its pages
	if q.site != "" {
		var err error
		if begins, err = s.homeOf(q.site); err != nil {
			return nil, err
		}
		among = home.In(begins)
	}
	langs := s.in(q.language, begins)
	filter, err := s.filter(q, langs, among)
	if err != nil {
		return nil, err
	}
	searcher := s.searchers.Get().(*goardex.Searcher)
	defer s.searchers.Put(searcher)
	r := goardex.Request{Query: s.query(q, langs, nil), Filter: filter, Offset: q.offset, Limit: q.limit}
	for _, name := range s.facets {
		r.Tally = append(r.Tally, goardex.Keyword(facetPrefix+name).Tally(0))
	}
	found, err := searcher.Search(ctx, r)
	if err != nil {
		return nil, err
	}
	var m mistakes
	var unknown []string
	if found.Total <= few && q.words != "" {
		if m, unknown, err = s.misspelt(ctx, searcher, q, langs, among); err != nil {
			return nil, err
		}
		r.Query = s.query(q, langs, m)
		if found, err = searcher.Search(ctx, r); err != nil {
			return nil, err
		}
		if found.Total == 0 {
			unknown = nil
		}
	}
	a := &answer{Total: found.Total, Misspelt: unknown, Facets: s.counts(found.Tallies), Results: make([]result, len(found.Hits)), Index: s.id}
	var marks *highlight.Highlighter
	if q.extract {
		marks = highlight.New(r.Query)
	}
	docs := make([]goardex.Doc, len(found.Hits)) // found lasts only until the next search
	for i, hit := range found.Hits {
		raw, _ := s.cards.At(hit.Doc)
		if err := json.Unmarshal(raw, &a.Results[i]); err != nil {
			return nil, fmt.Errorf("page %d: %w", hit.Doc, err)
		}
		a.Results[i].ID, a.Results[i].Score = hit.Doc, hit.Score
		if q.extract {
			s.extract(&a.Results[i], s.pages[hit.Doc], marks)
		}
		docs[i] = hit.Doc
	}
	if q.explain {
		for i, doc := range docs {
			if a.Results[i].why, err = searcher.Explain(ctx, r, doc); err != nil {
				return nil, err
			}
		}
	}
	return a, nil
}

// counts gives the matches that have each value of each facet, or nil if the site
// has no facets.
func (s *site) counts(tallies []goardex.Tallied) map[string]map[string]int {
	if len(s.facets) == 0 {
		return nil
	}
	out := map[string]map[string]int{}
	for i, t := range tallies {
		for _, c := range t.Values {
			if out[s.facets[i]] == nil {
				out[s.facets[i]] = map[string]int{}
			}
			out[s.facets[i]][c.Value] = c.Docs
		}
	}
	return out
}

// list is a flag that can be given several times.
type list []string

func (l *list) String() string     { return strings.Join(*l, ", ") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

// syntaxHelp is the short form of SYNTAX.md.
const syntaxHelp = `A search can also have these:

	"diving watch"            the words side by side, in this order
	-quartz                   not this word; also -"rose gold" and -brand:Rolex
	steel OR gold             either word; also steel | gold
	div*                      words that begin like this
	brand:Rolex               a value of a facet; also brand:"Patek Philippe"
	title:diver               a word in the title
`

const searchHelp = `Lists the best pages for some words, all of which must be in the page. The last
can be the beginning of a word, unless a space follows it. If no page has them,
or hardly any, it looks for similar words. Without words, it lists every page.

	goardex search site.goardex diving watch -filter brand:Rolex -explain

A page needs one of the values given for a facet, and one for each facet.

` + syntaxHelp + `
Put such a search between single quotes, to keep the shell away from it, and -- before
one that begins with a minus:

	goardex search site.goardex -- '-quartz "diving watch"'
`

func search(ctx context.Context, c *command.Command, args []string) error {
	q := question{}
	c.IntVar(&q.limit, "limit", 10, "show at most this `many` results")
	c.IntVar(&q.offset, "offset", 0, "leave out this `many` of the best results")
	c.StringVar(&q.language, "language", "", "search only the pages in this `language`, such as fr")
	c.StringVar(&q.site, "site", "", "search only the pages of the site at this `address`, such as /v1/")
	c.Var((*list)(&q.filters), "filter", "a `facet:value` that the pages must have; can be repeated")
	c.BoolVar(&q.explain, "explain", false, "show where each score comes from")
	asJSON := c.Bool("json", false, "print the answer that serve would give, with 20 results unless you say")
	args, err := c.Take(args, 1, math.MaxInt)
	if err != nil {
		return err
	}
	switch {
	case q.limit < 0 || q.offset < 0:
		return c.Refuse("-limit and -offset cannot be negative")
	case *asJSON && q.explain:
		return c.Refuse("-json does not show where scores come from, so leave out -explain")
	case *asJSON && !c.Given("limit"):
		q.limit = defaultLimit
	}
	if q.everything = len(args) == 1; !q.everything {
		q.words = strings.Join(args[1:], " ")
	}
	q.language = lang.Tag(q.language)
	s, err := openSite(args[0])
	if err != nil {
		return err
	}
	a, err := s.answer(ctx, q)
	if errors.Is(err, errAsked) {
		return c.Refuse("%v", err)
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return command.WriteJSON(c.Stdout, a)
	}
	fmt.Fprintf(c.Stdout, "%s found", command.Number(a.Total))
	if len(a.Misspelt) > 0 {
		fmt.Fprintf(c.Stdout, " with words like %q", strings.Join(a.Misspelt, " "))
	}
	fmt.Fprintln(c.Stdout)
	for i, r := range a.Results {
		fmt.Fprintf(c.Stdout, "\n%d. %s\n   %s\n", q.offset+i+1, r.Title, r.URL)
		if r.Snippet != "" {
			fmt.Fprintf(c.Stdout, "   %s\n", r.Snippet)
		}
		if r.why != nil {
			explain(c.Stdout, *r.why, "   ")
		}
	}
	return nil
}

// explain prints the parts of a score that matched. Those without parts of
// their own share a line, and so do a part and the whole if they are the same.
func explain(w io.Writer, e goardex.Explanation, indent string) {
	var parts []goardex.Explanation
	var numbers []string
	for _, part := range e.Parts {
		switch {
		case !part.Match:
		case len(part.Parts) == 0:
			numbers = append(numbers, fmt.Sprintf("%.4g %s", part.Value, part.Name))
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) == 1 && len(numbers) == 0 { // the same score twice
		if e.Name != "any of" && e.Name != "all of" {
			parts[0].Name = e.Name + ", " + parts[0].Name
		}
		explain(w, parts[0], indent)
		return
	}
	fmt.Fprintf(w, "%s%.2f  %s\n", indent, e.Value, e.Name)
	if len(numbers) > 0 {
		fmt.Fprintf(w, "%s      %s\n", indent, strings.Join(numbers, ", "))
	}
	for _, part := range parts {
		explain(w, part, indent+"  ")
	}
}
