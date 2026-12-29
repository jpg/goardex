// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"context"
	"math"
	"slices"

	"github.com/jpg/goaring"
)

// scorer adds up the text scores of a search's matches.
type scorer struct {
	matcher
	text []float64 // by document; only matches mean anything
	bm25 BM25
}

// factors are what a word's score needs, apart from the document's count and
// length: score = scale * (count / (count + base + slope*length)).
type factors struct{ scale, base, slope float64 }

func (s *scorer) factors(fd *fieldData, l *list, weight float64) factors {
	scale := weight * float64(l.times) * s.rarity(l) * (s.bm25.K1 + 1)
	return s.bm25.factors(scale, fd.average)
}

// rarity says how much a word is worth.
func (s *scorer) rarity(l *list) float64 {
	if l.words == 0 {
		return idf(s.ix.docs, s.counted[l.counted].df)
	}
	rarity := 0.0
	for _, w := range s.counted[l.counted : l.counted+l.words] {
		rarity += float64(w.times) * idf(s.ix.docs, w.df)
	}
	return rarity
}

func (b BM25) factors(scale, average float64) factors {
	return factors{scale: scale, base: b.K1 * (1 - b.B), slope: b.K1 * b.B / average}
}

func idf(n, df uint32) float64 {
	return math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
}

func (f *factors) score(count, length uint64) float64 {
	c := float64(count)
	// With a K1 of 0, this is just the scale.
	return float64(f.scale * float64(c/(c+f.base+float64(f.slope*float64(length)))))
}

// run works out s.text for the documents in matches.
func (s *scorer) run(ctx context.Context, q Query, matches *goaring.Bitmap) error {
	s.text = slices.Grow(s.text[:0], int(s.ix.n))[:s.ix.n]
	if matches.Count() > uint64(s.ix.n/8) {
		clear(s.text)
	} else {
		s.each(matches, func(d uint32) { s.text[d] = 0 })
	}
	return s.score(ctx, q, 0, matches, false, true, 1)
}

func (m *matcher) each(set *goaring.Bitmap, f func(uint32)) {
	for c := set.Cursor(); ; {
		n := c.Fill(m.batch[:])
		for _, d := range m.batch[:n] {
			f(d)
		}
		if n < len(m.batch) {
			return
		}
	}
}

// score adds the scores that q gives the documents in set. If confine is set,
// it must not touch any other match of the search. inside says that q matches
// all of set. at is the place of q's state.
func (s *scorer) score(ctx context.Context, q Query, at int, set *goaring.Bitmap, confine, inside bool, weight float64) error {
	n := q.node
	if n == nil {
		return nil
	}
	if weight *= n.weight; weight == 0 {
		return nil
	}
	st := s.states[at]
	if !inside && n.op != anyOp && !q.plain() {
		set, confine = s.and(set, st.set), true
	}
	switch n.op {
	case matchOp, phraseOp:
		for i := st.lo; i < st.hi; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			l := &s.lists[i]
			s.add(st.field, l, set, confine, s.factors(st.field, l, weight))
		}
	case scoreOp:
		if c := weight * n.score; c != 0 {
			s.each(set, func(d uint32) { s.text[d] += c })
		}
	default:
		child := at + 1
		for i, k := range n.kids {
			// Any's only query matches what Any does.
			within := n.op == allOp || n.op == optionalOp && i == 0 || inside && len(n.kids) == 1
			if err := s.score(ctx, k, child, set, confine, within, weight); err != nil {
				return err
			}
			child = s.states[child].next
		}
	}
	return nil
}

// add adds one word's scores.
func (s *scorer) add(fd *fieldData, l *list, set *goaring.Bitmap, confine bool, f factors) {
	if l.set == nil {
		if !confine || set.Contains(l.doc) {
			s.text[l.doc] += f.score(uint64(l.count), fd.lengths.at(int(l.doc)))
		}
		return
	}
	if confine || set.Count() < uint64(l.df/8) {
		s.addWithin(fd, l, set, f)
		return
	}
	at := 0
	for c := l.set.Cursor(); ; {
		n := c.Fill(s.batch[:])
		for i, d := range s.batch[:n] {
			s.text[d] += f.score(l.counts.at(at+i)+1, fd.lengths.at(int(d)))
		}
		at += n
		if n < len(s.batch) {
			return
		}
	}
}

// addWithin is add for the documents in set only.
func (s *scorer) addWithin(fd *fieldData, l *list, set *goaring.Bitmap, f factors) {
	in := l.set.Cursor()
	next, at, ok := uint32(0), uint64(0), true
	for c := set.Cursor(); ok; {
		n := c.Fill(s.batch[:])
		for _, d := range s.batch[:n] {
			if next < d || at == 0 {
				in.Seek(d)
				at = in.Pos() + 1
				if next, ok = in.Next(); !ok {
					return
				}
			}
			if next == d {
				s.text[d] += f.score(l.counts.at(int(at-1))+1, fd.lengths.at(int(d)))
			}
		}
		if n < len(s.batch) {
			return
		}
	}
}
