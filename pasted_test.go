// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/whitespace"
)

// Somebody pastes a whole document into the search box. That finds the document, and
// takes memory for its words, not for every way to combine them.
func TestPastedDocument(t *testing.T) {
	if raceDetector {
		t.Skip("the race detector allocates")
	}
	text := goardex.Text("text", whitespace.Analyzer).WithPositions()
	b, err := goardex.NewBuilder(text)
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(1, 6))
	words := func(n int) string {
		w := make([]string, n)
		for i := range w {
			for range 3 + r.IntN(6) {
				w[i] += string(rune('a' + r.IntN(8)))
			}
		}
		return strings.Join(w, " ")
	}
	pasted := words(2000)
	for i := range 200 {
		s := pasted
		if i != 50 {
			s = words(200)
		}
		if err := b.Add(text.Value(s)); err != nil {
			t.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	ix := open(t, file.Bytes())
	for name, q := range map[string]goardex.Query{
		"all":      text.MatchAll(pasted),
		"mistakes": text.MatchAll(pasted).Fuzzy(2),
		"phrase":   text.Phrase(pasted),
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		res, err := ix.Search(t.Context(), goardex.Request{Query: q, Limit: 10})
		runtime.ReadMemStats(&after)
		if err != nil || res.Total != 1 || res.Hits[0].Doc != 50 {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
		n := after.TotalAlloc - before.TotalAlloc
		t.Logf("%s: %d KB", name, n>>10)
		if n > 16<<20 {
			t.Errorf("%s: %d MB allocated", name, n>>20)
		}
	}
}
