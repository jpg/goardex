// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"cmp"
	"context"
	"math"
	"math/bits"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/expr"
)

// Most of a search's matches cannot be among the best, and Peaks lets a search
// pass over them. It goes through the documents a window at a time. The words
// that could not lift a document into the best even together are set aside
// there, and the scores of the others are added up. Only a document that could
// still get in is then looked up in the words set aside. The results are the
// same, to the last digit, as those of scoring every match.
//
// If a query wants every word, its matches are known before any is scored. Then
// the search goes through them, and passes over those in blocks whose peaks are
// too low together.

const (
	windowBits = 14
	windowSize = 1 << windowBits
	maxRuns    = 64
	maxSkipped = 1000  // the most results to skip for
	huge       = 1e100 // scores below this cannot overflow
)

// leastToSkip is the least matches for which skipping is worth its start. An Index has
// its own, so that a test can set it to 0, for skipping whenever that is possible.
const leastToSkip = 1000

// run is one word of a search that skips.
type run struct {
	set        *goaring.Bitmap
	counts     array // each less 1
	lengths    array
	f          factors
	lift       float64 // the most that a score is above what Peaks says, as a factor
	last, most []byte
	blocks     int
	size       int // documents in all

	at     int     // the first block that ends in the window or after it, or a later one that score has reached
	next   int     // the first block that ends with the window's last document or after it
	bound  float64 // the most the word adds in the window
	after  float64 // for a query that wants every word: the most that the words after it add
	cursor goaring.Cursor
	loaded int // the block that docs holds
	n      int
	place  goaring.Cursor // for a query that wants every word, like value
	value  float64        // the score of the document in hand
	docs   [perPeak]uint32
	aside  bool               // the word cannot lift a document of the window into the best by itself
	values [blockSize]float64 // if it is aside: its scores for the documents that wait
	small  [10]byte           // last, most and counts of a word with one block
}

func (r *run) end(block int) uint32 { return le.Uint32(r.last[4*block:]) }

func (r *run) peak(block int) float64 {
	return r.f.scale * r.lift * float64(le.Uint16(r.most[2*block:])) / peakTop
}

func (r *run) score(at int, doc uint32) float64 {
	return r.f.score(r.counts.at(at)+1, r.lengths.at(int(doc)))
}

// group is one of the queries that a search for every word is made of.
type group struct {
	runs   []*run          // the ones that say most first
	set    *goaring.Bitmap // its matches
	size   uint64
	lo, hi int // its words in runs of the skipper
}

// skipper holds what a Searcher needs to skip.
type skipper struct {
	runs     []*run
	order    []*run
	groups   []group // only if every word is wanted, the smallest first
	damaged  bool
	searches int // answered; tests read it

	// Scores in the window, and which places have one. A bit of some is set if
	// that word of mask is not 0.
	sums [windowSize]float64
	mask [windowSize / 64]uint64
	some [windowSize / 64 / 64]uint64

	within   *goaring.Bitmap // nil for every document
	members  []uint64        // within as bits, for a search without groups
	bitsOf   *goaring.Bitmap // the set that members was made from
	few      bool            // within has few of the documents
	want     int
	rank     *part
	a, b     float64 // a score is at most a*text + b
	least    float64 // the text score of a document known to be among the best
	best     float64 // the best text score so far
	onlyBest bool    // look for that alone
	alsoBest bool    // look for that too

	// Documents wait here, so that many are looked up in one word before the next. part is
	// the text score of each so far, and place where it is in the values of the words.
	waiting     int
	limit       int // how many wait at most
	docs        [blockSize]uint32
	part        [blockSize]float64
	place       [blockSize]uint8
	most, ranks [blockSize]float64
}

// slack allows for the rounding of sums that are made in another order.
const slack = 1 + 1e-9

// flat reports whether a query matches whatever is in any of its lists.
func (q Query) flat() bool {
	if q.node == nil || q.node.op != anyOp {
		return q.plain()
	}
	return !slices.ContainsFunc(q.node.kids, func(k Query) bool { return !k.plain() })
}

// every reports whether a query is one that wants every word, or any of several
// such.
func (q Query) every() bool {
	if q.node == nil || q.node.op != anyOp {
		return q.node != nil && q.node.op == matchOp && q.node.atLeast == everyWord
	}
	return !slices.ContainsFunc(q.node.kids, func(k Query) bool { return k.node == nil || k.node.op == anyOp || !k.every() })
}

// canSkip reports whether skipping can answer a search, whose words are in
// s.lists already. It gets the words ready. matches is nil if the query is flat.
func (s *Searcher) canSkip(r Request, rank *part, matches *goaring.Bitmap) (bool, error) {
	if matches != nil && (!r.Query.every() || matches.Count() < s.scorer.ix.skipFrom) {
		return false, nil
	}
	if r.BM25 != nil && *r.BM25 != defaultBM25 || len(r.Sort) != 0 ||
		r.Limit == 0 || r.Limit > maxSkipped || r.Offset > maxSkipped-r.Limit || len(s.lists) > maxRuns {
		return false, nil
	}
	if rank != nil {
		if _, b, ok := rank.line(1); !ok || !(b < huge) {
			return false, nil
		}
	}
	all := uint64(0)
	for _, l := range s.lists {
		all += uint64(l.df)
	}
	if all < s.scorer.ix.skipFrom {
		return false, nil
	}
	if s.skip == nil {
		s.skip = &skipper{}
	}
	s.skip.runs, s.skip.groups, s.skip.rank, s.skip.least = s.skip.runs[:0], s.skip.groups[:0], rank, 0
	q, add := r.Query, s.addRuns
	if matches != nil {
		add = s.group
	}
	if q.node.op == matchOp {
		ok, err := add(&s.states[0], q.node.weight)
		return ok && s.enough(matches), err
	}
	child := 1
	for _, k := range q.node.kids {
		if ok, err := add(&s.states[child], q.node.weight*k.node.weight); !ok {
			return false, err
		}
		child = s.states[child].next
	}
	return s.enough(matches), nil
}

// enough reports whether a filter leaves at least half of the groups' matches.
// With fewer, it is quicker to score what it leaves. matches is nil if there are
// no groups.
func (s *Searcher) enough(matches *goaring.Bitmap) bool {
	if matches == nil || s.scorer.ix.skipFrom == 0 {
		return true
	}
	all := uint64(0)
	for _, g := range s.skip.groups {
		all += g.size
	}
	return all <= 2*matches.Count()
}

func (s *Searcher) addRuns(st *state, weight float64) (bool, error) {
	k := s.skip
	for i := st.lo; i < st.hi; i++ {
		l, fd := &s.lists[i], st.field
		f := s.factors(fd, l, weight)
		if !(f.scale > 0 && f.scale < huge) || l.df > perPeak && (fd.peaks == nil || l.typed+l.like+l.inside != "") {
			return false, nil
		}
		if len(k.runs) == cap(k.runs) {
			k.runs = slices.Grow(k.runs, 1)
		}
		k.runs = k.runs[:len(k.runs)+1]
		p := &k.runs[len(k.runs)-1]
		if *p == nil {
			*p = &run{}
		}
		r := *p
		r.set, r.counts, r.lengths, r.f = l.set, l.counts, fd.lengths, f
		r.size, r.blocks, r.loaded = int(l.df), int(peakBlocks(l.df)), -1
		r.lift = 1
		tenth, least := uint16(0), 1.0
		if l.df > perPeak {
			var err error
			if r.last, r.most, tenth, err = fd.peaks.find(l.number, l.df); err != nil {
				return false, fieldError(fd, err)
			}
			r.cursor = l.set.Cursor()
			// Peaks was made for the average length in its own file. In a whole with
			// longer texts, a score is higher by as much at most.
			if own := fd.words.average(); own != fd.average {
				r.lift, least = max(1, fd.average/own), min(1, fd.average/own)
			}
			if s.scorer.ix.dead != nil {
				least = 0 // the best may be deleted
			}
		} else {
			tenth = r.loadSmall(l)
		}
		k.least = max(k.least, f.scale*least*float64(tenth)/peakTop/slack)
	}
	return true, nil
}

// group makes the words of a state a group, unless it has no matches.
func (s *Searcher) group(st *state, weight float64) (bool, error) {
	k := s.skip
	size := st.set.Count()
	if size == 0 {
		return true, nil
	}
	from := len(k.runs)
	if ok, err := s.addRuns(st, weight); !ok {
		return false, err
	}
	k.groups = append(k.groups, group{set: st.set, size: size, lo: from, hi: len(k.runs)})
	return true, nil
}

// loadSmall reads the only block of a word, whose peak the file leaves out.
func (r *run) loadSmall(l *list) (tenth uint16) {
	if l.set == nil {
		r.docs[0], r.n = l.doc, 1
		le.PutUint32(r.small[6:], l.count-1)
		r.counts = array{r.small[6:], 4}
	} else {
		c := l.set.Cursor()
		r.n = c.Fill(r.docs[:])
	}
	r.loaded = 0
	r.pad()
	one := r.f
	one.scale = 1
	most := uint16(0)
	var top tops
	for i, d := range r.docs[:r.n] {
		v := one.peak(r.counts.at(i)+1, r.lengths.at(int(d)))
		most = max(most, v)
		top.add(v)
	}
	r.last, r.most = r.small[:4], r.small[4:6]
	le.PutUint32(r.last, r.docs[r.n-1])
	le.PutUint16(r.most, most+1)
	return top[topCount-1]
}

// pad puts documents after every other in the rest of docs, for before.
func (r *run) pad() {
	for i := r.n; i < perPeak; i++ {
		r.docs[i] = math.MaxUint32
	}
}

// load returns the documents of a block. If they are not as Peaks says, it
// returns none.
func (k *skipper) load(r *run, block int) []uint32 {
	if block == r.loaded {
		return r.docs[:r.n]
	}
	if block != r.loaded+1 {
		if block < r.loaded {
			r.cursor = r.set.Cursor()
		}
		if block > 0 {
			r.cursor.Seek(r.end(block-1) + 1)
		}
	}
	r.n, r.loaded = r.cursor.Fill(r.docs[:]), block
	if r.n != min(perPeak, r.size-block*perPeak) || r.docs[r.n-1] != r.end(block) {
		k.damaged = true
		r.n = 0
	}
	r.pad()
	return r.docs[:r.n]
}

// score returns the word's score for a document, or 0. In a window, no document may come
// before the one of the last call.
func (k *skipper) score(r *run, doc uint32) float64 {
	b := r.from(r.at, doc)
	if r.at = b; b == r.blocks {
		return 0
	}
	if b != r.loaded && !r.set.Contains(doc) {
		return 0
	}
	k.load(r, b) // which has none if it is damaged
	at := r.before(uint64(doc))
	if r.docs[at&(perPeak-1)] != doc {
		return 0
	}
	return r.score(b*perPeak+at, doc)
}

// before returns how many documents of the block come before doc, which is not after
// the last of them. It counts first how many eighths of the block do, by their ends, and
// then looks at one eighth. The processor has nothing to guess at and little to wait for.
func (r *run) before(doc uint64) int {
	d := &r.docs
	n := (uint64(d[7])-doc)>>63 + (uint64(d[15])-doc)>>63 + (uint64(d[23])-doc)>>63 + (uint64(d[31])-doc)>>63 +
		(uint64(d[39])-doc)>>63 + (uint64(d[47])-doc)>>63 + (uint64(d[55])-doc)>>63
	e := (*[8]uint32)(d[n*8&(perPeak-8):])
	return int(n*8 + (uint64(e[0])-doc)>>63 + (uint64(e[1])-doc)>>63 + (uint64(e[2])-doc)>>63 + (uint64(e[3])-doc)>>63 +
		(uint64(e[4])-doc)>>63 + (uint64(e[5])-doc)>>63 + (uint64(e[6])-doc)>>63)
}

// prepareSkipping gets ready to answer a search that canSkip accepted, unless there
// turn out to be too few matches. It finds the best text score only if that is needed.
func (s *Searcher) prepareSkipping(ctx context.Context, r Request, f *found) error {
	k, ix := s.skip, s.scorer.ix
	k.within = nil
	asked := f.matches != nil
	switch {
	case asked:
		f.total = int(f.matches.Count())
		if r.Filter.node != nil || ix.dead != nil {
			k.within = f.matches
		}
	case r.Filter.node != nil:
		matches, err := s.join(nil, r.Filter)
		if err != nil {
			return err
		}
		n := matches.Count()
		if n < ix.skipFrom || matches != ix.all && n < uint64(ix.n)/512 {
			f.matches = matches
			return nil
		}
		k.within, f.total = matches, int(n)
	default:
		if ix.dead != nil {
			k.within = ix.live
		}
		if !r.NoTotal {
			f.total = int(s.countLists(s.lists))
		}
	}
	if k.few = false; k.within != nil && !asked {
		k.few = k.within.Count() < uint64(ix.n)/8
		if k.within != ix.live || k.bitsOf != ix.live { // a set of a search is used again for others
			k.members, k.bitsOf = k.within.AppendWords(k.members[:0]), k.within
			for len(k.members) < int(ix.n+63)/64 {
				k.members = append(k.members, 0)
			}
		}
	}
	k.damaged, k.want = false, r.Offset+r.Limit
	k.best, k.onlyBest, k.alsoBest = 0, true, !r.NoTotal
	if k.rank != nil && k.rank.uses(expr.TextOverBest) {
		k.alsoBest = false
		if err := s.offerAll(ctx); err != nil {
			return err
		}
	}
	if k.rank != nil || k.within != nil || k.want > topCount || asked {
		k.least = 0
	}
	k.onlyBest = false
	f.skipping, f.matches = true, nil
	s.ranker.best = k.best
	k.searches++
	return nil
}

// collectSkipping finishes what prepareSkipping began, with the best text score of
// every file in s.ranker.
func (s *Searcher) collectSkipping(ctx context.Context) error {
	k := s.skip
	k.a, k.b = 1, 0
	if k.rank != nil {
		k.a, k.b, _ = k.rank.line(s.ranker.best)
	}
	err := s.offerAll(ctx)
	s.ranker.best = max(s.ranker.best, k.best)
	return err
}

// floor is the least text score that can still matter.
func (s *Searcher) floor() float64 {
	k := s.skip
	switch {
	case k.onlyBest:
		return k.best
	case len(s.top) < k.want:
		return k.least
	case k.rank == nil:
		return max(k.least, s.top[0].score)
	case k.a < 1/huge:
		return 0
	}
	score := s.top[0].score
	return (score - k.b - 1e-12*(math.Abs(score)+k.b)) / k.a
}

// take keeps a match if it is among the best, given its text score.
func (s *Searcher) take(doc uint32, text float64) {
	k := s.skip
	// A text score below the floor is never the best, because the worst document in s.top
	// has a better one.
	k.best = max(k.best, text)
	if k.onlyBest {
		return
	}
	score := text
	if k.rank != nil {
		s.docs[0], s.texts[0] = doc, text
		s.ranker.eval(k.rank, 0, s.docs[:1], s.texts[:1], s.scores[:1])
		score = s.scores[0]
	}
	s.offer(candidate{doc: doc, score: score, text: text}, k.want)
}

// offerAll takes every match that could matter, in increasing order.
func (s *Searcher) offerAll(ctx context.Context) error {
	k := s.skip
	if len(k.groups) > 0 {
		return s.offerGroups(ctx)
	}
	for _, r := range k.runs {
		r.next = 0
	}
	floor := s.floor()
	n := uint64(s.scorer.ix.n)
	for lo := uint64(0); lo < n; lo += windowSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		hi := min(lo+windowSize, n)
		k.order = k.order[:0]
		for _, r := range k.runs {
			if !r.window(lo, hi) {
				continue
			}
			i := len(k.order)
			k.order = append(k.order, r)
			for ; i > 0 && k.order[i-1].bound > r.bound; i-- {
				k.order[i] = k.order[i-1]
			}
			k.order[i] = r
		}
		aside, rest := 0, 0.0
		for aside < len(k.order) && (rest+k.order[aside].bound)*slack < floor {
			rest += k.order[aside].bound
			aside++
		}
		for i, r := range k.order {
			r.aside = i < aside
		}
		k.limit = s.patience(aside)
		switch len(k.order) - aside {
		case 0:
			continue
		case 1:
			floor = s.offerOne(k.order[aside], lo, hi, k.order[:aside], rest, floor)
		default:
			floor = s.offerSums(k.order[aside:], lo, hi, k.order[:aside], rest, floor)
		}
		floor = s.offerWaiting(k.order[:aside], rest, floor)
		if k.damaged {
			return errPeaks
		}
	}
	return nil
}

// offerGroups is offerAll for a search that wants every word.
func (s *Searcher) offerGroups(ctx context.Context) error {
	k := s.skip
	slices.SortStableFunc(k.groups, func(a, b group) int { return cmp.Compare(a.size, b.size) })
	k.order = append(k.order[:0], k.runs...)
	for i := range k.groups {
		g := &k.groups[i]
		g.runs = k.order[g.lo:g.hi]
		slices.SortStableFunc(g.runs, func(a, b *run) int { return cmp.Compare(b.f.scale, a.f.scale) })
	}
	for i := range k.groups {
		if err := s.offerGroup(ctx, i); err != nil {
			return err
		}
		for _, r := range k.groups[i].runs {
			r.value = 0
		}
	}
	return nil
}

// offerGroup takes the matches of a group that could matter, unless a group
// before it has them. They can be matches of the groups after it too.
func (s *Searcher) offerGroup(ctx context.Context, number int) error {
	k := s.skip
	groups := k.groups[number:]
	for _, g := range groups {
		for _, r := range g.runs {
			r.at = 0
			if r.set != nil {
				r.place = r.set.Cursor()
			}
		}
	}
	floor := s.floor()
	c := groups[0].set.Cursor()
	doc, more := c.Next()
	for steps := 0; more; steps++ {
		if steps%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		// The blocks that have doc or come next, and where the first ends.
		most, end := 0.0, uint32(math.MaxUint32)
		for i, g := range groups {
			for _, r := range g.runs {
				if r.at = r.from(r.at, doc); r.at == r.blocks {
					if r.bound = 0; i == 0 {
						return errPeaks
					}
					continue
				}
				r.bound = r.peak(r.at)
				most += r.bound
				end = min(end, r.end(r.at))
			}
		}
		// Each is a sum of its own. Taking the bounds away from the first sum one by one
		// would lose a small one beside a very large one.
		after := 0.0
		for i := len(groups) - 1; i >= 0; i-- {
			for j := len(groups[i].runs) - 1; j >= 0; j-- {
				r := groups[i].runs[j]
				r.after = after
				after += r.bound
			}
		}
		if most*slack < floor {
			if end >= s.scorer.ix.n-1 {
				return nil
			}
			c.Seek(end + 1)
			doc, more = c.Next()
			continue
		}
		for ; more && doc <= end; doc, more = c.Next() {
			if !reaches(groups, doc, floor) || k.within != nil && !k.within.Contains(doc) ||
				slices.ContainsFunc(k.groups[:number], func(g group) bool { return g.set.Contains(doc) }) {
				continue
			}
			text := 0.0
			for _, r := range k.runs {
				text += r.value
			}
			s.take(doc, text)
			floor = s.floor()
		}
	}
	return nil
}

var errPeaks = damaged("the documents of a word are not where its peaks say")

// reaches works out what each word adds to the score of a document, which is a
// match of the first group. It stops, and returns false, once the score cannot
// reach floor.
func reaches(groups []group, doc uint32, floor float64) bool {
	sum := 0.0
	for i, g := range groups {
		in := i == 0 || g.set.Contains(doc)
		for _, r := range g.runs {
			r.value = 0
			if in {
				at := 0
				if r.set != nil {
					r.place.Seek(doc)
					at = int(r.place.Pos())
				}
				r.value = r.score(at, doc)
				sum += r.value
			}
			if (sum+r.after)*slack < floor {
				return false
			}
		}
	}
	return true
}

// from returns the first block, from lo on, that ends with doc or after it.
func (r *run) from(lo int, doc uint32) int {
	if lo == r.blocks || r.end(lo) >= doc {
		return lo
	}
	step := 1
	for lo+step < r.blocks && r.end(lo+step) < doc {
		lo += step
		step *= 2
	}
	hi := min(lo+step, r.blocks)
	for lo++; lo < hi; {
		if m := (lo + hi) / 2; r.end(m) < doc {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo
}

// window moves on to documents from lo, where the last window ended, up to hi. It reports
// whether the word may have any.
func (r *run) window(lo, hi uint64) bool {
	if r.next < r.blocks && uint64(r.end(r.next)) < lo {
		r.next++
	}
	r.aside = false
	if r.at = r.next; r.at == r.blocks {
		return false
	}
	most := le.Uint16(r.most[2*r.next:])
	for r.next < r.blocks && uint64(r.end(r.next))+1 < hi {
		if r.next++; r.next < r.blocks {
			most = max(most, le.Uint16(r.most[2*r.next:]))
		}
	}
	r.bound = r.f.scale * r.lift * float64(most) / peakTop
	return true
}

// inWindow reports whether a block, which is not before the window, can have a
// document in it.
func (r *run) inWindow(block int, hi uint64) bool {
	return block < r.blocks && (block == r.at || uint64(r.end(block-1))+1 < hi)
}

// member reports whether within has a document. It is for a search without groups.
func (k *skipper) member(d uint32) bool { return k.members[d/64]>>(d%64)&1 != 0 }

// offerOne is for a window where only documents with one word can matter.
func (s *Searcher) offerOne(r *run, lo, hi uint64, aside []*run, rest, floor float64) float64 {
	k := s.skip
	for b := r.at; r.inWindow(b, hi); b++ {
		if (r.peak(b)+rest)*slack < floor {
			continue
		}
		for i, d := range k.load(r, b) { // try loads no other block of r
			if uint64(d) < lo {
				continue
			}
			if uint64(d) >= hi {
				break
			}
			if k.within != nil && !k.member(d) {
				continue
			}
			if v := r.score(b*perPeak+i, d); (v+rest)*slack >= floor {
				floor = s.try(d, v, aside, rest, floor)
			}
		}
		// Before r loads another block, because finish needs this one.
		floor = s.offerWaiting(aside, rest, floor)
	}
	return floor
}

// offerSums adds up the scores of several words in a window.
func (s *Searcher) offerSums(words []*run, lo, hi uint64, aside []*run, rest, floor float64) float64 {
	k := s.skip
	for _, r := range words {
		for b := r.at; r.inWindow(b, hi); b++ {
			for i, d := range k.load(r, b) {
				if uint64(d) < lo {
					continue
				}
				if uint64(d) >= hi {
					break
				}
				if k.few && !k.member(d) {
					continue
				}
				x := d % windowSize
				k.sums[x] += r.score(b*perPeak+i, d)
				k.mask[x/64] |= 1 << (x % 64)
				k.some[x/64/64] |= 1 << (x / 64 % 64)
			}
		}
	}
	n := k.waiting
	for h, some := range k.some {
		k.some[h] = 0
		for ; some != 0; some &= some - 1 {
			i := h*64 + bits.TrailingZeros64(some)
			w := k.mask[i]
			k.mask[i] = 0
			if k.within != nil && !k.few {
				in := k.members[lo/64+uint64(i)]
				for out := w &^ in; out != 0; out &= out - 1 {
					k.sums[i*64+bits.TrailingZeros64(out)] = 0
				}
				w &= in
			}
			for ; w != 0; w &= w - 1 {
				x := i*64 + bits.TrailingZeros64(w)
				v := k.sums[x]
				k.sums[x] = 0
				k.docs[n&(blockSize-1)], k.part[n&(blockSize-1)] = uint32(lo)+uint32(x), v
				more := n + 1
				if (v+rest)*slack < floor {
					more = n
				}
				if n = more; n == k.limit {
					k.waiting = n
					floor = s.offerWaiting(aside, rest, floor)
					n = 0
				}
			}
		}
	}
	k.waiting = n
	return floor
}

// patience is how many documents may wait. With no word aside there is nothing to look
// up, and until there are enough results the floor is too low to leave out many.
func (s *Searcher) patience(aside int) int {
	k := s.skip
	switch {
	case aside == 0 && k.rank == nil:
		return 1
	case len(s.top) < k.want && !k.onlyBest:
		return 32
	}
	return blockSize
}

// try takes a document unless it cannot matter. It may have to wait. sum is its score from
// the words that are not aside, and rest the most that those can add. It returns the new
// floor.
func (s *Searcher) try(doc uint32, sum float64, aside []*run, rest, floor float64) float64 {
	k := s.skip
	k.docs[k.waiting], k.part[k.waiting] = doc, sum
	if k.waiting++; k.waiting == k.limit {
		return s.offerWaiting(aside, rest, floor)
	}
	return floor
}

// offerWaiting takes the documents that wait, unless they cannot matter.
func (s *Searcher) offerWaiting(aside []*run, rest, floor float64) float64 {
	k := s.skip
	n := k.waiting
	if n == 0 {
		return floor
	}
	k.waiting = 0
	for i := range n {
		k.place[i] = uint8(i)
	}
	if k.rank != nil && !k.onlyBest && len(s.top) == k.want {
		n = s.leaveOut(n, rest)
	}
	for i := len(aside) - 1; i >= 0 && n > 0; i-- {
		r := aside[i]
		rest -= r.bound
		need, kept := floor/slack/slack-rest, 0
		b, ready := r.at, false
		for j, d := range k.docs[:n] {
			sum, place := k.part[j], k.place[j]
			v := 0.0
			if b < r.blocks && r.end(b) < d {
				b = r.from(b, d)
				ready = b == r.loaded
			}
			if !ready && b < r.blocks {
				ready = b == r.loaded
				if !ready && r.set.Contains(d) {
					if r.peak(b) < need-sum {
						continue
					}
					ready = len(k.load(r, b)) > 0
				}
			}
			if ready {
				at := r.before(uint64(d))
				found := uint64(0)
				if r.docs[at&(perPeak-1)] == d {
					found = math.MaxUint64
				}
				v = math.Float64frombits(math.Float64bits(r.score(b*perPeak+at, d)) & found)
			}
			r.values[place] = v
			sum += v
			k.docs[kept], k.part[kept], k.place[kept] = d, sum, place
			if (sum+rest)*slack >= floor {
				kept++
			}
		}
		r.at = b
		n = kept
	}
	for j, d := range k.docs[:n] {
		if k.part[j]*slack < floor {
			continue
		}
		// The sum is made again in the order of the query, for the same last digit.
		text := 0.0
		for _, r := range k.runs {
			if r.aside {
				text += r.values[k.place[j]]
			} else {
				text += k.score(r, d)
			}
		}
		s.take(d, text)
		floor = s.floor()
	}
	k.limit = s.patience(len(aside))
	return floor
}

// leaveOut ranks the n documents that wait, and leaves out those that cannot matter. It
// returns how many are left. The floor allows each the most that the rest of the ranking can
// add, and this looks at what it does add. A document is worth no more than with the highest
// text score it can have, because line has checked that a higher one never makes it worth less.
func (s *Searcher) leaveOut(n int, rest float64) (kept int) {
	k := s.skip
	for i, sum := range k.part[:n] {
		k.most[i] = (sum + rest) * slack
	}
	s.ranker.eval(k.rank, 0, k.docs[:n], k.most[:n], k.ranks[:n])
	for i, d := range k.docs[:n] {
		k.docs[kept], k.part[kept], k.place[kept] = d, k.part[i], k.place[i]
		if k.ranks[i] >= s.top[0].score || k.alsoBest && k.most[i] >= k.best {
			kept++
		}
	}
	return kept
}

// line returns numbers such that the signal is never below 0, and at most
// a*text + b, given the best text score. If it cannot tell, ok is false.
func (p *part) line(best float64) (a, b float64, ok bool) {
	if p.factor == 0 {
		return 0, 0, true
	}
	if !(p.factor > 0) {
		return 0, 0, false
	}
	switch p.op {
	case expr.Text:
		a = 1
	case expr.TextOverBest:
		if over := max(best, p.node.Floor); over > 0 {
			a = 1 / over
		}
	case expr.Gauss, expr.Exp, expr.Linear:
		if p.node.Missing < 0 {
			return 0, 0, false
		}
		b = max(1, p.node.Missing)
	case expr.Lookup:
		b = p.node.Otherwise
		if !(b >= 0) {
			return 0, 0, false
		}
		for _, v := range p.table {
			if !(v >= 0) {
				return 0, 0, false
			}
			b = max(b, v)
		}
		if len(p.table) == 0 {
			for _, v := range p.byKey {
				if !(v >= 0) {
					return 0, 0, false
				}
				b = max(b, v)
			}
		}
	case expr.Sum:
		for _, k := range p.kids {
			x, y, ok := k.line(best)
			if !ok {
				return 0, 0, false
			}
			a, b = a+x, b+y
		}
	case expr.Product:
		b = 1
		for _, k := range p.kids {
			x, y, ok := k.line(best)
			if !ok || a != 0 && x != 0 {
				return 0, 0, false
			}
			if a, b = a*y+b*x, b*y; !(a < huge && b < huge) {
				return 0, 0, false // even if a later part makes it small again
			}
		}
	default:
		return 0, 0, false
	}
	a, b = p.factor*a, p.factor*b
	return a, b, a < huge && b < huge
}

func (p *part) uses(op expr.Op) bool {
	return p.factor != 0 && (p.op == op || slices.ContainsFunc(p.kids, func(k *part) bool { return k.uses(op) }))
}
