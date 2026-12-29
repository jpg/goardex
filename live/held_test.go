// SPDX-License-Identifier: Apache-2.0

//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package live

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"testing"

	"github.com/jpg/goardex"
)

// An index that is mapped takes next to none of the program's memory, however large its
// files are, also once it was searched and strings were read from it.
func TestMapHoldsLittle(t *testing.T) {
	dir, card, place := t.TempDir(), goardex.Stored("card"), goardex.Keyword("place")
	w, err := Open(dir, append(fields[:len(fields):len(fields)], card, place)...)
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(1, 4))
	for i := range 2000 {
		b := make([]byte, 8<<10)
		for j := range b {
			b[j] = byte(r.Uint32())
		}
		if err := w.Set(append(randomDoc(r).values(fmt.Sprint(i)), card.Value(b), place.Value(hex.EncodeToString(b[:1<<10])))...); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(w.Commit(), w.Close()); err != nil {
		t.Fatal(err)
	}
	held := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	search := func(ix *goardex.Index) {
		t.Helper()
		if res, err := ix.Search(t.Context(), goardex.Request{Query: title.Match("w1"), Limit: 10}); err != nil || len(res.Hits) != 10 {
			t.Fatal(res, err)
		}
		places, err := place.Column(ix)
		if err != nil {
			t.Fatal(err)
		}
		if s, _ := places.At(1000); len(s) != 2<<10 {
			t.Fatal(s)
		}
	}

	before := held()
	ix, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	search(ix)
	if n := held() - before; n < 12<<20 {
		t.Errorf("in memory it holds only %d bytes, so this tests nothing", n)
	}
	runtime.KeepAlive(ix)
	ix = nil

	before = held()
	m, err := Map(dir)
	if err != nil {
		t.Fatal(err)
	}
	search(m.Index)
	if n := held() - before; n > 1<<20 {
		t.Errorf("mapped it holds %d bytes", n)
	}
	if err := m.Close(); err != nil {
		t.Error(err)
	}
}
