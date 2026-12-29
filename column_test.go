// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jpg/goaring"
)

// Strings are read out of the file as they are asked for. Every word was checked before
// that, once for all Columns, also those of a later generation that has the file too.
func TestStringsFromFile(t *testing.T) {
	key, tags := Key("id"), Keyword("tags")
	b, err := NewBuilder(key, tags)
	if err != nil {
		t.Fatal(err)
	}
	// Alike at the beginning, some longer than what is read without allocating, and
	// each tag in one document, a few or many.
	id := func(i int) string { return fmt.Sprintf("%s%04d", strings.Repeat("k", i/20), i*7%5000) }
	tagged := func(i int) []string {
		if i%9 == 0 {
			return nil
		}
		return []string{"", fmt.Sprintf("a%d", i%3), fmt.Sprintf("b%0*d", 1+i%200, i/4), fmt.Sprintf("c%d", i)}
	}
	for i := range 5000 {
		if err := b.Add(key.Value(id(i)), tags.Value(tagged(i)...)); err != nil {
			t.Fatal(err)
		}
	}
	var data bytes.Buffer
	if _, err := b.WriteTo(&data); err != nil {
		t.Fatal(err)
	}
	ix := opened(t, data.Bytes())
	later, err := compose([]*Index{ix}, []*goaring.Bitmap{goaring.Of(7)})
	if err != nil {
		t.Fatal(err)
	}
	read := func(ix *Index, deleted int) {
		ids, err1 := key.Column(ix)
		all, err2 := tags.Column(ix)
		if err := errors.Join(err1, err2); err != nil {
			t.Error(err)
			return
		}
		for i := range 5000 {
			if i == deleted {
				continue
			}
			if v, ok := ids.At(Doc(i)); !ok || v != id(i) {
				t.Errorf("document %d: key %q %v, not %q", i, v, ok, id(i))
			}
			if got := slices.Collect(all.All(Doc(i))); !slices.Equal(got, tagged(i)) {
				t.Errorf("document %d: %q, not %q", i, got, tagged(i))
			}
		}
	}
	var together sync.WaitGroup
	for range 4 {
		together.Go(func() { read(ix, -1) })
		together.Go(func() { read(later, 7) })
	}
	together.Wait()

	// Damage that comes after the check shows who checks again.
	w := ix.fields[0].words
	w.data[le.Uint64(w.rows[3*wordsRow:])] = 1
	for name, ix := range map[string]*Index{"the same": ix, "a later one": later} {
		if _, err := key.Column(ix); err != nil {
			t.Errorf("%s reads every word again: %v", name, err)
		}
	}
	_, err = key.Column(opened(t, data.Bytes()))
	checkDamage(t, err, `field "id": word 48`)
}

// A document without a value has the number 0, which is no word if none has one. With
// offsets it has no number at all, so a 0 there is wrong.
func TestNumberOfNoWord(t *testing.T) {
	b, err := NewBuilder(dID, dTags)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 100 {
		if err := b.Add(dID.Value(fmt.Sprint(i))); err != nil {
			t.Fatal(err)
		}
	}
	var data bytes.Buffer
	if _, err := b.WriteTo(&data); err != nil {
		t.Fatal(err)
	}
	none, err := dTags.Column(opened(t, data.Bytes()))
	if v, ok := none.At(5); ok || err != nil {
		t.Error(v, ok, err)
	}
	_, err = dTags.Column(opened(t, rewrite(t, data.Bytes(), func(p *parts) {
		p.editColumn(t, 1, func(c *columnParts) {
			c.o, c.offsets, c.values, c.present = 4, slices.Repeat([]uint64{1}, 101), []uint64{0}, []uint32{}
			c.offsets[0] = 0
		})
	})))
	checkDamage(t, err, `field "tags": documents but no words`)
}

// within looks at 64 numbers at a time, whatever their width, and at says the same.
func TestWithin(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 29))
	for _, w := range []uint8{0, 1, 2, 4, 8} {
		const rows = 3
		a := array{make([]byte, rows*64*int(w)), w}
		for i := range a.b {
			a.b[i] = byte(r.Uint32())
		}
		for range 1000 {
			i := r.IntN(rows)
			first, last := a.at(r.IntN(rows*64)), a.at(r.IntN(rows*64))
			if first > last {
				first, last = last, first
			}
			want := uint64(0)
			for j := range 64 {
				if v := a.at(64*i + j); v >= first && v <= last {
					want |= 1 << j
				}
			}
			if got := a.within(i, first, last-first); got != want {
				t.Fatalf("%d bytes each, %d to %d: %064b, want %064b", w, first, last, got, want)
			}
		}
	}
}
