// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/internal/spelling"
)

// A search that passes over words finds the same as one that reads them all, however far
// it goes at a time.
func TestSkim(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	f := Text("text", whitespace.Analyzer)
	b, err := NewBuilder(f)
	if err != nil {
		t.Fatal(err)
	}
	for range 20_000 {
		w := make([]byte, 1+r.IntN(10))
		for i := range w {
			w[i] = byte('a' + min(r.IntN(26), r.IntN(26)))
		}
		if err := b.Add(f.Value(string(w))); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	ix, err := Open(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	words := ix.fields[0].words
	var all [][]byte
	if err := words.each(func(e *entry) error { all = append(all, slices.Clone(e.word)); return nil }); err != nil {
		t.Fatal(err)
	}
	read := 0
	for range 300 {
		word := slices.Clone(all[r.IntN(len(all))])
		word[r.IntN(len(word))] = 'z'
		a := alike{whole: spelling.New(word, 2, false), begins: spelling.New(word, 2, true), typing: r.IntN(2) == 0}
		var want, got []uint32
		plain, plainBegins := spelling.New(word, 2, false), spelling.New(word, 2, true)
		for i, w := range all {
			if plain.Like(w) || a.typing && plainBegins.Like(w) {
				want = append(want, uint32(i))
			}
		}
		var e entry
		err := words.skim(&e, func(e *entry, shared int) ([]byte, bool, error) {
			read++
			if a.has(e.word, shared) {
				got = append(got, e.number)
				return nil, false, nil
			}
			next, end := a.skip()
			return next, end, nil
		})
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s: %d words, not %d, and error %v", word, len(got), len(want), err)
		}
	}
	if read > 300*len(all)/3 {
		t.Errorf("read %d words of %d", read/300, len(all))
	}

	stop := errors.New("stop")
	if err := words.skim(new(entry), func(*entry, int) ([]byte, bool, error) { return nil, false, stop }); err != stop {
		t.Error(err)
	}
}

func TestAhead(t *testing.T) {
	b, err := NewBuilder(dTag)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 40 * wordsPerBlock {
		if err := b.Add(dTag.Value(fmt.Sprintf("%04d", i))); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	ix, err := Open(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	w := ix.fields[0].words
	for from := range 40 {
		for n := from * wordsPerBlock; n < 40*wordsPerBlock+3; n++ {
			if got, want := w.ahead(from, fmt.Appendf(nil, "%04d", n)), min(n/wordsPerBlock, 39); got != want {
				t.Fatalf("word %d from block %d: block %d, not %d", n, from, got, want)
			}
		}
	}
}

func TestSkimDamaged(t *testing.T) {
	ix, err := Open(rewrite(t, sound(t), func(p *parts) {
		p.edit(wordsSection, atText, func(b []byte) []byte {
			b[len(b)-1] = 0 // zz, which is last, no times in its document
			return b
		})
	}))
	if err != nil {
		t.Fatal(err)
	}
	for word, want := range map[string]string{"zz": `field "text": word 42`, "aaa": ""} { // which stops before the damage
		_, err := ix.NewSearcher().Count(t.Context(), dText.Match(word).Fuzzy(1), Filter{})
		checkDamage(t, err, want)
	}
}
