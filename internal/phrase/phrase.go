// SPDX-License-Identifier: Apache-2.0

// Package phrase finds words that are in the right order and close together.
package phrase

import "math"

const (
	// Between is how far the first word of a field's second value is from the
	// last word of its first.
	Between = 1024
	// MostNear is the most words that a phrase can allow among its own.
	MostNear = 1000
)

// Word is one word of a phrase.
type Word struct {
	List int    // which of the lists of positions is its own
	Gap  uint32 // how far it is from the word before it; 0 for the first
}

// Near returns how many more words a phrase can have among its own, given how
// many somebody allows, so that it cannot go from one value to the next. It
// returns false if the phrase itself is too long for that.
func Near(words []Word, allowed uint32) (uint32, bool) {
	longest := uint32(0)
	for _, w := range words {
		longest = max(longest, w.Gap)
	}
	if longest >= Between {
		return 0, false
	}
	return min(allowed, Between-1-longest), true
}

// Finder counts phrases, and uses its memory again.
type Finder struct{ at []int }

// Count returns how many places a phrase begins at, given where each different
// word is, in order. The words can have up to near more among them in all.
func (f *Finder) Count(words []Word, lists [][]uint32, near uint32) uint32 {
	return f.find(words, lists, near, math.MaxUint32, nil)
}

// Any reports whether there is a phrase.
func (f *Finder) Any(words []Word, lists [][]uint32, near uint32) bool {
	return f.find(words, lists, near, 1, nil) > 0
}

// Each calls found for each of those places, with where each word of the phrase is in
// its list.
func (f *Finder) Each(words []Word, lists [][]uint32, near uint32, found func(at []int)) {
	f.find(words, lists, near, math.MaxUint32, found)
}

// find stops when it has found most.
func (f *Finder) find(words []Word, lists [][]uint32, near, most uint32, each func(at []int)) uint32 {
	f.at = f.at[:0]
	for range words {
		f.at = append(f.at, 0)
	}
	found := uint32(0)
	for i, start := range lists[words[0].List] {
		f.at[0] = i
		// The nearest place for each word leaves the most room for the next.
		last, left, ok := uint64(start), uint64(near), true
		for i := 1; i < len(words) && ok; i++ {
			list, want := lists[words[i].List], last+uint64(words[i].Gap)
			at := f.at[i]
			for at < len(list) && uint64(list[at]) < want {
				at++
			}
			f.at[i] = at
			if at == len(list) {
				return found
			}
			last = uint64(list[at])
			more := last - want
			ok = more <= left
			left -= min(more, left)
		}
		if ok {
			found++
			if each != nil {
				each(f.at)
			}
			if found == most {
				return found
			}
		}
	}
	return found
}
