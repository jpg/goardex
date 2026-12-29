// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"math/bits"
)

// recent finds the words of one document again. Most of them are there more than once, and
// this fits in a cache that is close to the processor, which a field's vocabulary does not.
type recent struct {
	slots []recentSlot
	last  uint32 // of the slots in use, the last
	round uint32 // a slot of another round is empty
}

type recentSlot struct{ round, hash, at uint32 }

// reset forgets every word.
func (r *recent) reset() {
	r.last = 0
	r.next()
}

func (r *recent) next() {
	if r.round++; r.round == 0 {
		clear(r.slots)
		r.round = 1
	}
}

// fit makes room for n words, those in added included.
func (r *recent) fit(n int, added []added) {
	size := 1 << bits.Len(uint(2*n))
	if size <= int(r.last)+1 {
		return
	}
	if size > len(r.slots) {
		r.slots = make([]recentSlot, size)
	}
	r.last = uint32(size - 1)
	r.next()
	for at := range added {
		i := added[at].hash & r.last
		for r.slots[i].round == r.round {
			i = (i + 1) & r.last
		}
		r.slots[i] = recentSlot{r.round, added[at].hash, uint32(at)}
	}
}

// find returns the place of a word in added, or puts it at the end.
func (r *recent) find(word []byte, all []added) (int, []added) {
	hash := hashWord(word)
	for i := hash & r.last; ; i = (i + 1) & r.last {
		s := &r.slots[i]
		if s.round != r.round {
			*s = recentSlot{r.round, hash, uint32(len(all))}
			return len(all), append(all, added{word: word, hash: hash})
		}
		if s.hash == hash && bytes.Equal(all[s.at].word, word) {
			return int(s.at), all
		}
	}
}
