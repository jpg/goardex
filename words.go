// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"math"
	"sort"

	"github.com/jpg/goaring"
)

// words is a field's Words section, with its Matches.
type words struct {
	n       uint32
	docs    uint32
	total   uint64
	longest uint32
	kind    kind
	all     uint32 // documents in the index
	rows    []byte
	data    []byte
	matches []byte
	places  []byte // Positions
	keeps   bool   // whether it has positions
}

// entry is one word, and the documents that have it. Its memory is used again
// by the next word read into it.
type entry struct {
	word   []byte
	shared int // bytes that the word before it begins with too, as stored
	number uint32
	df     uint32
	doc    uint32 // the document, if df is 1
	count  uint32 // the word's count there
	record []byte // its record in Matches, if df is more
	places []byte // its record in Positions, if the field has them
}

// openWords reads the outline of a field's words. places is nil for a field
// without positions.
func openWords(data, matches, places []byte, k kind, n uint32) (*words, error) {
	if len(data) < wordsHeader {
		return nil, damaged("words are cut short")
	}
	w := &words{
		n: le.Uint32(data), docs: le.Uint32(data[4:]), total: le.Uint64(data[8:]), longest: le.Uint32(data[16:]),
		kind: k, all: n, data: data, matches: matches, places: places, keeps: places != nil,
	}
	if w.docs > n || w.longest > maxWord || k != textKind && w.total != 0 || k == keyKind && (w.n != n || w.docs != n) {
		return nil, damaged("%d words in %d documents of %d", w.n, w.docs, n)
	}
	blocks := (uint64(w.n) + wordsPerBlock - 1) / wordsPerBlock
	size := (blocks + 1) * wordsRow
	if size > uint64(len(data)-wordsHeader) {
		return nil, damaged("%d words do not fit", w.n)
	}
	w.rows = data[wordsHeader : wordsHeader+size]
	start, record, place := uint64(wordsHeader)+size, uint64(0), uint64(0)
	for i := range int(blocks) + 1 {
		row := w.rows[i*wordsRow:]
		s, r, p := le.Uint64(row), le.Uint64(row[8:]), le.Uint64(row[16:])
		if i == 0 && (s != start || r != 0 || p != 0) || s < start || r < record || p < place {
			return nil, damaged("block %d of words", i)
		}
		start, record, place = s, r, p
	}
	if start != uint64(len(data)) || record != uint64(len(matches)) || place != uint64(len(places)) {
		return nil, damaged("words do not end where they should")
	}
	return w, nil
}

// average is how many words a text has.
func (w *words) average() float64 { return float64(w.total) / float64(w.docs) }

func (w *words) blocks() int { return len(w.rows)/wordsRow - 1 }

// block is a place inside a block of words.
type block struct {
	w       *words
	data    []byte
	matches []byte
	places  []byte
	number  uint32
	left    int
}

func (w *words) block(i int) block {
	row := w.rows[i*wordsRow:]
	number := uint32(i) * wordsPerBlock
	return block{
		w:       w,
		data:    w.data[le.Uint64(row):le.Uint64(row[wordsRow:])],
		matches: w.matches[le.Uint64(row[8:]):le.Uint64(row[wordsRow+8:])],
		places:  w.places[le.Uint64(row[16:]):le.Uint64(row[wordsRow+16:])],
		number:  number,
		left:    int(min(wordsPerBlock, w.n-number)),
	}
}

func (b *block) uvarint(most uint64) (uint64, bool) {
	v, n := uvarint(b.data)
	if n == 0 || v > most {
		return 0, false
	}
	b.data = b.data[n:]
	return v, true
}

// next reads the block's next word into e, which must hold the one before it.
func (b *block) next(e *entry) error {
	if b.number%wordsPerBlock == 0 {
		e.word = e.word[:0]
	}
	rest := b.data
	same, n := uvarint(rest)
	if n == 0 || same > uint64(len(e.word)) {
		return b.bad()
	}
	rest = rest[n:]
	more, n := uvarint(rest)
	if n == 0 || same+more > uint64(b.w.longest) || more > uint64(len(rest)-n) {
		return b.bad()
	}
	rest = rest[n:]
	e.shared = int(same)
	e.word = append(e.word[:same], rest[:more]...)
	rest = rest[more:]
	df := uint64(1)
	if b.w.kind != keyKind {
		if df, n = uvarint(rest); n == 0 || df == 0 || df > uint64(b.w.docs) {
			return b.bad()
		}
		rest = rest[n:]
	}
	e.number, e.df, e.doc, e.count, e.record, e.places = b.number, uint32(df), 0, 1, nil, nil
	if df == 1 {
		doc, n := uvarint(rest)
		if n == 0 || doc >= uint64(b.w.all) {
			return b.bad()
		}
		rest = rest[n:]
		e.doc = uint32(doc)
		if b.w.kind == textKind {
			count, n := uvarint(rest)
			if n == 0 || count == 0 || count > math.MaxUint32 {
				return b.bad()
			}
			rest = rest[n:]
			e.count = uint32(count)
		}
	} else {
		size, n := uvarint(rest)
		if n == 0 || size > uint64(len(b.matches)) {
			return b.bad()
		}
		rest = rest[n:]
		e.record, b.matches = b.matches[:size:size], b.matches[size:]
	}
	if b.w.keeps {
		size, n := uvarint(rest)
		if n == 0 || size > uint64(len(b.places)) {
			return b.bad()
		}
		rest = rest[n:]
		e.places, b.places = b.places[:size:size], b.places[size:]
	}
	b.data = rest
	b.number++
	b.left--
	if b.left == 0 && len(b.data)+len(b.matches)+len(b.places) != 0 {
		return b.bad()
	}
	return nil
}

func (b *block) bad() error { return damaged("word %d", b.number) }

// first returns the first word of a block, or nil if it is damaged.
func (w *words) first(i int) []byte {
	b := w.block(i)
	if same, ok := b.uvarint(0); !ok || same != 0 {
		return nil
	}
	size, ok := b.uvarint(uint64(w.longest))
	if !ok || size > uint64(len(b.data)) {
		return nil
	}
	return b.data[:size]
}

// find reads the entry of a word, if there is one.
func (w *words) find(e *entry, word []byte) (bool, error) {
	i := sort.Search(w.blocks(), func(i int) bool { return bytes.Compare(w.first(i), word) > 0 }) - 1
	if i < 0 {
		return false, nil
	}
	b := w.block(i)
	for b.left > 0 {
		if err := b.next(e); err != nil {
			return false, err
		}
		if c := bytes.Compare(e.word, word); c >= 0 {
			return c == 0, nil
		}
	}
	return false, nil
}

// beginning reads every word that begins with prefix in turn.
func (w *words) beginning(e *entry, prefix []byte, f func(*entry) error) error {
	from := sort.Search(w.blocks(), func(i int) bool { return bytes.Compare(w.first(i), prefix) > 0 }) - 1
	for i := max(from, 0); i < w.blocks(); i++ {
		for b := w.block(i); b.left > 0; {
			if err := b.next(e); err != nil {
				return err
			}
			if bytes.HasPrefix(e.word, prefix) {
				if err := f(e); err != nil {
					return err
				}
			} else if bytes.Compare(e.word, prefix) > 0 {
				return nil
			}
		}
	}
	return nil
}

// read reads again the entry of a word that find found, given its number. find has read
// the block that far, so nothing there is damaged.
func (w *words) read(e *entry, number uint32) {
	for b := w.block(int(number / wordsPerBlock)); b.next(e) == nil && e.number != number; {
	}
}

// at reads the word with a number.
func (w *words) at(e *entry, number uint32) error {
	for b := w.block(int(number / wordsPerBlock)); ; {
		if err := b.next(e); err != nil || e.number == number {
			return err
		}
	}
}

// text returns the word of a key or keyword with a number. Like read, it needs a block
// that has been read before, so nothing there is damaged.
func (w *words) text(number uint32) string {
	var short [128]byte // most words fit, so that only the string is allocated
	word, b := short[:0], w.block(int(number/wordsPerBlock))
	for ; ; b.number++ {
		same, n := uvarint(b.data)
		more, m := uvarint(b.data[n:])
		rest := b.data[n+m:]
		word = append(word[:same], rest[:more]...)
		if b.number == number {
			return string(word)
		}
		rest = rest[more:]
		if w.kind == keywordKind { // how many documents, which a key does not say
			_, n = uvarint(rest)
			rest = rest[n:]
		}
		_, n = uvarint(rest) // the document, or the size of its record
		b.data = rest[n:]
	}
}

// each reads every word in turn.
func (w *words) each(f func(*entry) error) error {
	var e entry
	for i := range w.blocks() {
		for b := w.block(i); b.left > 0; {
			if err := b.next(&e); err != nil {
				return err
			}
			if err := f(&e); err != nil {
				return err
			}
		}
	}
	return nil
}

// inOrder is each, but checks that no word comes twice or too early.
func (w *words) inOrder(f func(*entry) error) error {
	var last []byte
	return w.each(func(e *entry) error {
		if e.number > 0 && bytes.Compare(last, e.word) >= 0 {
			return damaged("word %d is out of order", e.number)
		}
		last = append(last[:0], e.word...)
		return f(e)
	})
}

// skim is each for a search that knows what it can pass over. f is given how many bytes
// a word begins with that the last word it was given begins with too. It returns the
// first word that can matter after this one, or nil, and whether none can.
func (w *words) skim(e *entry, f func(e *entry, shared int) (next []byte, end bool, err error)) error {
	var next, first []byte
	var end bool
	for i := 0; i < w.blocks(); {
		b, shared := w.block(i), 0
		if i++; i < w.blocks() {
			first = w.first(i)
		}
		for b.left > 0 {
			if err := b.next(e); err != nil {
				return err
			}
			if shared = min(shared, e.shared); next != nil && bytes.Compare(e.word, next) < 0 {
				continue
			}
			var err error
			if next, end, err = f(e, shared); err != nil || end {
				return err
			}
			if shared = math.MaxInt; next != nil && i < w.blocks() && bytes.Compare(first, next) <= 0 {
				i = w.ahead(i, next)
				break
			}
		}
	}
	return nil
}

// ahead returns the last block from i on that begins with word or something before it.
// Block i does. It looks nearby first.
func (w *words) ahead(i int, word []byte) int {
	step := 1
	for i+step < w.blocks() && bytes.Compare(w.first(i+step), word) <= 0 {
		i += step
		step *= 2
	}
	return i + sort.Search(min(step, w.blocks()-i)-1, func(k int) bool { return bytes.Compare(w.first(i+k+1), word) > 0 })
}

// open reads an entry's record into set, and returns the word's counts, each
// less 1. The entry must have one.
func (w *words) open(e *entry, set *goaring.Bitmap) (array, error) {
	record, counts := e.record, array{}
	if w.kind == textKind {
		if len(record) == 0 || record[0] > 4 || record[0] == 3 {
			return array{}, damaged("counts of word %d", e.number)
		}
		var ok bool
		if counts, record, ok = takeArray(record[1:], uint64(e.df), record[0]); !ok {
			return array{}, damaged("counts of word %d are cut short", e.number)
		}
	}
	rest, err := set.Reopen(record)
	if err != nil {
		return array{}, damaged("documents of word %d: %v", e.number, err)
	}
	if len(rest) != 0 {
		return array{}, damaged("documents of word %d: %d bytes too many", e.number, len(rest))
	}
	return counts, checkSet(set, e.df, w.all)
}
