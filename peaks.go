// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"slices"
	"sort"
)

// peaks is a text field's Peaks section. For each block of a common word's
// documents it has the last one, and the most that the word can add to a score
// there, so that a search can pass over documents that cannot be among the best.
type peaks struct {
	words      uint32
	blocks     uint64
	rows       []byte
	last, most []byte
}

const (
	peaksHeader = 8
	peaksRow    = 16
	perPeak     = 64 // documents in a block; words with no more are left out
	peakTop     = 1<<16 - 1
	topCount    = 10 // a row has the word's tenth best
)

var defaultBM25 = BM25{K1: 1.2, B: 0.75}

func peakBlocks(df uint32) uint64 { return (uint64(df) + perPeak - 1) / perPeak }

// peak is a word's score as a part of the most that any could be, in units of
// 1/peakTop, rounded down.
func (f *factors) peak(count, length uint64) uint16 {
	return uint16(float64(f.score(count, length) * peakTop))
}

// peakMaker lays out a Peaks section.
type peakMaker struct {
	peaks
	f factors
}

func newPeakMaker(total uint64, docs uint32) *peakMaker {
	return &peakMaker{f: defaultBM25.factors(1, float64(total)/float64(docs))}
}

// add adds a word that is in more than perPeak documents. Words come in order.
func (p *peakMaker) add(number uint32, docs, counts []uint32, length func(doc uint32) uint64) {
	first := p.blocks
	var top tops
	for i := 0; i < len(docs); i += perPeak {
		end := min(i+perPeak, len(docs))
		most := uint16(0)
		for j := i; j < end; j++ {
			v := p.f.peak(uint64(counts[j]), length(docs[j]))
			most = max(most, v)
			top.add(v)
		}
		p.last = le.AppendUint32(p.last, docs[end-1])
		p.most = le.AppendUint16(p.most, most+1)
		p.blocks++
	}
	p.words++
	p.rows = le.AppendUint64(p.rows, first)
	p.rows = le.AppendUint32(p.rows, number)
	p.rows = le.AppendUint16(p.rows, top[topCount-1])
	p.rows = le.AppendUint16(p.rows, 0)
}

// section returns nil if there is nothing to say.
func (p *peakMaker) section() []byte {
	if p.words == 0 {
		return nil
	}
	out := make([]byte, 0, peaksHeader+len(p.rows)+len(p.last)+len(p.most))
	out = le.AppendUint32(out, p.words)
	out = le.AppendUint32(out, 0)
	return append(append(append(out, p.rows...), p.last...), p.most...)
}

// tops is the best few numbers, the largest first.
type tops [topCount]uint16

func (t *tops) add(v uint16) {
	if v <= t[topCount-1] {
		return
	}
	i := topCount - 1
	for ; i > 0 && t[i-1] < v; i-- {
		t[i] = t[i-1]
	}
	t[i] = v
}

func openPeaks(data []byte, words uint32) (*peaks, error) {
	if len(data) < peaksHeader {
		return nil, damaged("peaks are cut short")
	}
	p := &peaks{words: le.Uint32(data)}
	size := uint64(p.words) * peaksRow
	if p.words > words || size > uint64(len(data)-peaksHeader) {
		return nil, damaged("peaks of %d words of %d", p.words, words)
	}
	p.rows = data[peaksHeader : peaksHeader+size]
	rest := data[peaksHeader+size:]
	if len(rest)%6 != 0 {
		return nil, damaged("peaks do not end where they should")
	}
	p.blocks = uint64(len(rest) / 6)
	p.last, p.most = rest[:4*p.blocks], rest[4*p.blocks:]
	first, number := uint64(0), int64(-1)
	for i := range int(p.words) {
		row := p.rows[i*peaksRow:]
		f, n := le.Uint64(row), le.Uint32(row[8:])
		if i == 0 && f != 0 || f < first || f > p.blocks || int64(n) <= number || n >= words {
			return nil, damaged("peaks %d", i)
		}
		first, number = f, int64(n)
	}
	return p, nil
}

// find returns the last document and the peak of each of a word's blocks, and
// the word's tenth best.
func (p *peaks) find(number, df uint32) (last, most []byte, tenth uint16, err error) {
	i := sort.Search(int(p.words), func(i int) bool { return le.Uint32(p.rows[i*peaksRow+8:]) >= number })
	if i == int(p.words) || le.Uint32(p.rows[i*peaksRow+8:]) != number {
		return nil, nil, 0, damaged("no peaks of word %d", number)
	}
	row := p.rows[i*peaksRow:]
	lo, hi := le.Uint64(row), p.blocks
	if i+1 < int(p.words) {
		hi = le.Uint64(row[peaksRow:])
	}
	if hi-lo != peakBlocks(df) {
		return nil, nil, 0, damaged("%d peaks of word %d, which is in %d documents", hi-lo, number, df)
	}
	return p.last[4*lo : 4*hi], p.most[2*lo : 2*hi], le.Uint16(row[12:]), nil
}

// verifyPeaks makes the section again and compares.
func (fd *fieldData) verifyPeaks(data []byte, made *peakMaker) error {
	if !slices.Equal(data, made.section()) {
		return damaged("peaks are not those of the words")
	}
	return nil
}
