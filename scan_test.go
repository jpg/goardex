// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/rank"
)

// These tests compare every answer with one from a scanner that is slow and
// obvious: it keeps the documents as they were added and looks at each in turn.

var (
	fID    = goardex.Key("id")
	fTitle = goardex.Text("title", whitespace.Analyzer)
	fBody  = goardex.Text("body", whitespace.Analyzer).WithPositions().WithParts()
	fBrand = goardex.Keyword("brand")
	fTags  = goardex.Keyword("tags")
	fTier  = goardex.Int64("tier")
	fSizes = goardex.Int64("sizes")
	fPrice = goardex.Float64("price")
	fWhen  = goardex.Time("when")
	fOpen  = goardex.Bool("open")
	fVec   = goardex.Vector("vec", 11)
	fHalf  = goardex.Vector("half", 11)
	fCard  = goardex.Stored("card")

	allFields = []goardex.Field{fID, fTitle, fBody, fBrand, fTags, fTier, fSizes, fPrice, fWhen, fOpen, fVec, fHalf, fCard, fAt, fShops}
)

// document is what was added. A nil slice is a missing value.
type record struct {
	id          string
	title, body []string
	brand, tags []string
	tier, sizes []int64
	price       []float64
	when        []time.Time
	open        []bool
	vec, half   []float32
	card        []byte
	at, shops   []goardex.LatLon
	gone        bool // deleted
}

func some(r *rand.Rand, words []string, most int) []string {
	out := make([]string, 0, most)
	for range r.IntN(most + 1) {
		out = append(out, words[int(float64(len(words))*r.Float64()*r.Float64())])
	}
	return out
}

func vocabulary(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("w%d", i*i%997)
	}
	return append(out, "é", "ünder", "\x00", "\xff\xfe", strings.Repeat("long", 60))
}

var epoch = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func randomDocument(r *rand.Rand, i int, words []string) record {
	d := record{id: fmt.Sprintf("%x-%d", r.Uint32N(5000), i)}
	has := func() bool { return r.IntN(5) > 0 }
	if has() {
		d.title = []string{strings.Join(some(r, words, 6), " ")}
	}
	for range r.IntN(3) {
		d.body = append(d.body, strings.Join(some(r, words, 30), "  "))
	}
	if has() {
		d.brand = []string{fmt.Sprint("b", r.IntN(6))}
	}
	d.tags = some(r, words, 4)
	if has() {
		d.tier = []int64{int64(r.IntN(4)) - 1}
	}
	for range r.IntN(4) {
		d.sizes = append(d.sizes, int64(r.IntN(2000))-1000)
	}
	if has() {
		d.price = []float64{math.Round(r.NormFloat64()*100) / 10}
	}
	if has() {
		d.when = []time.Time{epoch.Add(-time.Duration(r.Int64N(int64(40 * 24 * time.Hour))))}
	}
	if has() {
		d.open = []bool{r.IntN(2) == 0}
	}
	if has() {
		d.vec = make([]float32, 11)
		if r.IntN(10) > 0 {
			for j := range d.vec {
				d.vec[j] = float32(r.NormFloat64())
			}
		}
	}
	if has() {
		d.half = make([]float32, 11)
		scale := float32(r.Float64() + 0.1)
		for j := range d.half {
			d.half[j] = float32(r.IntN(255)-127) / 128 * scale
		}
	}
	if has() {
		d.card = []byte(strings.Repeat("c", r.IntN(9)))
	}
	if has() {
		d.at = []goardex.LatLon{randomPlace(r)}
	}
	for range r.IntN(4) {
		d.shops = append(d.shops, randomPlace(r))
	}
	return d
}

func (d *record) values() []goardex.Value {
	out := []goardex.Value{
		fID.Value(d.id), fTitle.Value(d.title...), fBody.Value(d.body...), fBrand.Value(d.brand...),
		fTags.Value(d.tags...), fTier.Value(d.tier...), fSizes.Value(d.sizes...), fPrice.Value(d.price...),
		fWhen.Value(d.when...), fVec.Value(d.vec), fHalf.Value(d.half),
		fAt.Value(d.at...), fShops.Value(d.shops...),
	}
	if d.open != nil {
		out = append(out, fOpen.Value(d.open[0]))
	}
	if d.card != nil {
		out = append(out, fCard.Value(d.card))
	}
	return out
}

type corpus struct {
	docs  []record
	words []string
	ix    *goardex.Index
	data  []byte
}

func newCorpus(t testing.TB, r *rand.Rand, n int) *corpus {
	t.Helper()
	c := &corpus{words: vocabulary(10 + r.IntN(120))}
	b, err := goardex.NewBuilder(allFields...)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		d := randomDocument(r, i, c.words)
		if err := b.Add(d.values()...); err != nil {
			t.Fatal(err)
		}
		c.docs = append(c.docs, d)
	}
	var buf bytes.Buffer
	if _, err := b.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	c.data = buf.Bytes()
	if c.ix, err = goardex.Open(c.data); err != nil {
		t.Fatal(err)
	}
	return c
}

// newSegments is newCorpus for an index of several files, some of whose documents are
// deleted. A deleted one can have the key of one that is not.
func newSegments(t testing.TB, r *rand.Rand, n int) *corpus {
	t.Helper()
	c := &corpus{words: vocabulary(10 + r.IntN(120))}
	var files []*goardex.Index
	var dead []*goaring.Bitmap
	rate := []float64{0, 0.1, 0.8}[r.IntN(3)]
	for left := n; left > 0 || files == nil; {
		size := min(left, 1+r.IntN(1+n/2))
		left -= size
		var docs [][]goardex.Value
		var gone []uint32
		for i := range size {
			d := randomDocument(r, len(c.docs), c.words)
			if d.gone = r.Float64() < rate; d.gone {
				gone = append(gone, uint32(i))
			} else if files != nil && r.IntN(3) == 0 {
				if old := &c.docs[r.IntN(len(c.docs)-i)]; old.gone && c.at(old.id) < 0 {
					d.id = old.id
				}
			}
			c.docs = append(c.docs, d)
			docs = append(docs, d.values())
		}
		files = append(files, open(t, build(t, allFields, docs...)))
		dead = append(dead, goaring.Of(gone...))
	}
	var err error
	if c.ix, err = goardex.Compose(files, dead); err != nil {
		t.Fatal(err)
	}
	return c
}

// at returns the number of the document with a key, or -1.
func (c *corpus) at(id string) int {
	return slices.IndexFunc(c.docs, func(d record) bool { return d.id == id && !d.gone })
}

// live returns how many documents are not deleted.
func (c *corpus) live() (n int) {
	for i := range c.docs {
		if !c.docs[i].gone {
			n++
		}
	}
	return n
}

// some returns a document that is not deleted.
func (g *generator) some() (at int, ok bool) {
	for range 50 {
		if len(g.docs) > 0 {
			if at = g.IntN(len(g.docs)); !g.docs[at].gone {
				return at, true
			}
		}
	}
	return 0, false
}

func (d *record) text(f goardex.TextField) ([]string, bool) {
	texts := d.title
	if f.Name() == "body" {
		texts = d.body
	}
	return strings.Fields(strings.Join(texts, " ")), texts != nil
}

// scanQuery is a query and how the scanner answers it. add adds its score, in
// the order that goardex promises, so that sums are equal to the last digit.
type scanQuery struct {
	q     goardex.Query
	match func(d *record) bool
	add   func(d *record, weight float64, to *float64)
	name  string
}

type scanFilter struct {
	f    goardex.Filter
	pass func(d *record) bool
	name string
}

type generator struct {
	*rand.Rand
	*corpus
	bm goardex.BM25
}

// scanTerm is a word that a query looks for, or the beginning of one.
type scanTerm struct {
	word   string
	begins bool
	most   int // mistakes
	times  int // in the query
	inside bool
}

// near tries every way to change the word, which is slow but plain.
func (t scanTerm) near(x string) bool {
	if t.inside {
		return strings.Contains(x, t.word)
	}
	if x == t.word || t.begins && strings.HasPrefix(x, t.word) {
		return true
	}
	if len(t.word) > 8 { // none of the long words are alike
		return false
	}
	most := min(t.most, len(t.word)/4)
	ways := map[string]bool{t.word: true}
	for range most {
		for w := range maps.Clone(ways) {
			for i := range len(w) + 1 {
				for _, c := range x {
					ways[w[:i]+string(c)+w[i:]] = true
					if i < len(w) {
						ways[w[:i]+string(c)+w[i+1:]] = true
					}
				}
				if i < len(w) {
					ways[w[:i]+w[i+1:]] = true
				}
				if i+1 < len(w) {
					ways[w[:i]+w[i+1:i+2]+w[i:i+1]+w[i+2:]] = true
				}
			}
		}
	}
	for w := range ways {
		if x == w || t.begins && strings.HasPrefix(x, w) {
			return true
		}
	}
	return false
}

func (t scanTerm) count(words []string) int {
	n := 0
	for _, x := range words {
		if t.near(x) {
			n++
		}
	}
	return n
}

func (g *generator) leaf() scanQuery {
	if g.IntN(6) == 0 {
		return g.phrase()
	}
	f := []goardex.TextField{fTitle, fBody}[g.IntN(2)]
	text := some(g.Rand, g.words, 5)
	if g.IntN(4) == 0 {
		text = append(text, "absent")
	}
	kind, mistakes := g.IntN(10), 0
	if kind == 7 || kind == 8 {
		mistakes = 1 + g.IntN(2)
	}
	if kind >= 5 && len(text) > 0 { // some of the last word
		last := &text[len(text)-1]
		cut := 1 + g.IntN(len(*last))
		for kind >= 7 && cut < len(*last) && !utf8.RuneStart((*last)[cut]) {
			cut++ // nobody types half a character
		}
		*last = (*last)[:cut]
	}
	for i, w := range text {
		if kind == 9 {
			from := g.IntN(len(w))
			text[i] = w[from : from+1+g.IntN(len(w)-from)]
		}
	}
	joined := strings.Join(text, " ")
	var terms []scanTerm
	for i, w := range text {
		if (kind == 5 || kind == 7) && i == len(text)-1 {
			terms = append(terms, scanTerm{w, true, mistakes, 1, false})
		} else if at := slices.IndexFunc(terms, func(t scanTerm) bool { return t.word == w }); at >= 0 {
			terms[at].times++
		} else {
			terms = append(terms, scanTerm{w, false, mistakes, 1, kind == 9})
		}
	}
	want, q, name := 1, f.Match(joined), "match"
	switch kind {
	case 0:
		want, q, name = len(terms), f.MatchAll(joined), "all"
	case 1:
		want = g.IntN(4)
		q, name = f.MatchAtLeast(want, joined), fmt.Sprint("at least ", want)
	case 5:
		want, q, name = len(terms), f.MatchPrefix(joined), "prefix"
	case 6: // a space ends the last word
		want, q, name = len(terms), f.MatchPrefix(joined+" "), "prefix and space"
	case 7:
		want, q, name = len(terms), f.MatchPrefix(joined).Fuzzy(mistakes), fmt.Sprint("fuzzy prefix ", mistakes)
	case 9:
		want, q, name = len(terms), f.MatchInside(joined), "inside"
	case 8:
		q, name = f.Match(joined).Fuzzy(mistakes), fmt.Sprint("fuzzy ", mistakes)
	}
	want = max(want, 1)

	df, total, with := make([]int, len(terms)), 0, 0
	for i := range g.docs {
		if g.docs[i].gone {
			continue
		}
		words, ok := g.docs[i].text(f)
		if !ok {
			continue
		}
		with++
		total += len(words)
		for i, t := range terms {
			if t.count(words) > 0 {
				df[i]++
			}
		}
	}
	match := func(d *record) bool {
		words, _ := d.text(f)
		n := 0
		for _, t := range terms {
			if t.count(words) > 0 {
				n++
			}
		}
		return n >= want
	}
	return scanQuery{
		q: q, name: fmt.Sprintf("%s(%s %q)", name, f.Name(), joined), match: match,
		add: func(d *record, weight float64, to *float64) {
			if !match(d) || weight == 0 {
				return
			}
			words, _ := d.text(f)
			for i, t := range terms {
				tf := float64(t.count(words))
				if tf == 0 {
					continue
				}
				n, k := float64(g.live()), float64(df[i])
				idf := math.Log(1 + (n-k+0.5)/(k+0.5))
				scale := weight * float64(t.times) * idf * (g.bm.K1 + 1)
				average := float64(total) / float64(with)
				under := tf + float64(g.bm.K1*(1-g.bm.B)) + float64(g.bm.K1*g.bm.B/average*float64(len(words)))
				*to += float64(scale * float64(tf/under))
			}
		},
	}
}

// words3 is Any of up to three plain matches, or of texts still being typed.
func (g *generator) words3() scanQuery {
	var kids []scanQuery
	var qs []goardex.Query
	var names []string
	for range 1 + g.IntN(3) {
		k := g.leaf()
		for !strings.HasPrefix(k.name, "match(") && !strings.HasPrefix(k.name, "prefix(") {
			k = g.leaf()
		}
		if g.IntN(2) == 0 {
			k = g.weigh(k)
		}
		kids, qs, names = append(kids, k), append(qs, k.q), append(names, k.name)
	}
	return scanQuery{goardex.Any(qs...), func(d *record) bool {
		return slices.ContainsFunc(kids, func(k scanQuery) bool { return k.match(d) })
	}, func(d *record, w float64, to *float64) {
		for _, k := range kids {
			k.add(d, w, to)
		}
	}, "any(" + strings.Join(names, ", ") + ")"}
}

func (g *generator) query(depth int) scanQuery {
	var kids []scanQuery
	var qs []goardex.Query
	var names []string
	kind := g.IntN(9)
	if depth == 0 {
		kind = g.IntN(5)
	}
	if kind >= 5 {
		for range g.IntN(4) {
			k := g.query(depth - 1)
			kids, qs, names = append(kids, k), append(qs, k.q), append(names, k.name)
		}
	}
	addAll := func(match func(*record) bool) func(*record, float64, *float64) {
		return func(d *record, w float64, to *float64) {
			if match(d) {
				for _, k := range kids {
					k.add(d, w, to)
				}
			}
		}
	}
	switch kind {
	case 0:
		return scanQuery{goardex.Query{}, func(*record) bool { return true }, func(*record, float64, *float64) {}, "zero"}
	case 1:
		f, score := g.filter(min(depth, 1)), float64(g.IntN(4))/2
		return scanQuery{f.f.Score(score), f.pass, func(d *record, w float64, to *float64) {
			if f.pass(d) {
				*to += float64(w * score)
			}
		}, fmt.Sprintf("%v for %s", score, f.name)}
	case 5, 6:
		match := func(d *record) bool {
			return slices.ContainsFunc(kids, func(k scanQuery) bool { return k.match(d) })
		}
		return g.weigh(scanQuery{goardex.Any(qs...), match, addAll(match), "any(" + strings.Join(names, ", ") + ")"})
	case 7:
		match := func(d *record) bool {
			return !slices.ContainsFunc(kids, func(k scanQuery) bool { return !k.match(d) })
		}
		return g.weigh(scanQuery{goardex.All(qs...), match, addAll(match), "all(" + strings.Join(names, ", ") + ")"})
	case 8:
		first := g.query(depth - 1)
		kids = append([]scanQuery{first}, kids...)
		return g.weigh(scanQuery{first.q.Optional(qs...), first.match, addAll(first.match),
			first.name + " optional(" + strings.Join(names, ", ") + ")"})
	}
	return g.weigh(g.leaf())
}

func (g *generator) weigh(k scanQuery) scanQuery {
	if g.IntN(2) == 0 {
		return k
	}
	w := float64(g.IntN(5)) / 2
	return scanQuery{k.q.Weight(w), k.match, func(d *record, weight float64, to *float64) {
		k.add(d, weight*w, to)
	}, fmt.Sprintf("%v*%s", w, k.name)}
}

func anyOf[T any](values []T, ok func(T) bool) bool { return slices.ContainsFunc(values, ok) }

func (g *generator) bound() (b goardex.Bound[int64], above, below func(int64) bool, name string) {
	v := int64(g.IntN(2400)) - 1200
	switch g.IntN(12) {
	case 0:
		v = math.MaxInt64
	case 1:
		v = math.MinInt64
	}
	switch g.IntN(3) {
	case 0:
		return goardex.Bound[int64]{}, func(int64) bool { return true }, func(int64) bool { return true }, "open"
	case 1:
		return goardex.Including(v), func(x int64) bool { return x >= v }, func(x int64) bool { return x <= v }, fmt.Sprint("including ", v)
	}
	return goardex.Excluding(v), func(x int64) bool { return x > v }, func(x int64) bool { return x < v }, fmt.Sprint("excluding ", v)
}

func (g *generator) filter(depth int) scanFilter {
	if g.IntN(8) == 0 {
		return g.area()
	}
	kind := g.IntN(17)
	if depth == 0 {
		kind = g.IntN(12)
	}
	switch kind {
	case 0:
		return scanFilter{goardex.Filter{}, func(*record) bool { return true }, "zero"}
	case 1:
		tags := some(g.Rand, append(g.words[:len(g.words):len(g.words)], "absent"), 20)
		if g.IntN(2) == 0 {
			for i := range tags {
				tags[i] = tags[i][:g.IntN(len(tags[i])+1)]
			}
			return scanFilter{fTags.Prefix(tags...), func(d *record) bool {
				return anyOf(d.tags, func(x string) bool {
					return anyOf(tags, func(p string) bool { return strings.HasPrefix(x, p) })
				})
			}, fmt.Sprintf("tags beginning %q", tags)}
		}
		return scanFilter{fTags.In(tags...), func(d *record) bool {
			return anyOf(d.tags, func(x string) bool { return slices.Contains(tags, x) })
		}, fmt.Sprintf("tags in %q", tags)}
	case 2:
		return scanFilter{fBrand.In("b1", "b3", "b1"), func(d *record) bool {
			return d.brand != nil && (d.brand[0] == "b1" || d.brand[0] == "b3")
		}, "brand in b1 b3"}
	case 3:
		var ids []string
		for range g.IntN(5) {
			if len(g.docs) > 0 {
				ids = append(ids, g.docs[g.IntN(len(g.docs))].id)
			}
		}
		return scanFilter{fID.In(append(ids, "nobody")...), func(d *record) bool {
			return slices.Contains(ids, d.id)
		}, fmt.Sprintf("id in %q", ids)}
	case 4, 5:
		if g.IntN(3) == 0 {
			sizes := []int64{int64(g.Uint64())}
			for range g.IntN(6) {
				if d := g.IntN(max(1, len(g.docs))); d < len(g.docs) {
					sizes = append(sizes, g.docs[d].sizes...)
				}
			}
			return scanFilter{fSizes.In(sizes...), func(d *record) bool {
				return anyOf(d.sizes, func(x int64) bool { return slices.Contains(sizes, x) })
			}, fmt.Sprint("sizes in ", sizes)}
		}
		low, above, _, a := g.bound()
		high, _, below, b := g.bound()
		return scanFilter{fSizes.Range(low, high), func(d *record) bool {
			return anyOf(d.sizes, func(x int64) bool { return above(x) && below(x) })
		}, fmt.Sprintf("sizes %s to %s", a, b)}
	case 6:
		if g.IntN(2) == 0 {
			var tiers []int64
			for range g.IntN(4) {
				tiers = append(tiers, int64(g.IntN(6))-3)
			}
			return scanFilter{fTier.In(tiers...), func(d *record) bool { return d.tier != nil && slices.Contains(tiers, d.tier[0]) }, fmt.Sprint("tier in ", tiers)}
		}
		v := int64(g.IntN(5)) - 2
		return scanFilter{fTier.UpTo(v), func(d *record) bool { return d.tier != nil && d.tier[0] <= v }, fmt.Sprint("tier up to ", v)}
	case 7:
		v := math.Round(g.NormFloat64()*100) / 10
		if g.IntN(2) == 0 {
			return scanFilter{fPrice.After(v), func(d *record) bool { return d.price != nil && d.price[0] > v }, fmt.Sprint("price after ", v)}
		}
		return scanFilter{fPrice.UpTo(v), func(d *record) bool { return d.price != nil && d.price[0] <= v }, fmt.Sprint("price up to ", v)}
	case 8:
		at := epoch.Add(-time.Duration(g.Int64N(int64(40 * 24 * time.Hour))))
		return scanFilter{fWhen.From(at), func(d *record) bool {
			return d.when != nil && d.when[0].UnixMilli() >= at.UnixMilli()
		}, fmt.Sprint("from ", at)}
	case 9:
		v := g.IntN(2) == 0
		return scanFilter{fOpen.Is(v), func(d *record) bool { return d.open != nil && d.open[0] == v }, fmt.Sprint("open is ", v)}
	case 10:
		return []scanFilter{
			{fTitle.Has(), func(d *record) bool { return d.title != nil }, "has title"},
			{fTags.Has(), func(d *record) bool { return len(d.tags) > 0 }, "has tags"},
			{fSizes.Has(), func(d *record) bool { return d.sizes != nil }, "has sizes"},
			{fHalf.Has(), func(d *record) bool { return d.half != nil }, "has half"},
			{fCard.Has(), func(d *record) bool { return d.card != nil }, "has card"},
			{fOpen.Has(), func(d *record) bool { return d.open != nil }, "has open"},
		}[g.IntN(6)]
	case 11:
		var docs []goardex.Doc
		var ids []uint32
		for range g.IntN(5) {
			if len(g.docs) > 0 {
				d := g.IntN(len(g.docs))
				docs, ids = append(docs, goardex.Doc(d)), append(ids, uint32(d))
			}
		}
		f := goardex.Docs(docs...)
		if g.IntN(2) == 0 {
			f = goardex.Bitmap(goaring.Of(ids...))
		}
		return scanFilter{f, func(d *record) bool {
			return anyOf(ids, func(i uint32) bool { return &g.docs[i] == d })
		}, fmt.Sprint("docs ", ids)}
	case 12:
		k := g.query(depth - 1)
		return scanFilter{k.q.Filter(), k.match, "query " + k.name}
	case 13:
		k := g.filter(depth - 1)
		return scanFilter{goardex.Not(k.f), func(d *record) bool { return !k.pass(d) }, "not " + k.name}
	}
	var kids []scanFilter
	var fs []goardex.Filter
	var names []string
	for range g.IntN(4) {
		k := g.filter(depth - 1)
		kids, fs, names = append(kids, k), append(fs, k.f), append(names, k.name)
	}
	if kind == 14 {
		return scanFilter{goardex.Or(fs...), func(d *record) bool {
			return anyOf(kids, func(k scanFilter) bool { return k.pass(d) })
		}, "or(" + strings.Join(names, ", ") + ")"}
	}
	return scanFilter{goardex.And(fs...), func(d *record) bool {
		return !anyOf(kids, func(k scanFilter) bool { return !k.pass(d) })
	}, "and(" + strings.Join(names, ", ") + ")"}
}

// scanSignal is a signal and its value for a document.
type scanSignal struct {
	s     rank.Signal
	value func(d *record, text, best float64) float64
	name  string
	// loose is set if the value may differ in its last digits.
	loose bool
}

func (g *generator) likeDoc(get func(*record) []float32) (goardex.Doc, bool) {
	for range 50 {
		if i, ok := g.some(); ok && get(&g.docs[i]) != nil {
			return goardex.Doc(i), true
		}
	}
	return 0, false
}

func cosine(a, b []float32) float64 {
	if a == nil || b == nil {
		return 0
	}
	ab, aa, bb := 0.0, 0.0, 0.0
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		ab, aa, bb = ab+x*y, aa+x*x, bb+y*y
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}

func (g *generator) signal(depth int) scanSignal {
	if g.IntN(10) == 0 {
		return g.awaySignal()
	}
	kind := g.IntN(14)
	if depth == 0 {
		kind = g.IntN(12)
	}
	switch kind {
	case 0:
		return scanSignal{rank.Text(), func(_ *record, text, _ float64) float64 { return text }, "text", false}
	case 1:
		floor := float64(g.IntN(3))
		return scanSignal{rank.TextOverBest(floor), func(_ *record, text, best float64) float64 {
			if max(best, floor) == 0 {
				return 0
			}
			return text / max(best, floor)
		}, "text over best", false}
	case 2, 3:
		scale, to, offset := time.Duration(1+g.IntN(400))*time.Hour, 0.1+0.8*g.Float64(), time.Duration(g.IntN(100))*time.Hour
		origin, missing, one := epoch.Add(-time.Duration(g.IntN(900))*time.Hour), g.Float64(), g.IntN(2) == 0
		shape := g.IntN(3)
		d := []func(goardex.DecayField[time.Time, time.Duration], time.Time, time.Duration) rank.Decay[time.Duration]{
			rank.Gauss[time.Time, time.Duration], rank.Exp[time.Time, time.Duration], rank.Linear[time.Time, time.Duration],
		}[shape](fWhen, origin, scale).To(to).Offset(offset).Missing(missing)
		if one {
			d = d.OneSided()
		}
		return scanSignal{d, func(d *record, _, _ float64) float64 {
			if d.when == nil {
				return missing
			}
			away := float64(d.when[0].UnixMilli() - origin.UnixMilli())
			if one && away > 0 {
				away = 0
			}
			x := max(0, math.Abs(away)-float64(offset.Milliseconds())) / float64(scale.Milliseconds())
			return []float64{math.Exp(math.Log(to) * x * x), math.Exp(math.Log(to) * x), max(0, 1-(1-to)*x)}[shape]
		}, fmt.Sprint("decay ", shape), true}
	case 4:
		s, one := rank.Gauss(fPrice, 3, 5), g.IntN(2) == 0
		if one {
			s = s.OneSided()
		}
		return scanSignal{s, func(d *record, _, _ float64) float64 {
			if d.price == nil {
				return 0
			}
			if one && d.price[0] > 3 {
				return 1
			}
			x := (d.price[0] - 3) / 5
			return math.Pow(0.5, x*x)
		}, fmt.Sprint("price near 3, one side ", one), true}
	case 5:
		return scanSignal{rank.Linear(fSizes.Largest(), 100, 500), func(d *record, _, _ float64) float64 {
			if d.sizes == nil {
				return 0
			}
			return max(0, 1-math.Abs(float64(slices.Max(d.sizes)-100))/1000)
		}, "largest size near 100", true}
	case 6:
		q := make([]float32, 11)
		for i := range q {
			q[i] = float32(g.NormFloat64())
		}
		return scanSignal{rank.Similar(fVec, q), func(d *record, _, _ float64) float64 { return cosine(q, d.vec) }, "similar", true}
	case 7:
		if at, ok := g.likeDoc(func(d *record) []float32 { return d.half }); ok {
			return scanSignal{rank.Like(fHalf, at), func(d *record, _, _ float64) float64 {
				return cosine(g.docs[at].half, d.half)
			}, fmt.Sprint("like ", at), true}
		}
	case 8:
		if at, ok := g.some(); ok {
			to := &g.docs[at]
			least := func(d *record) string { return slices.Min(d.tags) }
			return scanSignal{rank.Closest(goardex.Doc(at), rank.Level(3, fBrand, fTags.Smallest()), rank.Level(1, fBrand)),
				func(d *record, _, _ float64) float64 {
					switch {
					case d.brand == nil || to.brand == nil || d.brand[0] != to.brand[0]:
						return 0
					case len(d.tags) > 0 && len(to.tags) > 0 && least(d) == least(to):
						return 3
					}
					return 1
				}, fmt.Sprint("closest ", at), false}
		}
	case 9:
		values := map[int64]float64{0: 2, 1: 3, 2: -1, 77: 5}
		return scanSignal{rank.Lookup(fTier, values, 0.5), func(d *record, _, _ float64) float64 {
			if d.tier != nil {
				if v, ok := values[d.tier[0]]; ok {
					return v
				}
			}
			return 0.5
		}, "lookup tier", false}
	case 10:
		values := map[string]float64{"b1": 2, "b2": 7, "none": 5}
		return scanSignal{rank.Lookup(fBrand, values, 1), func(d *record, _, _ float64) float64 {
			if d.brand != nil {
				if v, ok := values[d.brand[0]]; ok {
					return v
				}
			}
			return 1
		}, "lookup brand", false}
	case 11:
		return scanSignal{rank.Func(func(m rank.Match) float64 {
			return float64(m.Doc%7) + m.Text - m.Best
		}), func(d *record, text, best float64) float64 {
			return float64(g.number(d)%7) + text - best
		}, "func", false}
	case 12, 13:
		var kids []scanSignal
		var ss []rank.Signal
		var names []string
		loose := false
		for range g.IntN(4) {
			k := g.signal(depth - 1)
			if g.IntN(2) == 0 {
				w, inner := float64(g.IntN(5)-1), k.value
				k = scanSignal{k.s.Weight(w), func(d *record, t, b float64) float64 { return w * inner(d, t, b) },
					fmt.Sprintf("%v*%s", w, k.name), k.loose}
			}
			kids, ss, names, loose = append(kids, k), append(ss, k.s), append(names, k.name), loose || k.loose
		}
		if kind == 12 {
			return scanSignal{rank.Sum(ss...), func(d *record, t, b float64) float64 {
				v := 0.0
				for _, k := range kids {
					v += k.value(d, t, b)
				}
				return v
			}, "sum(" + strings.Join(names, ", ") + ")", loose}
		}
		return scanSignal{rank.Product(ss...), func(d *record, t, b float64) float64 {
			v := 1.0
			for _, k := range kids {
				v *= k.value(d, t, b)
			}
			return v
		}, "product(" + strings.Join(names, ", ") + ")", loose}
	}
	return scanSignal{rank.Sum(), func(*record, float64, float64) float64 { return 0 }, "nothing", false}
}

func (g *generator) number(d *record) int {
	return g.at(d.id)
}

type scanOrder struct {
	o       goardex.Order
	compare func(a, b *record) int // nil for the score
	name    string
}

func optional[T cmp.Ordered](a, b []T, sign int) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	return sign * cmp.Compare(a[0], b[0])
}

func (g *generator) order() scanOrder {
	if g.IntN(4) == 0 {
		return g.nearest()
	}
	largest := func(v []int64) []int64 {
		if v == nil {
			return nil
		}
		return []int64{slices.Max(v)}
	}
	smallest := func(v []int64) []int64 {
		if v == nil {
			return nil
		}
		return []int64{slices.Min(v)}
	}
	return []scanOrder{
		{fBrand.Ascending(), func(a, b *record) int { return optional(a.brand, b.brand, 1) }, "brand"},
		{fTier.Descending(), func(a, b *record) int { return optional(a.tier, b.tier, -1) }, "tier descending"},
		{fPrice.Descending(), func(a, b *record) int { return optional(a.price, b.price, -1) }, "price descending"},
		{fSizes.Largest().Ascending(), func(a, b *record) int { return optional(largest(a.sizes), largest(b.sizes), 1) }, "largest size"},
		{fID.Descending(), func(a, b *record) int { return cmp.Compare(b.id, a.id) }, "id descending"},
		{fID.Ascending(), func(a, b *record) int { return cmp.Compare(a.id, b.id) }, "id"},
		{fBrand.Descending(), func(a, b *record) int { return optional(a.brand, b.brand, -1) }, "brand descending"},
		{fSizes.Smallest().Descending(), func(a, b *record) int { return optional(smallest(a.sizes), smallest(b.sizes), -1) }, "smallest size descending"},
	}[g.IntN(8)]
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-6*(1+math.Abs(a)+math.Abs(b)) }

func TestSearchAgainstScan(t *testing.T) {
	rounds, searches := 25, 200
	if testing.Short() || raceDetector { // which makes it ten times as slow
		rounds = 10
	}
	var matched atomic.Int64
	t.Run("seeds", func(t *testing.T) {
		for seed := range uint64(rounds) {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				matched.Add(int64(searchAgainstScan(t, seed, searches)))
			})
		}
	})
	if n := matched.Load(); n < 10000 {
		t.Errorf("only %d matches, too few to test much", n)
	}
}

func searchAgainstScan(t *testing.T, seed uint64, searches int) (matched int) {
	ctx := context.Background()
	r := rand.New(rand.NewPCG(seed, 1))
	made := newCorpus
	if seed%5 >= 2 {
		made = newSegments
	}
	c := made(t, r, []int{0, 1, 2, 17, 300, 900}[r.IntN(6)])
	if err := c.ix.Verify(); err != nil {
		t.Fatalf("seed %d: %v", seed, err)
	}
	goardex.SkipFrom(c.ix, []uint64{0, math.MaxUint64}[seed%2])
	goardex.SetCost(c.ix, []uint32{0, math.MaxUint32}[seed/2%2])
	s := c.ix.NewSearcher()
	for i := range searches {
		g := &generator{r, c, goardex.BM25{K1: 1.2, B: 0.75}}
		q, f := g.query(3), g.filter(2)
		if r.IntN(3) == 0 { // the kind of query that can skip
			q = g.words3()
		}
		if r.IntN(4) == 0 {
			f = scanFilter{goardex.Filter{}, func(*record) bool { return true }, "zero"}
		}
		req := goardex.Request{Query: q.q, Filter: f.f, Limit: r.IntN(40), Offset: r.IntN(10)}
		if r.IntN(4) == 0 {
			g.bm = goardex.BM25{K1: r.Float64() * 3, B: r.Float64()}
			req.BM25 = &g.bm
		}
		where := fmt.Sprintf("seed %d search %d: %s | %s", seed, i, q.name, f.name)
		before, choices := f, []scanChoice(nil)
		for range r.IntN(4) * r.IntN(2) {
			k := g.choice()
			choices, req.Refine = append(choices, k), append(req.Refine, k.f)
			where += " | chosen " + k.name
			last := f
			f = scanFilter{goardex.And(last.f, k.f), func(d *record) bool { return last.pass(d) && k.pass(d) }, ""}
		}
		var tallies []scanTally
		for range r.IntN(4) {
			k := g.tally()
			tallies, req.Tally = append(tallies, k), append(req.Tally, k.t)
			where += " | " + k.name
		}

		type hit struct {
			doc         int
			score, text float64
		}
		var want []hit
		best := 0.0
		for j := range c.docs {
			if d := &c.docs[j]; !d.gone && q.match(d) && f.pass(d) {
				h := hit{doc: j}
				q.add(d, 1, &h.text)
				h.score = h.text
				want = append(want, h)
				best = max(best, h.text)
			}
		}
		loose := false
		if r.IntN(3) > 0 {
			sig := g.signal(2)
			req.Rank, loose = sig.s, sig.loose
			where += " | " + sig.name
			for j := range want {
				want[j].score = sig.value(&c.docs[want[j].doc], want[j].text, best)
			}
		}
		var orders []scanOrder
		for range r.IntN(3) * r.IntN(2) {
			o := g.order()
			if r.IntN(3) == 0 && !loose { // two sums of a loose signal can be in either order
				o = scanOrder{goardex.ByScore(), nil, "score"}
			}
			orders, req.Sort = append(orders, o), append(req.Sort, o.o)
			where += " | by " + o.name
		}
		slices.SortFunc(want, func(a, b hit) int {
			x, y := &c.docs[a.doc], &c.docs[b.doc]
			if len(orders) == 0 {
				if c := cmp.Compare(b.score, a.score); c != 0 {
					return c
				}
			}
			for _, o := range orders {
				if o.compare == nil {
					if c := cmp.Compare(b.score, a.score); c != 0 {
						return c
					}
					continue
				}
				if c := o.compare(x, y); c != 0 {
					return c
				}
			}
			return cmp.Compare(x.id, y.id)
		})
		matched += len(want)

		var got *goardex.Results
		var err error
		if r.IntN(2) == 0 {
			got, err = s.Search(ctx, req)
		} else {
			got, err = c.ix.Search(ctx, req)
		}
		if err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		if got.Total != len(want) || got.BestText != best {
			t.Fatalf("%s: total %d, best %v; want %d, %v", where, got.Total, got.BestText, len(want), best)
		}
		if len(got.Tallies) != len(tallies) {
			t.Fatalf("%s: %d tallies, want %d", where, len(got.Tallies), len(tallies))
		}
		for j, k := range tallies {
			if want := g.count(k, q, before, choices); !reflect.DeepEqual(got.Tallies[j], want) {
				t.Fatalf("%s: tally %d is %+v, want %+v", where, j, got.Tallies[j], want)
			}
		}
		req.NoTotal = true
		hits := slices.Clone(got.Hits)
		less, err := s.Search(ctx, req)
		if err != nil || less.Total != 0 || less.BestText != 0 || !slices.Equal(less.Hits, hits) {
			t.Fatalf("%s: without a total %+v, %v; want %+v", where, less, err, hits)
		}
		got = &goardex.Results{Hits: hits}
		page := want[min(req.Offset, len(want)):]
		page = page[:min(req.Limit, len(page))]
		if len(got.Hits) != len(page) {
			t.Fatalf("%s: %d hits, want %d", where, len(got.Hits), len(page))
		}
		values := map[int]hit{}
		for _, h := range want {
			values[h.doc] = h
		}
		for j, h := range got.Hits {
			own := values[int(h.Doc)]
			ok := int(h.Doc) == page[j].doc && h.Score == own.score && h.Text == own.text
			if loose && len(orders) == 0 {
				ok = near(h.Score, page[j].score) && near(h.Score, own.score) && h.Text == own.text
			} else if loose {
				ok = int(h.Doc) == page[j].doc && near(h.Score, own.score) && h.Text == own.text
			}
			if !ok {
				t.Fatalf("%s: hit %d is %+v, want %+v (its own is %+v)", where, j, h, page[j], own)
			}
		}

		set, err := s.Matches(ctx, nil, q.q, f.f)
		if err != nil || int(set.Count()) != len(want) {
			t.Fatalf("%s: Matches gives %v, %v; want %d", where, set.Count(), err, len(want))
		}
		for _, h := range want {
			if !set.Contains(uint32(h.doc)) {
				t.Fatalf("%s: Matches lacks %d", where, h.doc)
			}
		}
		if n, err := s.Count(ctx, q.q, f.f); err != nil || n != len(want) {
			t.Fatalf("%s: Count gives %v, %v; want %d", where, n, err, len(want))
		}
		if len(c.docs) > 0 {
			d := r.IntN(len(c.docs))
			e, err := s.Explain(ctx, req, goardex.Doc(d))
			if c.docs[d].gone {
				if !errors.Is(err, goardex.ErrNoDocument) {
					t.Fatalf("%s: explaining a deleted document: %v", where, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s: explain: %v", where, err)
			}
			own, ok := values[d]
			if e.Match != ok || !near(e.Value, own.score) {
				t.Fatalf("%s: explain %d gives %+v, want %v %+v", where, d, e, ok, own)
			}
			for _, h := range got.Hits {
				if int(h.Doc) == d && h.Score != e.Value { // to the last digit
					t.Fatalf("%s: explain %d gives %v, but it was found with %v", where, d, e.Value, h.Score)
				}
			}
		}
	}
	return matched
}

func TestColumns(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	for name, made := range map[string]func(testing.TB, *rand.Rand, int) *corpus{"one file": newCorpus, "several": newSegments} {
		t.Run(name, func(t *testing.T) { testColumns(t, made(t, r, 400)) })
	}
}

func testColumns(t *testing.T, c *corpus) {
	columns := func() (err error) {
		title := func(e error) { err = errors.Join(err, e) }
		id, e := fID.Column(c.ix)
		title(e)
		tags, e := fTags.Column(c.ix)
		title(e)
		sizes, e := fSizes.Column(c.ix)
		title(e)
		price, e := fPrice.Column(c.ix)
		title(e)
		when, e := fWhen.Column(c.ix)
		title(e)
		open, e := fOpen.Column(c.ix)
		title(e)
		vec, e := fVec.Column(c.ix)
		title(e)
		half, e := fHalf.Column(c.ix)
		title(e)
		card, e := fCard.Column(c.ix)
		title(e)
		if err != nil {
			return err
		}
		for i := range c.docs {
			d, n := &c.docs[i], goardex.Doc(i)
			if d.gone {
				if v, ok := id.At(n); ok {
					t.Fatalf("deleted document %d is %q", i, v)
				}
				continue
			}
			if at, err := c.ix.Lookup(d.id); err != nil || at != n {
				t.Fatalf("Lookup(%q) = %d, %v", d.id, at, err)
			}
			if v, ok := id.At(n); !ok || v != d.id {
				t.Fatalf("id %d is %q", i, v)
			}
			sorted := slices.Clone(d.tags)
			slices.Sort(sorted)
			if got := slices.Collect(tags.All(n)); !slices.Equal(got, slices.Compact(sorted)) {
				t.Fatalf("tags %d are %q, want %q", i, got, sorted)
			}
			numbers := slices.Clone(d.sizes)
			slices.Sort(numbers)
			if got := slices.Collect(sizes.All(n)); !slices.Equal(got, slices.Compact(numbers)) {
				t.Fatalf("sizes %d are %v, want %v", i, got, numbers)
			}
			if v, ok := sizes.At(n); ok != (d.sizes != nil) || ok && v != numbers[0] {
				t.Fatalf("size %d is %v, %v", i, v, ok)
			}
			if v, ok := price.At(n); ok != (d.price != nil) || ok && v != d.price[0] {
				t.Fatalf("price %d is %v, %v", i, v, ok)
			}
			if v, ok := when.At(n); ok != (d.when != nil) || ok && !v.Equal(d.when[0].Truncate(time.Millisecond)) {
				t.Fatalf("time %d is %v, %v, want %v", i, v, ok, d.when)
			}
			if v, ok := open.At(n); ok != (d.open != nil) || ok && v != d.open[0] {
				t.Fatalf("open %d is %v, %v", i, v, ok)
			}
			if v, ok := vec.At(n); ok != (d.vec != nil) || !slices.Equal(v, d.vec) {
				t.Fatalf("vector %d is %v, %v", i, v, ok)
			}
			v, ok := half.At(n)
			if ok != (d.half != nil) {
				t.Fatalf("half vector %d: %v", i, ok)
			}
			for j := range v {
				if math.Abs(float64(v[j]-d.half[j])) > math.Abs(float64(d.half[j]))/(1<<21) {
					t.Fatalf("half vector %d is %v, want %v", i, v, d.half)
				}
			}
			if v, ok := card.At(n); ok != (d.card != nil) || !bytes.Equal(v, d.card) || cap(v) != len(v) {
				t.Fatalf("card %d is %q, %v", i, v, ok)
			}
		}
		if _, ok := id.At(c.ix.End()); ok {
			t.Error("a value after the last document")
		}
		for v := range id.All(c.ix.End()) {
			t.Errorf("%q after the last document", v)
		}
		for i := range c.docs {
			for v := range sizes.All(goardex.Doc(i)) { // a caller can stop at the first
				if v != slices.Min(c.docs[i].sizes) {
					t.Errorf("the first size of %d is %d", i, v)
				}
				break
			}
		}
		return nil
	}
	if err := columns(); err != nil {
		t.Fatal(err)
	}
	counts, err := fTags.Counts(c.ix)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	for _, d := range c.docs {
		for i, x := range d.tags {
			if !d.gone && !slices.Contains(d.tags[:i], x) {
				want[x]++
			}
		}
	}
	for _, x := range counts {
		if want[x.Value] != x.Docs {
			t.Errorf("%q is in %d documents, want %d", x.Value, x.Docs, want[x.Value])
		}
	}
	if len(counts) != len(want) {
		t.Errorf("%d values, want %d", len(counts), len(want))
	}
}
