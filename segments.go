// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/jpg/goaring"
)

// An index that changes is several files, its segments, and which of their documents
// are deleted. Package live keeps them. Here they are searched as one: each file by a
// Searcher of its own, with the numbers of documents and words, and the average
// lengths, of the whole. So every score is what it would be in one file.

// alone makes an index its own whole.
func (ix *Index) alone() {
	ix.whole, ix.end, ix.docs, ix.live = ix, ix.n, ix.n, ix.all
}

// parts returns an index's segments, or only itself.
func (ix *Index) parts() []*Index {
	if ix.segments != nil {
		return ix.segments
	}
	return []*Index{ix}
}

func (ix *Index) deleted(own uint32) bool { return ix.dead != nil && ix.dead.Contains(own) }

// locate finds which file of the whole has a document, and its number there.
func (ix *Index) locate(doc Doc) (own *Index, number uint32, err error) {
	own = ix.whole
	if d := uint32(doc); d < own.end {
		if all := own.segments; all != nil {
			own = all[sort.Search(len(all), func(i int) bool { return all[i].first > d })-1]
		}
		if d -= own.first; !own.deleted(d) {
			return own, d, nil
		}
	}
	return nil, 0, fmt.Errorf("%w: %d of %d", ErrNoDocument, doc, ix.end)
}

// compose makes one index of several files, each without the documents that are in
// dead, which can be nil. A key may have only one document that is not.
func compose(files []*Index, dead []*goaring.Bitmap) (*Index, error) {
	first := files[0]
	whole := &Index{list: first.list, segments: make([]*Index, 0, len(files))}
	whole.whole = whole
	end := uint64(0)
	for i, ix := range files {
		if !bytes.Equal(ix.list, first.list) {
			return nil, errors.New("goardex: the files have different fields")
		}
		s := &Index{
			n: ix.n, identity: ix.identity, list: ix.list, files: ix.files, all: ix.all,
			byName: map[string]*fieldData{}, skipFrom: ix.skipFrom, setCost: ix.setCost,
			whole: whole, first: uint32(end), live: ix.all,
		}
		if d := dead[i]; d != nil && !d.IsEmpty() {
			if top, _ := d.Max(); top >= ix.n {
				return nil, damaged("deleted document %d of %d", top, ix.n)
			}
			s.dead, s.live = d, goaring.AndNot(nil, ix.all, d)
		}
		for _, fd := range ix.fields {
			own := *fd
			own.several = fd.several && (s.dead == nil || fd.column.anySeveral(s.dead))
			s.fields, s.byName[fd.name] = append(s.fields, &own), &own
			if fd.kind == keyKind {
				s.key = &own
			}
		}
		if end += uint64(ix.n); end > maxDocs {
			return nil, errFullIndex
		}
		whole.docs += uint32(s.live.Count())
		whole.segments = append(whole.segments, s)
	}
	whole.end = uint32(end)
	for _, s := range whole.segments {
		s.docs, s.end = whole.docs, whole.end
	}
	one := whole.segments[0]
	whole.fields, whole.byName, whole.key = one.fields, one.byName, one.key
	for i, fd := range one.fields {
		if fd.kind != textKind {
			continue
		}
		words, docs := uint64(0), uint64(0)
		for _, s := range whole.segments {
			own := s.fields[i]
			words, docs = words+own.words.total, docs+uint64(s.living(own))
			if s.dead != nil {
				for d := range s.dead.All() {
					words -= own.lengths.at(int(d))
				}
			}
		}
		for _, s := range whole.segments {
			s.fields[i].average = float64(words) / float64(docs)
		}
	}
	return whole, nil
}

// living is how many documents have a field and are not deleted.
func (ix *Index) living(fd *fieldData) uint32 {
	switch {
	case ix.dead == nil:
		return fd.docs
	case fd.present == nil:
		return uint32(ix.live.Count())
	}
	return uint32(goaring.AndCount(fd.present, ix.live))
}

func (ix *Index) joinFields() []FieldInfo {
	var out []FieldInfo
	for _, s := range ix.segments {
		own := s.Fields()
		if out == nil {
			out = slices.Clone(own)
			for i := range out {
				out[i].Docs, out[i].Size = 0, 0
			}
		}
		for i := range out {
			out[i].Docs += int(s.living(s.fields[i]))
			out[i].Size += own[i].Size
			out[i].Parts = out[i].Parts && own[i].Parts
		}
	}
	return out
}

func joinColumns[T any](ix *Index, open func(*Index) (Column[T], error)) (Column[T], error) {
	var out Column[T]
	for _, s := range ix.segments {
		c, err := open(s)
		if err != nil {
			return Column[T]{}, err
		}
		out.parts = append(out.parts, columnPart[T]{s, c})
	}
	return out, nil
}

// part returns the column of the file that has a document, and its number there. If
// it is in none, the column has no documents.
func (c Column[T]) part(doc Doc) (Column[T], Doc) {
	if c.parts == nil {
		return c, doc
	}
	own, d, err := c.parts[0].ix.locate(doc)
	if err != nil {
		return Column[T]{}, 0
	}
	at := slices.IndexFunc(c.parts, func(p columnPart[T]) bool { return p.ix == own })
	return c.parts[at].Column, Doc(d)
}

func (f KeywordField) joinCounts(ix *Index) ([]Count, error) {
	docs := map[string]int{}
	var set goaring.Bitmap
	for _, s := range ix.segments {
		fd, err := s.use(f.spec())
		if err != nil {
			return nil, err
		}
		err = fd.words.each(func(e *entry) error {
			n := int(e.df)
			if e.df == 1 {
				if s.deleted(e.doc) {
					n = 0
				}
			} else if s.dead != nil {
				if _, err := fd.words.open(e, &set); err != nil {
					return err
				}
				n = int(goaring.AndCount(&set, s.live))
			}
			if n > 0 {
				docs[string(e.word)] += n
			}
			return nil
		})
		if err != nil {
			return nil, fieldError(fd, err)
		}
	}
	out := make([]Count, 0, len(docs))
	for v, n := range docs {
		out = append(out, Count{v, n})
	}
	slices.SortFunc(out, func(a, b Count) int { return cmp.Compare(a.Value, b.Value) })
	return out, nil
}

// number returns the number that a word of another file has in this one, if it is here.
func (w *words) number(from *words, v uint64) (uint64, bool, error) {
	var e entry
	if err := from.at(&e, uint32(v)); err != nil {
		return 0, false, err
	}
	ok, err := w.find(&e, bytes.Clone(e.word))
	return uint64(e.number), ok, err
}

func (s *Searcher) joinMatches(ctx context.Context, dst *goaring.Bitmap, q Query, f Filter) (*goaring.Bitmap, error) {
	var sets []*goaring.Bitmap
	for _, p := range s.parts {
		set, err := p.match(ctx, nil, q, f)
		if err != nil {
			return nil, err
		}
		sets = append(sets, goaring.Shift(nil, set, int64(p.scorer.ix.first)))
	}
	return goaring.OrAll(dst, sets...), nil
}

// next takes the best match that is not in the results yet. It returns no Searcher
// if there are no more.
func (s *Searcher) next() (from *Searcher, c candidate, err error) {
	at := 0
	for i, p := range s.parts {
		next := s.found[i].next
		if next == len(p.top) {
			continue
		}
		if from != nil {
			order, err := s.compareFiles(from, p, c, p.top[next])
			if err != nil {
				return nil, c, err
			}
			if order < 0 {
				continue
			}
		}
		from, c, at = p, p.top[next], i
	}
	s.found[at].next++
	return from, c, nil
}

// compareFiles is compare for matches in two files, a's first. A word has another
// number in each, so the words themselves are compared.
func (s *Searcher) compareFiles(a, b *Searcher, x, y candidate) (int, error) {
	if len(a.orders) == 0 && x.score != y.score {
		return cmp.Compare(y.score, x.score), nil
	}
	for i := range a.orders {
		o, p := &a.orders[i], &b.orders[i]
		c := 0
		if o.col == nil {
			c = cmp.Compare(y.score, x.score)
		} else if o.near {
			c = cmp.Compare(o.col.distance(&o.center, x.doc), p.col.distance(&p.center, y.doc))
		} else {
			v, okV := o.col.one(x.doc, o.pick)
			w, okW := p.col.one(y.doc, p.pick)
			switch {
			case okV && okW:
				var err error
				if o.words != nil {
					c, err = s.compareWords(o.words, p.words, v, w)
				} else {
					c = o.col.kind.compare(o.col.number(v), p.col.number(w))
				}
				if err != nil {
					return 0, err
				}
				if o.descending {
					c = -c
				}
			case okV:
				c = -1
			case okW:
				c = 1
			}
		}
		if c != 0 {
			return c, nil
		}
	}
	if a.keys == nil {
		return -1, nil
	}
	return s.compareWords(a.scorer.ix.key.words, b.scorer.ix.key.words, uint64(x.key), uint64(y.key))
}

func (s *Searcher) compareWords(a, b *words, v, w uint64) (int, error) {
	if err := a.at(&s.pair[0], uint32(v)); err != nil {
		return 0, err
	}
	err := b.at(&s.pair[1], uint32(w))
	return bytes.Compare(s.pair[0].word, s.pair[1].word), err
}

// joinTallies adds the tallies of another file.
func joinTallies(to, from []Tallied) []Tallied {
	if to == nil {
		return from
	}
	for i := range to {
		t, f := &to[i], from[i]
		t.Missing += f.Missing
		for j, n := range f.Ranges {
			t.Ranges[j] += n
		}
		t.Values = append(t.Values, f.Values...)
	}
	return to
}

// cut joins the counts that several files have for one value, and leaves those that t
// asks for.
func (t *Tallied) cut(r Request, asked Tally) {
	if t.Ranges != nil {
		return
	}
	slices.SortFunc(t.Values, func(a, b Count) int { return cmp.Compare(a.Value, b.Value) })
	joined := t.Values[:0]
	for _, c := range t.Values {
		if last := len(joined) - 1; last >= 0 && joined[last].Value == c.Value {
			joined[last].Docs += c.Docs
		} else {
			joined = append(joined, c)
		}
	}
	slices.SortStableFunc(joined, func(a, b Count) int { return cmp.Compare(b.Docs, a.Docs) })
	if t.Values = joined; asked.most == 0 || len(joined) <= asked.most {
		return
	}
	var chosen []string
	for _, f := range r.Refine {
		f.asks(asked.field.Name(), &chosen)
	}
	t.Values = joined[:asked.most]
	for _, c := range joined[asked.most:] {
		if slices.Contains(chosen, c.Value) {
			t.Values = append(t.Values, c)
		}
	}
	t.Values = slices.Clone(t.Values) // the others can be many, and each has a string
}

// verifyKeys checks that no two documents of the whole have one key.
func (ix *Index) verifyKeys() error {
	if ix.key == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, s := range ix.segments {
		err := s.key.words.each(func(e *entry) error {
			if s.deleted(e.doc) {
				return nil
			}
			if seen[string(e.word)] {
				return damaged("two documents have the key %q", e.word)
			}
			seen[string(e.word)] = true
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
