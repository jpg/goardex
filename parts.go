// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"math/bits"
	"slices"
	"sort"
)

// partIndex is a text field's Parts section. For every three bytes that are side by side in
// a word it has the blocks of words where they are, so that a search inside words reads
// only those. A 0 follows each word, so two bytes of a word always begin some three.
type partIndex struct {
	blocks uint64 // of words
	rows   []byte
	data   []byte
}

const (
	partsHeader = 8
	partsRow    = 8
	partSize    = 3  // bytes that a row is for
	partShift   = 40 // of those in a row; where the blocks start is below them
	perBlock    = 256
)

// partMaker lays out a Parts section.
type partMaker struct {
	ids   map[uint32]uint32
	lists []partList
	word  []byte
}

type partList struct {
	three uint32
	next  uint32 // the first block that can follow
	data  []byte
}

func newPartMaker() *partMaker { return &partMaker{ids: map[uint32]uint32{}} }

func three(b []byte) uint32 { return uint32(b[0])<<16 | uint32(b[1])<<8 | uint32(b[2]) }

// add adds a word. Words come in order. shared is how many bytes it begins with that
// the word before it in its block begins with too.
func (p *partMaker) add(number uint32, word []byte, shared int) {
	block := number / wordsPerBlock
	p.word = append(append(p.word[:0], word...), 0)
	for i := max(shared-partSize+1, 0); i+partSize <= len(p.word); i++ {
		k := three(p.word[i:])
		id, ok := p.ids[k]
		if !ok {
			id = uint32(len(p.lists))
			p.ids[k] = id
			p.lists = append(p.lists, partList{three: k})
		}
		if l := &p.lists[id]; l.next <= block {
			l.data = binary.AppendUvarint(l.data, uint64(block-l.next))
			l.next = block + 1
		}
	}
}

func (p *partMaker) section() []byte {
	slices.SortFunc(p.lists, func(a, b partList) int { return cmp.Compare(a.three, b.three) })
	out := le.AppendUint32(nil, uint32(len(p.lists)))
	out = le.AppendUint32(out, 0)
	at := uint64(0)
	for _, l := range p.lists {
		out = le.AppendUint64(out, uint64(l.three)<<partShift|at)
		at += uint64(len(l.data))
	}
	out = slices.Grow(out, int(at))
	for _, l := range p.lists {
		out = append(out, l.data...)
	}
	return out
}

func openParts(data []byte, blocks int) (*partIndex, error) {
	if len(data) < partsHeader {
		return nil, damaged("parts of words are cut short")
	}
	size := uint64(le.Uint32(data)) * partsRow
	if size > uint64(len(data)-partsHeader) {
		return nil, damaged("parts of words are cut short")
	}
	p := &partIndex{blocks: uint64(blocks), rows: data[partsHeader : partsHeader+size], data: data[partsHeader+size:]}
	last, end := int64(-1), uint64(0)
	for i := range p.len() {
		k, start := p.row(i)
		if int64(k) <= last || start < end || i == 0 && start != 0 || start > uint64(len(p.data)) {
			return nil, damaged("part %d of words", i)
		}
		last, end = int64(k), start
	}
	return p, nil
}

func (p *partIndex) len() int { return len(p.rows) / partsRow }

func (p *partIndex) row(i int) (three uint32, start uint64) {
	v := le.Uint64(p.rows[i*partsRow:])
	return uint32(v >> partShift), v & (1<<partShift - 1)
}

// from returns the first row for k or something after it.
func (p *partIndex) from(k uint32) int {
	return sort.Search(p.len(), func(i int) bool { at, _ := p.row(i); return at >= k })
}

// list returns the blocks of a row, as they are in the file.
func (p *partIndex) list(i int) partBlocks {
	_, start := p.row(i)
	end := uint64(len(p.data))
	if i+1 < p.len() {
		_, end = p.row(i + 1)
	}
	return partBlocks{data: p.data[start:end], blocks: p.blocks}
}

// partBlocks reads the blocks of one row in turn.
type partBlocks struct {
	data   []byte
	next   uint64 // the first block that can follow
	blocks uint64
}

func (l *partBlocks) read() (uint32, error) {
	gap, n := uvarint(l.data)
	if n == 0 || gap >= l.blocks-l.next {
		return 0, damaged("the blocks of a part of words")
	}
	l.data = l.data[n:]
	at := l.next + gap
	l.next = at + 1
	return uint32(at), nil
}

// partFinder finds blocks of words, and uses its memory again.
type partFinder struct {
	found []uint32
	marks []uint64
	lists []partBlocks
}

// find returns the blocks of words that can have a part of two bytes or more. Every
// block that has it is there, and perhaps others.
func (f *partFinder) find(p *partIndex, part []byte) ([]uint32, error) {
	f.found, f.lists = f.found[:0], f.lists[:0]
	if len(part) < partSize {
		return f.either(p, part)
	}
	for i := range len(part) - partSize + 1 {
		k := three(part[i:])
		at := p.from(k)
		if at == p.len() {
			return nil, nil
		}
		if has, _ := p.row(at); has != k {
			return nil, nil
		}
		f.lists = append(f.lists, p.list(at))
	}
	slices.SortFunc(f.lists, func(a, b partBlocks) int { return cmp.Compare(len(a.data), len(b.data)) })
	for l := f.lists[0]; len(l.data) > 0; {
		b, err := l.read()
		if err != nil {
			return nil, err
		}
		f.found = append(f.found, b)
	}
	for _, l := range f.lists[1:] {
		if len(l.data) > perBlock*len(f.found) {
			break // reading the blocks takes less time than reading where they are
		}
		if err := f.keep(l); err != nil {
			return nil, err
		}
	}
	return f.found, nil
}

// keep leaves only the blocks that are also in l.
func (f *partFinder) keep(l partBlocks) error {
	kept, i := 0, 0
	for len(l.data) > 0 && i < len(f.found) {
		b, err := l.read()
		if err != nil {
			return err
		}
		for i < len(f.found) && f.found[i] < b {
			i++
		}
		if i < len(f.found) && f.found[i] == b {
			f.found[kept] = b
			kept, i = kept+1, i+1
		}
	}
	f.found = f.found[:kept]
	return nil
}

// either finds the blocks with any three bytes that begin with these two.
func (f *partFinder) either(p *partIndex, two []byte) ([]uint32, error) {
	size := int(p.blocks+63) / 64
	f.marks = slices.Grow(f.marks[:0], size)[:size]
	clear(f.marks)
	low := three([]byte{two[0], two[1], 0})
	for i := p.from(low); i < p.len(); i++ {
		if k, _ := p.row(i); k > low+0xff {
			break
		}
		for l := p.list(i); len(l.data) > 0; {
			b, err := l.read()
			if err != nil {
				return nil, err
			}
			f.marks[b/64] |= 1 << (b % 64)
		}
	}
	for i, m := range f.marks {
		for ; m != 0; m &= m - 1 {
			f.found = append(f.found, uint32(64*i+bits.TrailingZeros64(m)))
		}
	}
	return f.found, nil
}

// eachInside reads every word that has part in it, in order.
func (fd *fieldData) eachInside(f *partFinder, e *entry, part []byte, do func(*entry) error) error {
	if fd.parts == nil || len(part) < partSize-1 {
		return fd.words.each(func(e *entry) error {
			if bytes.Contains(e.word, part) {
				return do(e)
			}
			return nil
		})
	}
	found, err := f.find(fd.parts, part)
	if err != nil {
		return err
	}
	for _, i := range found {
		for b := fd.words.block(int(i)); b.left > 0; {
			if err := b.next(e); err != nil {
				return err
			}
			if bytes.Contains(e.word, part) {
				if err := do(e); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// verifyParts makes the section again and compares.
func verifyParts(data []byte, made *partMaker) error {
	if !bytes.Equal(data, made.section()) {
		return damaged("parts are not those of the words")
	}
	return nil
}
