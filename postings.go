// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"cmp"
	"slices"
	"sort"

	"github.com/jpg/goaring"
)

// Words is what an index knows of a text field's words: which there are, which documents
// have each, how often and where. It is for a program that scores documents in a way of
// its own. [Index.Search] does not need it.
//
// Words are as the analyser gives them, so "watches" can be there as "watch". Documents
// that were deleted are left out of everything here. Several goroutines can use a Words at
// once.
type Words struct {
	ix    *Index
	files []wordsFile
	docs  int
	total int64
}

type wordsFile struct {
	ix *Index
	fd *fieldData
}

// Words opens the field's words for reading.
func (f TextField) Words(ix *Index) (*Words, error) {
	w := &Words{ix: ix}
	for _, own := range ix.parts() {
		fd, err := own.use(f.spec())
		if err != nil {
			return nil, err
		}
		w.files = append(w.files, wordsFile{own, fd})
		w.docs += int(own.living(fd))
		w.total += int64(own.livingWords(fd))
	}
	return w, nil
}

// Docs returns how many documents have a text in the field.
func (w *Words) Docs() int { return w.docs }

// Total returns how many words those texts have together. Total divided by Docs is the
// average length that BM25 asks for.
func (w *Words) Total() int64 { return w.total }

// Length returns how many words a document's text has, or 0 if it has none.
func (w *Words) Length(doc Doc) int {
	f := &w.files[0]
	if len(w.files) > 1 {
		f = &w.files[sort.Search(len(w.files), func(i int) bool { return w.files[i].ix.first > uint32(doc) })-1]
	}
	d := uint32(doc) - f.ix.first
	if d >= f.ix.n || f.ix.deleted(d) {
		return 0
	}
	return int(f.fd.lengths.at(int(d)))
}

// Counts lists the words that begin with prefix, in order, with how many documents have
// each. An empty prefix lists every word.
func (w *Words) Counts(prefix string) ([]Count, error) { return countWords(w.files, prefix) }

// countWords lists the words, or the values of a keyword field, that begin with prefix.
func countWords(files []wordsFile, prefix string) ([]Count, error) {
	out := []Count{}
	var e entry
	var set goaring.Bitmap
	for _, f := range files {
		if prefix == "" {
			out = slices.Grow(out, int(f.fd.words.n))
		}
		err := f.fd.words.beginning(&e, []byte(prefix), func(e *entry) error {
			docs := e.df
			switch {
			case f.ix.dead == nil:
			case docs > 1:
				if _, err := f.fd.words.open(e, &set); err != nil {
					return err
				}
				docs = uint32(goaring.AndCount(&set, f.ix.live))
			case f.ix.deleted(e.doc):
				docs = 0
			}
			if docs > 0 {
				out = append(out, Count{string(e.word), int(docs)})
			}
			return nil
		})
		if err != nil {
			return nil, fieldError(f.fd, err)
		}
	}
	if len(files) == 1 {
		return out, nil
	}
	slices.SortFunc(out, func(a, b Count) int { return cmp.Compare(a.Value, b.Value) })
	joined := out[:0]
	for _, c := range out {
		if n := len(joined); n > 0 && joined[n-1].Value == c.Value {
			joined[n-1].Docs += c.Docs
		} else {
			joined = append(joined, c)
		}
	}
	return joined, nil
}

// Find returns the documents that have a word, which none may have.
func (w *Words) Find(word string) (*Postings, error) {
	p := &Postings{}
	var e entry
	for _, f := range w.files {
		ok, err := f.fd.words.find(&e, []byte(word))
		if err != nil {
			return nil, fieldError(f.fd, err)
		}
		if !ok {
			continue
		}
		l, docs := list{doc: e.doc, count: e.count, df: e.df, number: e.number, places: e.places}, e.df
		if e.df > 1 {
			l.set = new(goaring.Bitmap)
			if l.counts, err = f.fd.words.open(&e, l.set); err != nil {
				return nil, fieldError(f.fd, err)
			}
			if f.ix.dead != nil {
				docs = uint32(goaring.AndCount(l.set, f.ix.live))
			}
		} else if f.ix.deleted(e.doc) {
			docs = 0
		}
		if docs > 0 {
			p.docs += int(docs)
			p.files = append(p.files, postingsFile{f, l})
		}
	}
	p.start()
	return p, nil
}

// Postings goes through the documents that have a word, in the order of their numbers:
//
//	for p.Next() {
//		fmt.Println(p.Doc(), p.Count())
//	}
//
// Doc, Count and Positions are for the document that Next moved to. A Postings is for one
// goroutine at a time.
type Postings struct {
	docs  int
	first uint32         // the number of the file's first document in the whole
	files []postingsFile // the one being read, and those after it

	cursor goaring.Cursor // of the file being read
	next   uint64         // which of the word's documents there comes next
	places placeReader

	doc   uint32 // in its own file
	count uint64 // 0 if there is no document
	known bool   // whether at is where the word is in doc
	at    []uint32
}

type postingsFile struct {
	wordsFile
	list list
}

// start begins with the first of p.files, if there is one.
func (p *Postings) start() {
	if len(p.files) == 0 {
		return
	}
	l := p.files[0].list
	p.first = p.files[0].ix.first
	if p.next = 0; l.set != nil {
		p.cursor = l.set.Cursor()
	}
	p.places.reset(l)
}

// Docs returns how many documents have the word.
func (p *Postings) Docs() int { return p.docs }

// Next moves to the next document. It returns false if there are no more.
func (p *Postings) Next() bool {
	p.count, p.known = 0, false
	for len(p.files) > 0 {
		f := &p.files[0]
		if p.next == uint64(f.list.df) {
			p.files = p.files[1:]
			p.start()
			continue
		}
		p.doc = f.list.doc
		if f.list.set != nil {
			p.doc, _ = p.cursor.Next()
		}
		p.next++
		if !f.ix.deleted(p.doc) {
			p.count = p.places.count(p.next - 1)
			return true
		}
	}
	return false
}

// Doc returns the document.
func (p *Postings) Doc() Doc { return Doc(p.first + p.doc) }

// Count returns how often the document has the word.
func (p *Postings) Count() int { return int(p.count) }

// Positions returns where the word is in the document, in order: 0 for the first word of
// the text, and so on. Words that the analyser left out are counted too, and each value of
// a field with several starts 1,024 after the end of the last. The slice can change once
// Next is called again. The error is [ErrNoPositions] if the index does not have them: see
// [TextField.WithPositions].
func (p *Postings) Positions() ([]uint32, error) {
	if p.count == 0 {
		return nil, nil
	}
	f := &p.files[0]
	if !f.fd.places {
		return nil, fieldError(f.fd, ErrNoPositions)
	}
	if !p.known {
		err := p.places.move(p.next - 1)
		if err == nil {
			p.at, err = p.places.read(p.at[:0])
		}
		if err != nil {
			return nil, fieldError(f.fd, err)
		}
		p.known = true
	}
	return p.at, nil
}
