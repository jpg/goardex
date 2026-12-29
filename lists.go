// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"hash/maphash"
	"math/bits"
	"slices"
)

// lists holds the words of a field and where each is, while an index is built. Most of
// a Builder's memory is here, so a list is kept as bytes: for each document,
// how far it is from the one before, and how often it has the word if that is
// more than once. If the field keeps positions, those of each document follow it,
// as they are in a file. Lists grow in small pieces that share large blocks, so that
// growing one copies nothing and leaves nothing for the garbage collector.
type lists struct {
	words  []wordList
	slots  []slot // a hash table of the words, at most three quarters full
	texts  arena  // each word, after its length
	arena         // the pieces
	places bool   // whether it keeps positions
}

// slot is a place in a hash table. A Go map would do instead of the table, but there are
// millions of words, and most of its memory would go to strings and to room for more.
type slot struct {
	hash uint32
	next uint32 // one more than the word's number, or 0 if the slot is empty
}

// wordList is one word's documents. The first is here, since most words are in
// no other, and the rest are in pieces.
type wordList struct {
	text        uint32 // where the word is in texts, in units of textUnit bytes
	n           uint32 // how many documents
	last        uint32
	first       uint32
	firstCount  uint32
	most        uint32 // the largest count
	head, piece uint32 // the first piece and the last, in units of pieceUnit bytes
	at          uint16 // bytes used of the last piece
	size        uint8  // its place in pieceSizes
	started     bool   // whether it has a piece
}

const (
	textUnit  = 4
	maxTexts  = (1 << 32) / (blockBytes / textUnit) // 16 GB
	pieceUnit = 16
	linkBytes = 4                                    // at the end of a piece: where the next one is
	maxBlocks = (1 << 32) / (blockBytes / pieceUnit) // 64 GB
)

// pieceSizes are the sizes a list's pieces go through, in bytes.
var pieceSizes = [...]uint16{16, 32, 48, 64, 96, 128, 192, 256, 384, 512, 768, 1024, 1536, 2048, 3072, 4096}

var errFull = errors.New("goardex: too many words for one Builder")

// full reports whether n more entries might not fit, with so many bytes of
// positions and of words that may be new. An entry takes at most 10 bytes, so it starts one piece at most, and a
// block has room for 256 of the largest. Half of that allows for the ends of blocks.
// So does twice the room for positions, as a piece is three quarters full at least, and
// for words, as they are short beside a block. The 8 are the smaller blocks.
func (l *lists) full(n, places, words int) bool {
	words += n * (binary.MaxVarintLen32 + textUnit)
	return uint64(len(l.blocks))+uint64(n)/128+uint64(places)/(blockBytes/2)+1+8 > maxBlocks ||
		uint64(len(l.texts.blocks))+uint64(words)/(blockBytes/2)+1+8 > maxTexts
}

var wordSeed = maphash.MakeSeed()

// hashWord is not the same in another run of a program, so nothing that is written may
// depend on it.
func hashWord(word []byte) uint32 {
	n := len(word)
	var a, b uint64
	switch {
	case n > 16:
		return uint32(maphash.Bytes(wordSeed, word) >> 32)
	case n > 8:
		a, b = le.Uint64(word), le.Uint64(word[n-8:])
	case n >= 4:
		a, b = uint64(le.Uint32(word)), uint64(le.Uint32(word[n-4:]))
	case n > 0:
		a, b = uint64(word[0])|uint64(word[n/2])<<8, uint64(word[n-1])
	}
	hi, lo := bits.Mul64(a^wordKeys[0], b^wordKeys[1]^uint64(n)<<56)
	return uint32(hi ^ lo)
}

var wordKeys = [2]uint64{maphash.String(wordSeed, "a"), maphash.String(wordSeed, "b")}

// word returns a word, given its number.
func (l *lists) word(number uint32) []byte {
	b := l.texts.from(l.words[number].text, textUnit)
	size, n := binary.Uvarint(b)
	return b[n : n+int(size)]
}

// find returns the number of a word, given its hash too.
func (l *lists) find(word []byte, hash uint32) (number uint32, ok bool) {
	if len(l.slots) == 0 {
		return 0, false
	}
	last := uint32(len(l.slots) - 1)
	for i := hash & last; ; i = (i + 1) & last {
		s := l.slots[i]
		if s.next == 0 {
			return 0, false
		}
		if s.hash == hash && bytes.Equal(l.word(s.next-1), word) {
			return s.next - 1, true
		}
	}
}

// findAll finds words that are all different, and returns their bytes together. Most of
// the time goes to waiting for memory, so it takes one step for all of them before the
// next, for the processor to wait for many at once.
func (l *lists) findAll(words []added) (size int) {
	if len(l.slots) > 0 {
		last := uint32(len(l.slots) - 1)
		for i := range words {
			words[i].id = l.slots[words[i].hash&last].next // most are in their first slot
		}
		for i := range words {
			if id := words[i].id; id != 0 {
				words[i].id = l.words[id-1].text
			}
		}
		for i := range words {
			words[i].fresh = l.texts.from(words[i].id, textUnit)[0] == 0
		}
	}
	for i := range words {
		w := &words[i]
		number, ok := l.find(w.word, w.hash)
		w.id, w.fresh = number, !ok
		size += len(w.word)
	}
	return size
}

// add adds a word that is not there yet, in no document, and returns its number.
func (l *lists) add(word []byte, hash uint32) uint32 {
	if 4*len(l.words) >= 3*len(l.slots) {
		old := l.slots
		l.slots = make([]slot, max(16, 2*len(old)))
		for _, s := range old {
			if s.next != 0 {
				l.fill(s)
			}
		}
	}
	var size [binary.MaxVarintLen32]byte
	n := binary.PutUvarint(size[:], uint64(len(word)))
	at := l.texts.take(n+len(word), textUnit)
	b := l.texts.from(at, textUnit)
	copy(b, size[:n])
	copy(b[n:], word)
	l.words = append(l.words, wordList{text: at})
	l.fill(slot{hash, uint32(len(l.words))})
	return uint32(len(l.words) - 1)
}

// fill puts a word in the first empty slot for it.
func (l *lists) fill(s slot) {
	last := uint32(len(l.slots) - 1)
	i := s.hash & last
	for l.slots[i].next != 0 {
		i = (i + 1) & last
	}
	l.slots[i] = s
}

// sorted returns the numbers of the words, in order of their bytes.
func (l *lists) sorted() []uint32 {
	// Most words differ in their first 8 bytes, and those are quick to compare.
	type word struct {
		start  uint64
		number uint32
	}
	words := make([]word, len(l.words))
	for i := range words {
		var start [8]byte
		copy(start[:], l.word(uint32(i)))
		words[i] = word{binary.BigEndian.Uint64(start[:]), uint32(i)}
	}
	slices.SortFunc(words, func(a, b word) int {
		if a.start != b.start {
			return cmp.Compare(a.start, b.start)
		}
		return bytes.Compare(l.word(a.number), l.word(b.number))
	})
	numbers := make([]uint32, len(words))
	for i, w := range words {
		numbers[i] = w.number
	}
	return numbers
}

func (l *lists) bytes(piece uint32, size uint8) []byte {
	return l.from(piece, pieceUnit)[:pieceSizes[size]]
}

// put records that a word is in a document count times, and where. A word's
// documents come in increasing order.
func (l *lists) put(word, doc, count uint32, places []byte) {
	w := &l.words[word]
	w.n++
	w.most = max(w.most, count)
	if w.n == 1 {
		w.first, w.firstCount, w.last = doc, count, doc
		l.write(w, places)
		return
	}
	var entry [2 * binary.MaxVarintLen64]byte
	gap := uint64(doc-w.last-1) << 1
	w.last = doc
	n := 0
	if count == 1 {
		n = binary.PutUvarint(entry[:], gap)
	} else {
		n = binary.PutUvarint(entry[:], gap|1)
		n += binary.PutUvarint(entry[n:], uint64(count))
	}
	l.write(w, entry[:n])
	l.write(w, places)
}

// write adds bytes to a list.
func (l *lists) write(w *wordList, rest []byte) {
	if len(rest) == 0 {
		return
	}
	if !w.started {
		w.head, w.started = l.take(int(pieceSizes[0]), pieceUnit), true
		w.piece = w.head
	}
	b := l.bytes(w.piece, w.size)
	for {
		copied := copy(b[w.at:len(b)-linkBytes], rest)
		w.at += uint16(copied)
		if rest = rest[copied:]; len(rest) == 0 {
			return
		}
		link := b[len(b)-linkBytes:]
		if int(w.size) < len(pieceSizes)-1 {
			w.size++
		}
		w.piece, w.at = l.take(int(pieceSizes[w.size]), pieceUnit), 0
		le.PutUint32(link, w.piece)
		b = l.bytes(w.piece, w.size)
	}
}

// wordDocs is what a list says of one word. Its memory is used again.
type wordDocs struct {
	docs, counts []uint32
	places       []byte   // its record in Positions, but for the jumps
	jumps        []uint64 // where in places every 128th document begins, but for the first
}

// read reads a word's list.
func (l *lists) read(word uint32, to *wordDocs) {
	w := &l.words[word]
	to.docs, to.counts, to.places, to.jumps = to.docs[:0], to.counts[:0], to.places[:0], to.jumps[:0]
	if w.n == 0 {
		return
	}
	size, at := uint8(0), 0
	var b []byte
	if w.started {
		b = l.bytes(w.head, 0)
	}
	next := func() byte {
		if at == len(b)-linkBytes {
			piece := le.Uint32(b[at:])
			if int(size) < len(pieceSizes)-1 {
				size++
			}
			b, at = l.bytes(piece, size), 0
		}
		at++
		return b[at-1]
	}
	number := func() uint64 {
		v := uint64(0)
		for shift := 0; ; shift += 7 {
			c := next()
			v |= uint64(c&0x7f) << shift
			if c < 0x80 {
				return v
			}
		}
	}
	doc, count := w.first, w.firstCount
	for i := range w.n {
		if i > 0 {
			v := number()
			doc += uint32(v>>1) + 1
			if count = 1; v&1 != 0 {
				count = uint32(number())
			}
			if l.places && i%placesEach == 0 {
				to.jumps = append(to.jumps, uint64(len(to.places)))
			}
		}
		to.docs, to.counts = append(to.docs, doc), append(to.counts, count)
		for left := count; l.places && left > 0; {
			c := next()
			to.places = append(to.places, c)
			if c < 0x80 {
				left--
			}
		}
	}
}

// appendPlaces appends the word's record in Positions. Its jumps count from the
// start of the record.
func (d *wordDocs) appendPlaces(b []byte) []byte {
	for _, at := range d.jumps {
		b = le.AppendUint64(b, uint64(8*len(d.jumps))+at)
	}
	return append(b, d.places...)
}

// arena hands out small pieces of large blocks. So there is little for the garbage
// collector to do, and a piece never moves.
type arena struct {
	blocks [][]byte // the first few are smaller, because most fields of a small index have few words
	used   int      // bytes taken from the last block
}

const (
	blockBytes = 1 << 20
	firstBlock = 1 << 12 // and each has twice the room of the one before, up to blockBytes
)

// take returns where a new piece is, in units of so many bytes.
func (a *arena) take(size, unit int) uint32 {
	size = alignUp(size, unit)
	if n := len(a.blocks); n == 0 || a.used+size > len(a.blocks[n-1]) {
		a.blocks = append(a.blocks, make([]byte, max(size, min(firstBlock<<min(n, 8), blockBytes))))
		a.used = 0
	}
	at := ((len(a.blocks)-1)*blockBytes + a.used) / unit
	a.used += size
	return uint32(at)
}

// from returns the block that a piece is in, from there on.
func (a *arena) from(at uint32, unit int) []byte {
	each := uint32(blockBytes / unit)
	return a.blocks[at/each][int(at%each)*unit:]
}
