// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"cmp"
	"math"
	"math/bits"
	"slices"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/internal/phrase"
)

// placeReader reads where a word is, one document after another.
type placeReader struct {
	list   list
	cursor goaring.Cursor
	doc    uint64 // the word's document that at belongs to, counting from 0
	at     uint64 // in the record
}

func (r *placeReader) reset(l list) {
	*r = placeReader{list: l, at: 8 * uint64((l.df-1)/placesEach)}
	if l.set != nil {
		r.cursor = l.set.Cursor()
	}
}

// rest is what is left of the record: nothing if it is damaged, and ends before the
// place to read.
func (r *placeReader) rest() []byte {
	return r.list.places[min(r.at, uint64(len(r.list.places))):]
}

// count returns how often the word is in one of its documents, counting from 0.
func (r *placeReader) count(i uint64) uint64 {
	if r.list.set == nil {
		return uint64(r.list.count)
	}
	return r.list.counts.at(int(i)) + 1
}

// find moves to a document that has the word.
func (r *placeReader) find(doc uint32) error {
	if r.list.set == nil {
		return nil
	}
	r.cursor.Seek(doc)
	return r.move(r.cursor.Pos())
}

// move is find for the word's document with a number, counting from 0.
func (r *placeReader) move(to uint64) error {
	if jump := to / placesEach; jump > r.doc/placesEach && len(r.rest()) > 0 {
		r.doc, r.at = jump*placesEach, le.Uint64(r.list.places[8*(jump-1):])
	}
	skip := uint64(0)
	for ; r.doc < to; r.doc++ {
		skip += r.count(r.doc)
	}
	n, ok := skipNumbers(r.rest(), skip)
	if !ok {
		return damaged("positions of word %d are cut short", r.list.number)
	}
	r.at += uint64(n)
	return nil
}

// read appends the word's positions in the document that find went to, and moves to
// its next one.
func (r *placeReader) read(to []uint32) ([]uint32, error) {
	last := uint64(0)
	for i := range r.count(r.doc) {
		gap, n := uvarint(r.rest())
		if n == 0 || gap > math.MaxUint32-last || i > 0 && gap == 0 {
			return nil, damaged("positions of word %d", r.list.number)
		}
		last += gap
		r.at += uint64(n)
		to = append(to, uint32(last))
	}
	r.doc++
	return to, nil
}

// verify is read for a reader that goes through every document, and checks that the
// jumps and the end are where they should be.
func (r *placeReader) verify(to []uint32) ([]uint32, error) {
	to, err := r.read(to)
	if err != nil {
		return nil, err
	}
	l := &r.list
	if r.doc == uint64(l.df) {
		if left := len(r.rest()); left != 0 {
			return nil, damaged("positions of word %d: %d bytes too many", l.number, left)
		}
	} else if r.doc%placesEach == 0 && le.Uint64(l.places[8*(r.doc/placesEach-1):]) != r.at {
		return nil, damaged("a jump in the positions of word %d", l.number)
	}
	return to, nil
}

// skipNumbers returns how many bytes the first n varints take.
func skipNumbers(b []byte, n uint64) (int, bool) {
	const tops = 0x8080808080808080
	at := 0
	for ; n >= 8 && len(b)-at >= 8; at += 8 {
		n -= uint64(bits.OnesCount64(^le.Uint64(b[at:]) & tops))
	}
	for ; n > 0; at++ {
		if at == len(b) {
			return 0, false
		}
		if b[at] < 0x80 {
			n--
		}
	}
	return at, true
}

// phrases finds phrases, and uses its memory again.
type phrases struct {
	words   []phrase.Word
	readers []placeReader
	places  [][]uint32
	finder  phrase.Finder
	docs    []uint32
}

// phrase adds one list for a phrase, as if it were a word, and returns the
// documents that have it.
func (m *matcher) phrase(fd *fieldData, n *queryNode) (*goaring.Bitmap, error) {
	if !fd.places {
		return nil, fieldError(fd, ErrNoPositions)
	}
	p := &m.phrases
	near, ok := m.findPhrase(n)
	start, first := len(m.lists), len(m.counted)
	defer func() { m.lists = m.lists[:start] }()
	for _, t := range m.terms {
		before := len(m.lists)
		if err := m.list(fd, t.word, t.times); err != nil {
			return nil, err
		}
		if len(m.lists) > before {
			m.count(t.times, &m.lists[before])
		} else {
			m.count(t.times, nil)
			ok = false
		}
	}
	if !ok || len(m.terms) == 0 {
		return none, nil
	}
	lists := m.lists[start:]
	both := m.several(lists, len(lists))
	if len(p.words) == 1 {
		start++ // the word is the phrase
		return both, nil
	}
	p.readers = slices.Grow(p.readers[:0], len(lists))[:len(lists)]
	for len(p.places) < len(lists) {
		p.places = append(p.places, nil)
	}
	for i, l := range lists {
		p.readers[i].reset(l)
	}
	buffer := m.views.next()
	buffer.buf, p.docs = buffer.buf[:0], p.docs[:0]
	var err error
	m.each(both, func(d uint32) {
		for i := range p.readers {
			if err == nil {
				err = p.readers[i].find(d)
			}
			if err == nil {
				p.places[i], err = p.readers[i].read(p.places[i][:0])
			}
		}
		if err != nil {
			return
		}
		if count := p.finder.Count(p.words, p.places, near); count > 0 {
			p.docs = append(p.docs, d)
			buffer.buf = le.AppendUint32(buffer.buf, count-1)
		}
	})
	if err != nil {
		return nil, fieldError(fd, err)
	}
	if len(p.docs) == 0 {
		return none, nil
	}
	set := m.fromSorted(p.docs)
	m.lists[start] = list{set: set, counts: array{buffer.buf, 4}, df: uint32(len(p.docs)), times: 1, counted: first, words: len(m.terms)}
	start++
	return set, nil
}

// findPhrase puts the different words of a phrase in m.terms, and the order of
// them all in m.phrases.words. It returns how many more words can be among them, or
// false if the phrase is too long.
func (m *matcher) findPhrase(n *queryNode) (near uint32, ok bool) {
	kept := m.findTerms(n)
	slices.SortStableFunc(kept, func(a, b analysis.Token) int { return cmp.Compare(a.Position, b.Position) })
	p := &m.phrases
	p.words = p.words[:0]
	for i, t := range kept {
		w := phrase.Word{List: m.term(t.Word, hashWord(t.Word))}
		if i > 0 {
			w.Gap = uint32(min(t.Position-kept[i-1].Position, phrase.Between))
		}
		p.words = append(p.words, w)
	}
	return phrase.Near(p.words, uint32(n.near))
}
