// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"reflect"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/expr"
	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
)

// Signal is a number for each document, to rank by. Package rank makes them.
// A Decay of that package is one too.
type Signal interface {
	// Weight returns the signal multiplied by w, which is finite. With a weight
	// of 0 it is 0, and is not worked out.
	Weight(w float64) Signal
	node() expr.Node
}

type signal expr.Node

func (s signal) Weight(w float64) Signal {
	s.Factor *= w
	return s
}

func (s signal) node() expr.Node { return expr.Node(s) }

func init() {
	inside.Signal = func(n expr.Node) any { return signal(n) }
	inside.Node = nodeOf
}

// nodeOf returns what is in a signal. If that is nothing, such as nil or an empty Decay, a
// search says so.
func nodeOf(s any) expr.Node {
	if s == nil || reflect.ValueOf(s).IsZero() {
		return expr.Node{Op: expr.Lookup, Factor: 1}
	}
	return s.(Signal).node()
}

// Request is one search. A document is a match if Query matches it, and Filter and
// every one of Refine admit it.
type Request struct {
	Query  Query
	Filter Filter
	// Refine is what somebody has chosen in lists of filters, one entry for each
	// list. A match passes all of them, as it does Filter.
	Refine []Filter
	// Tally asks for the numbers beside those lists. Each leaves out the entries
	// of Refine that ask about its field, alone or among others, so it says what
	// another choice there would find.
	Tally []Tally

	// Rank gives each match its score. If it is nil, that is Query's score.
	Rank Signal
	// Sort puts matches in order of these, one after another, in place of their
	// score. Rank still gives each its score, and [ByScore] can be one of them.
	Sort []Order

	// Offset and Limit choose the part of the ordered matches to return. A
	// Limit of 0 returns none, and still counts them.
	Offset, Limit int

	// BM25 changes how text is scored. Nil means K1 of 1.2 and B of 0.75.
	BM25 *BM25

	// NoTotal says that the caller does not need Total and BestText, which are
	// then 0. Some searches are faster without them.
	NoTotal bool
}

// BM25 holds the two numbers of the BM25 formula. K1, from 0 to 1e100, is how much a
// word's repeats count, and B, from 0 to 1, how much a long text counts against it.
type BM25 struct{ K1, B float64 }

// Order is something to sort by, and a direction. Fields make them, with
// Ascending and Descending, or Nearest, and missing values always come last.
type Order struct {
	field      Field
	descending bool
	score      bool
	near       *LatLon
}

// ByScore puts the best score first. Put it before a field to say how equal
// scores are ordered.
func ByScore() Order { return Order{score: true} }

// Results are the best matches, best first. Equal ones are in order of their
// keys, or of their numbers if the index has no key.
type Results struct {
	Hits []Hit
	// Total is how many documents matched.
	Total int
	// BestText is the best score that Query gave any match.
	BestText float64
	// Tallies answers Request.Tally, in the same order. It is the caller's to keep.
	Tallies []Tallied
}

// Hit is one match.
type Hit struct {
	Doc Doc
	// Score is Rank's value, or Query's score without one.
	Score float64
	// Text is Query's score.
	Text float64
}

// Search is [Searcher.Search] with results that the caller can keep.
func (ix *Index) Search(ctx context.Context, r Request) (*Results, error) {
	s, ok := ix.searchers.Get().(*Searcher)
	if !ok {
		s = ix.NewSearcher()
	}
	defer ix.searchers.Put(s)
	res, err := s.Search(ctx, r)
	if err != nil {
		return nil, err
	}
	kept := *res
	kept.Hits = slices.Clone(res.Hits)
	return &kept, nil
}

// NewSearcher returns a Searcher for one goroutine to use again and again. It
// reuses its memory, so it soon needs little more.
func (ix *Index) NewSearcher() *Searcher {
	s := &Searcher{}
	s.scorer.ix, s.ranker.ix = ix, ix
	s.parts = []*Searcher{s}
	if ix.segments != nil {
		s.parts = nil
		for _, segment := range ix.segments {
			s.parts = append(s.parts, segment.NewSearcher())
		}
	}
	s.found = make([]found, len(s.parts))
	return s
}

// Searcher does one search at a time.
type Searcher struct {
	scorer
	parts   []*Searcher // one for each of the index's files, or only itself
	found   []found     // by each of them
	ranker  ranker
	rank    expr.Node
	docs    [blockSize]uint32
	texts   [blockSize]float64
	scores  [blockSize]float64
	orders  []order
	near    int // the first of orders that needs a distance, or -1
	keys    *column
	skip    *skipper
	top     []candidate
	results Results
	asked   *goaring.Bitmap // what the query matches, if it is not flat
	looked  int             // how many of lists are the query's, if it is flat
	tallied []uint32
	pair    [2]entry // to compare words of two files
}

// found is what a search has found out about one file.
type found struct {
	matches  *goaring.Bitmap // nil if the search did not have to find them all
	rank     *part
	skipping bool
	total    int
	next     int // how many of the best are in the results
}

// order is an [Order], ready to compare.
type order struct {
	col        *column // nil for the score
	words      *words  // of a keyword or key
	pick       pick
	descending bool
	near       bool
	center     globe.Center // if near
}

// candidate is a match that may be among the best.
type candidate struct {
	doc, key    uint32
	score, text float64
	far         float64 // its distance, for the first order that needs one
}

// release forgets what belongs to the caller, such as a function to rank by, because a
// Searcher can wait long for its next search.
func (s *Searcher) release() {
	for i, p := range s.parts {
		s.found[i] = found{}
		p.asked, p.rank = nil, expr.Node{}
		for _, x := range p.ranker.parts[:p.ranker.used] {
			x.node = nil
		}
		clear(p.states)
		clear(p.many[:cap(p.many)])
		clear(p.sets[:cap(p.sets)])
	}
}

// Search returns the best matches. They are valid until the next call. If ctx
// ends first, Search returns its error.
func (s *Searcher) Search(ctx context.Context, r Request) (*Results, error) {
	defer s.release()
	if err := s.search(ctx, r.refined()); err != nil {
		return nil, err
	}
	if len(r.Tally) > 0 {
		for i, p := range s.parts {
			tallies, err := p.tally(ctx, r, s.found[i].matches)
			if err != nil {
				return nil, err
			}
			s.results.Tallies = joinTallies(s.results.Tallies, tallies)
		}
		if s.scorer.ix.segments != nil {
			for i, t := range r.Tally {
				s.results.Tallies[i].cut(r, t)
			}
		}
	}
	return &s.results, nil
}

// search puts its answer in s.results. Each step is done for every file before the
// next begins, because that needs what the last found out about all of them.
func (s *Searcher) search(ctx context.Context, r Request) error {
	if err := begin(ctx, r, s.parts, s.found); err != nil {
		return err
	}
	total, best, skipping := 0, 0.0, false
	for i, p := range s.parts {
		f := &s.found[i]
		if err := p.prepare(ctx, r, f); err != nil {
			return err
		}
		total, best, skipping = total+f.total, max(best, p.ranker.best), skipping || f.skipping
	}
	want := 0
	if skipping {
		want = r.Offset + r.Limit // total may not be known
	} else if r.Offset < total && r.Limit > 0 {
		want = r.Offset + min(r.Limit, total-r.Offset)
	}
	for i, p := range s.parts {
		p.ranker.best = best
		if err := p.collect(ctx, r, &s.found[i], want); err != nil {
			return err
		}
		slices.SortFunc(p.top, p.compare)
	}
	for _, p := range s.parts {
		best = max(best, p.ranker.best)
	}
	s.results = Results{Hits: s.results.Hits[:0]}
	if !r.NoTotal {
		s.results.Total, s.results.BestText = total, best
	}
	for at := range want {
		if at%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		p, c, err := s.next()
		if p == nil || err != nil {
			return err
		}
		if at >= r.Offset {
			s.results.Hits = append(s.results.Hits, Hit{Doc(p.scorer.ix.first + c.doc), c.score, c.text})
		}
	}
	return ctx.Err()
}

// begin starts a search in every file, and adds up in how many documents its words are.
func begin(ctx context.Context, r Request, parts []*Searcher, all []found) (err error) {
	for i, p := range parts {
		all[i] = found{}
		if all[i].matches, all[i].rank, err = p.start(ctx, r); err != nil {
			return err
		}
	}
	first := parts[0].counted
	for _, p := range parts[1:] {
		for i := range first {
			first[i].df += p.counted[i].df
		}
	}
	for _, p := range parts[1:] {
		copy(p.counted, first)
	}
	return nil
}

// prepare finds the best text score of the matches, if that is needed, and gets
// skipping ready if it can answer the search.
func (s *Searcher) prepare(ctx context.Context, r Request, f *found) error {
	s.ranker.best = 0
	skip, err := s.canSkip(r, f.rank, f.matches)
	if skip {
		if err := s.prepareSkipping(ctx, r, f); f.skipping || err != nil {
			return err
		}
	}
	if f.matches == nil && err == nil {
		f.matches, err = s.join(nil, r.Filter)
	}
	if err != nil {
		return err
	}
	f.total = int(f.matches.Count())
	return s.scoreText(ctx, r.Query, f.matches)
}

// collect puts the best matches in s.top.
func (s *Searcher) collect(ctx context.Context, r Request, f *found, want int) error {
	s.top = s.top[:0]
	if f.skipping {
		return s.collectSkipping(ctx)
	}
	matches, rank := f.matches, f.rank
	want = min(want, f.total)
	if want == 0 && rank == nil {
		return nil
	}
	if rank == nil && r.Query.node == nil && len(s.orders) > 0 && s.orders[0].simple() {
		return s.offerByColumn(ctx, matches, want)
	}
	for c := matches.Cursor(); ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := c.Fill(s.docs[:])
		if err := s.offerBatch(rank, n, want); err != nil {
			return err
		}
		if n < len(s.docs) {
			return nil
		}
	}
}

// offerBatch ranks the first n documents in s.docs and keeps the best.
func (s *Searcher) offerBatch(rank *part, n, want int) error {
	docs, scores := s.docs[:n], s.scores[:n]
	s.gather(docs)
	if rank == nil {
		copy(scores, s.texts[:n])
	} else {
		s.ranker.eval(rank, 0, docs, s.texts[:n], scores)
	}
	for i, d := range docs {
		if v := scores[i]; v-v != 0 {
			return badScore(Doc(s.scorer.ix.first+d), v)
		}
		s.offer(candidate{doc: d, score: scores[i], text: s.texts[i]}, want)
	}
	return nil
}

func badScore(doc Doc, v float64) error {
	return fmt.Errorf("goardex: document %d has a score of %v", doc, v)
}

// simple reports whether every document has one whole number to order by.
func (o *order) simple() bool {
	return o.col != nil && o.col.offsets.w == 0 && o.col.present == nil && !o.col.kind.wide()
}

// offerByColumn offers the matches whose number in the first order, which is
// simple, can still be among the best.
func (s *Searcher) offerByColumn(ctx context.Context, matches *goaring.Bitmap, want int) error {
	values := s.orders[0].col.values
	flip := uint64(0) // makes the best number the largest
	if !s.orders[0].descending {
		flip = math.MaxUint64
	}
	least := uint64(0)
	if matches.Count() >= uint64(s.scorer.ix.n)/16 {
		return s.offerByWords(ctx, matches, want, flip)
	}
	for c := matches.Cursor(); ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := c.Fill(s.docs[:])
		for _, d := range s.docs[:n] {
			if values.at(int(d))^flip < least {
				continue
			}
			s.offer(candidate{doc: d}, want)
			if len(s.top) == want {
				least = values.at(int(s.top[0].doc)) ^ flip
			}
		}
		if n < len(s.docs) {
			return nil
		}
	}
}

// offerByWords is offerByColumn for many matches. It looks at 64 documents at a time, of
// which few are still among the best.
func (s *Searcher) offerByWords(ctx context.Context, matches *goaring.Bitmap, want int, flip uint64) error {
	values := s.orders[0].col.values
	s.members = matches.AppendWords(s.members[:0])
	first, span := uint64(0), uint64(math.MaxUint64) // the numbers that can still be among the best
	for i, w := range s.members {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if len(s.top) == want && 64*i+64 <= int(s.scorer.ix.n) {
			w &= values.within(i, first, span)
		}
		for ; w != 0; w &= w - 1 {
			d := uint32(64*i + bits.TrailingZeros64(w))
			s.offer(candidate{doc: d}, want)
			if len(s.top) == want {
				if last := values.at(int(s.top[0].doc)); flip == 0 {
					first, span = last, math.MaxUint64-last
				} else {
					span = last
				}
			}
		}
	}
	return nil
}

// start checks a request and gets its order and ranking ready. It finds the
// matches, unless the query is flat. Then it only looks up the words.
func (s *Searcher) start(ctx context.Context, r Request) (*goaring.Bitmap, *part, error) {
	if r.Offset < 0 || r.Limit < 0 {
		return nil, nil, errors.New("goardex: a negative Offset or Limit")
	}
	s.bm25 = defaultBM25
	if r.BM25 != nil {
		s.bm25 = *r.BM25
	}
	if !(s.bm25.K1 >= 0 && s.bm25.K1 <= huge) || !(s.bm25.B >= 0 && s.bm25.B <= 1) {
		return nil, nil, errors.New("goardex: BM25 needs a K1 from 0 to 1e100 and a B from 0 to 1")
	}
	if err := s.order(r.Sort); err != nil {
		return nil, nil, err
	}
	var matches *goaring.Bitmap
	var err error
	if r.Query.flat() {
		err = s.look(ctx, r.Query)
	} else {
		matches, err = s.match(ctx, nil, r.Query, r.Filter)
	}
	if err != nil || r.Rank == nil {
		return matches, nil, err
	}
	s.rank = nodeOf(r.Rank)
	s.ranker.used = 0
	rank, err := s.ranker.compile(&s.rank)
	return matches, rank, err
}

// scoreText works out the text scores of the matches, and the best.
func (s *Searcher) scoreText(ctx context.Context, q Query, matches *goaring.Bitmap) error {
	s.ranker.best = 0
	if q.node == nil {
		s.scorer.text = s.scorer.text[:0]
		return nil
	}
	if err := s.run(ctx, q, matches); err != nil {
		return err
	}
	best := 0.0
	s.each(matches, func(d uint32) { best = max(best, s.scorer.text[d]) })
	if best-best != 0 {
		return fmt.Errorf("goardex: a text score of %v", best)
	}
	s.ranker.best = best
	return nil
}

// match finds the documents that q matches and f admits. If it has to make a
// new set, it can put that in dst, unless dst is nil.
func (s *Searcher) match(ctx context.Context, dst *goaring.Bitmap, q Query, f Filter) (*goaring.Bitmap, error) {
	if q.flat() {
		if err := s.look(ctx, q); err != nil {
			return nil, err
		}
		return s.join(dst, f)
	}
	s.reset()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	matches, err := s.query(q, true)
	if err != nil {
		return nil, err
	}
	s.asked = matches
	admitted, err := s.filter(f, matches)
	if err != nil {
		return nil, err
	}
	return s.and(s.and(matches, admitted), s.scorer.ix.live), ctx.Err()
}

// look looks up the words of a flat query, which are then all of s.lists.
func (s *Searcher) look(ctx context.Context, q Query) error {
	s.reset()
	if err := ctx.Err(); err != nil {
		return err
	}
	if q.plain() {
		_, err := s.query(q, false)
		s.looked = len(s.lists)
		return err
	}
	if q.node.err != nil {
		return q.node.err
	}
	s.states = append(s.states, state{})
	for _, k := range q.node.kids {
		if _, err := s.query(k, false); err != nil {
			return err
		}
	}
	s.states[0].hi, s.states[0].next = len(s.lists), len(s.states)
	s.looked = len(s.lists)
	return nil
}

// join finds the documents in any of s.lists that f admits.
func (s *Searcher) join(dst *goaring.Bitmap, f Filter) (*goaring.Bitmap, error) {
	lists, live := s.lists, s.scorer.ix.live
	if f.ranges() {
		matches := s.union(nil, lists, nil, live)
		admitted, err := s.filter(f, matches)
		if err != nil {
			return nil, err
		}
		return s.and(matches, admitted), nil
	}
	admitted, err := s.filter(f, live)
	if err != nil {
		return nil, err
	}
	return s.union(dst, lists, nil, s.and(admitted, live)), nil
}

func (s *Searcher) gather(docs []uint32) {
	if len(s.scorer.text) == 0 {
		clear(s.texts[:len(docs)])
		return
	}
	for i, d := range docs {
		s.texts[i] = s.scorer.text[d]
	}
}

func (s *Searcher) order(orders []Order) error {
	s.orders, s.keys, s.near = s.orders[:0], nil, -1
	for _, o := range orders {
		if o.score {
			s.orders = append(s.orders, order{})
			continue
		}
		if o.field == nil {
			return errors.New("goardex: an empty Order")
		}
		spec := o.field.spec()
		fd, err := s.scorer.ix.use(spec)
		if err != nil {
			return err
		}
		if err := fd.single(spec.pick); err != nil {
			return fieldError(fd, err)
		}
		next := order{col: fd.column, words: fd.words, pick: spec.pick, descending: o.descending, near: o.near != nil}
		if next.near {
			p, err := o.near.place()
			if err != nil {
				return fieldError(fd, err)
			}
			next.center = p.Center()
			if s.near < 0 {
				s.near = len(s.orders)
			}
		}
		s.orders = append(s.orders, next)
	}
	if key := s.scorer.ix.key; key != nil {
		if !key.here {
			return fieldError(key, ErrOtherFile)
		}
		if err := key.column.ready(); err != nil {
			return fieldError(key, err)
		}
		s.keys = key.column
	}
	return nil
}

// compare puts the better of two candidates first.
func (s *Searcher) compare(a, b candidate) int {
	if len(s.orders) == 0 && a.score != b.score {
		return cmp.Compare(b.score, a.score)
	}
	for i := range s.orders {
		o := &s.orders[i]
		if o.col == nil {
			if a.score != b.score {
				return cmp.Compare(b.score, a.score)
			}
			continue
		}
		if o.near {
			x, y := a.far, b.far
			if i != s.near {
				x, y = o.col.distance(&o.center, a.doc), o.col.distance(&o.center, b.doc)
			}
			if x != y {
				return cmp.Compare(x, y)
			}
			continue
		}
		x, okX := o.col.one(a.doc, o.pick)
		y, okY := o.col.one(b.doc, o.pick)
		switch {
		case okX && okY:
			if c := o.col.compare(x, y); c != 0 {
				if o.descending {
					return -c
				}
				return c
			}
		case okX:
			return -1
		case okY:
			return 1
		}
	}
	return cmp.Or(cmp.Compare(a.key, b.key), cmp.Compare(a.doc, b.doc))
}

// offer keeps c if it is among the best so many. s.top is a heap with the worst
// of them first.
func (s *Searcher) offer(c candidate, want int) {
	byScore := len(s.orders) == 0 || s.orders[0].col == nil
	if byScore && len(s.top) == want && want > 0 && c.score < s.top[0].score {
		return
	}
	if s.keys != nil {
		c.key = uint32(s.keys.values.at(int(c.doc)))
	}
	if s.near >= 0 {
		o := &s.orders[s.near]
		c.far = o.col.distance(&o.center, c.doc)
	}
	if len(s.top) < want {
		s.top = append(s.top, c)
		for i := len(s.top) - 1; i > 0; {
			up := (i - 1) / 2
			if s.compare(s.top[i], s.top[up]) <= 0 {
				break
			}
			s.top[i], s.top[up] = s.top[up], s.top[i]
			i = up
		}
		return
	}
	if want == 0 || s.compare(c, s.top[0]) >= 0 {
		return
	}
	s.top[0] = c
	for i := 0; ; {
		worst := i
		for k := 2*i + 1; k <= 2*i+2 && k < len(s.top); k++ {
			if s.compare(s.top[k], s.top[worst]) > 0 {
				worst = k
			}
		}
		if worst == i {
			return
		}
		s.top[i], s.top[worst] = s.top[worst], s.top[i]
		i = worst
	}
}

// Matches puts every match of q that f admits into dst, or into a new Bitmap if
// dst is nil.
func (s *Searcher) Matches(ctx context.Context, dst *goaring.Bitmap, q Query, f Filter) (*goaring.Bitmap, error) {
	defer s.release()
	if dst == nil {
		dst = new(goaring.Bitmap)
	}
	if s.scorer.ix.segments != nil {
		return s.joinMatches(ctx, dst, q, f)
	}
	set, err := s.parts[0].match(ctx, dst, q, f)
	if err = cmp.Or(err, ctx.Err()); err != nil {
		return nil, err
	}
	if set == dst {
		return dst, nil
	}
	return goaring.Or(dst, set, none), nil
}

// Count returns how many matches of q f admits.
func (s *Searcher) Count(ctx context.Context, q Query, f Filter) (int, error) {
	defer s.release()
	total := 0
	for _, p := range s.parts {
		if q.flat() && f.node == nil {
			if err := p.look(ctx, q); err != nil {
				return 0, err
			}
			total += int(p.countLists(p.lists))
			continue
		}
		set, err := p.match(ctx, nil, q, f)
		if err != nil {
			return 0, err
		}
		total += int(set.Count())
	}
	return total, ctx.Err()
}
