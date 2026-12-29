// SPDX-License-Identifier: Apache-2.0

// Package spelling compares words that may have typing errors.
package spelling

import (
	"math"
	"slices"
	"unicode/utf8"
)

// Word is a word to compare others with. It is for one goroutine at a time.
//
// It goes through the other word a letter at a time. After as many as i, only the
// beginnings of the word with i-most to i+most letters can be alike, since any other has
// more mistakes than that in its length alone. So a few bits say all there is to know of
// them, and a list's next word goes on from the letters that it shares with the last.
type Word struct {
	letters []rune // the word's, with most before and enough after that are no letter
	last    int    // how many the word has
	most    int
	begins  bool
	steps   []step // what is known after each letter of the other word, and before the first

	like    bool // the last answer
	settled int  // how many bytes of the other word were enough for it
	next    []byte
	end     bool
	odd     bool // whether a byte that is no UTF-8 can be one of the letters
}

// step is what is known after i letters of the other word. In near and same, bit b is for
// the beginning of the word with i-most+b letters.
type step struct {
	near   [mostMistakes + 1]uint8 // those that are the same but for so many mistakes, or fewer
	same   uint8                   // those that the letter before this one can go after
	letter rune                    // the last
	size   int                     // of the letters so far, in bytes; math.MaxInt if more bytes can change them
}

const mostMistakes = 2

// New returns a word that may have some mistakes: one for every four characters, and
// no more than most, which is 2 at the most. If begins is set, it may be the beginning of
// a word.
func New(word []byte, most int, begins bool) *Word {
	letters := []rune(string(word))
	w := &Word{last: len(letters), most: min(most, len(letters)/4), begins: begins, settled: math.MaxInt}
	w.odd = slices.Contains(letters, utf8.RuneError)
	w.letters = slices.Repeat([]rune{-1}, len(letters)+4*mostMistakes)
	copy(w.letters[w.most:], letters)
	first := step{letter: -1}
	for mistakes := range w.most + 1 { // letters that are left out
		first.near[mistakes] = (1<<(mistakes+1) - 1) << w.most
	}
	w.steps = append(make([]step, 0, len(letters)+2*mostMistakes+1), first)
	return w
}

// Like says whether the other word, or its beginning, is the same but for the mistakes.
// See
// [github.com/jpg/goardex.Query.Fuzzy] for what is a mistake.
func (w *Word) Like(other []byte) bool { return w.Next(other, 0) }

// Next is Like for a word that begins with the same bytes as the one before it, as many
// as shared. In a sorted list, that often settles it.
func (w *Word) Next(other []byte, shared int) bool {
	if shared < w.settled {
		w.like, w.settled = w.compare(other, shared)
	}
	return w.like
}

// Skip says how far a sorted list can go on, after Next said no: nothing before next is
// like the word. If end is set, nothing more is. next is nil if it can be the very next
// word. It is good until the next call.
func (w *Word) Skip() (next []byte, end bool) {
	if w.like || w.settled == math.MaxInt || w.odd {
		return nil, false
	}
	if w.end {
		return nil, true
	}
	return w.next, false
}

// add goes on to the other word's next letter, and reports whether anything can still be
// alike.
func (w *Word) add(letter rune, size int) bool {
	i := len(w.steps) - 1
	now, before := &w.steps[i], &step{}
	if i > 0 {
		before = &w.steps[i-1]
	}
	next := step{letter: letter, size: size}
	for b, l := range w.letters[i : i+2*w.most+1] {
		if l == letter {
			next.same |= 1 << b
		}
	}
	// Either the letter is right, or one mistake more explains it: another letter in its
	// place, one too many, one left out before it, or two that changed places.
	next.near[0] = now.near[0] & next.same
	for m := 1; m <= w.most; m++ {
		next.near[m] = now.near[m]&next.same | now.near[m-1] | now.near[m-1]>>1 | next.near[m-1]<<1 |
			before.near[m-1]&(next.same<<1)&(now.same>>1)
	}
	w.steps = append(w.steps, next)
	return next.near[w.most] != 0
}

// all reports whether the letters so far are the whole word, but for the mistakes.
func (w *Word) all() bool {
	i := len(w.steps) - 1
	b := w.last - i + w.most
	return b >= 0 && w.steps[i].near[w.most]>>b&1 != 0
}

func (w *Word) compare(other []byte, shared int) (like bool, settled int) {
	for len(w.steps) > 1 && w.steps[len(w.steps)-1].size > shared {
		w.steps = w.steps[:len(w.steps)-1]
	}
	at := w.steps[len(w.steps)-1].size
	if w.begins && w.all() { // no letters
		return true, 0
	}
	for at < len(other) {
		r, n := rune(other[at]), 1
		if r >= utf8.RuneSelf {
			r, n = utf8.DecodeRune(other[at:])
		}
		start := at
		at += n
		size := at
		if r == utf8.RuneError || w.steps[len(w.steps)-1].size == math.MaxInt {
			size = math.MaxInt // with more bytes, the last ones can be another letter
		}
		more := w.add(r, size)
		if w.begins && w.all() {
			return true, size
		}
		if !more {
			if size < math.MaxInt {
				w.skip(other[:start])
			}
			return false, size
		}
	}
	return w.all(), math.MaxInt
}

// skip finds what can follow a beginning, now that with the last letter after it there are
// too many mistakes. Without that there were as many as there can be, or it would only be
// one more. So the next letter must be right. If it is the first of two that changed places,
// it is also right after one letter too many.
func (w *Word) skip(beginning []byte) {
	i := len(w.steps) - 2
	letter, now := w.steps[i+1].letter, w.steps[i]
	best := rune(math.MaxInt32)
	for b, l := range w.letters[i : i+2*w.most+1] {
		if l > letter && now.near[w.most]>>b&1 != 0 {
			best = min(best, l)
		}
	}
	w.next = append(w.next[:0], beginning...)
	if w.end = false; best < math.MaxInt32 {
		w.next = utf8.AppendRune(w.next, best)
	} else if len(w.next) > 0 {
		w.next[len(w.next)-1]++ // UTF-8 has no byte 255
	} else {
		w.end = true
	}
}

// Corrections calls f with every word that one mistake in a to z, or in the order of
// the letters, can have turned into this one. f must not keep it.
func Corrections(word []byte, f func([]byte)) {
	letters := []rune(string(word))
	var b []byte
	try := func(i, skip int, instead ...rune) {
		b = append(append(append(b[:0], string(letters[:i])...), string(instead)...), string(letters[i+skip:])...)
		f(b)
	}
	for i := range len(letters) + 1 {
		for c := 'a'; c <= 'z'; c++ {
			try(i, 0, c)
			if i < len(letters) {
				try(i, 1, c)
			}
		}
		if i < len(letters) {
			try(i, 1)
		}
		if i+1 < len(letters) {
			try(i, 2, letters[i+1], letters[i])
		}
	}
}
