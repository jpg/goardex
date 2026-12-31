// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"cmp"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/whitespace"
)

// posting is what Postings says of one document.
type posting struct {
	doc, count int
	at         []uint32
}

// scanPostings lists the documents with a word. A value starts 1,024 after the last word
// of the ones before it.
func (c *corpus) scanPostings(f goardex.TextField, word string) []posting {
	var out []posting
	for i := range c.docs {
		d := &c.docs[i]
		texts := d.title
		if f.Name() == "body" {
			texts = d.body
		}
		p, start := posting{doc: i}, 0
		for _, text := range texts {
			words := strings.Fields(text)
			for j, x := range words {
				if x == word {
					p.count++
					p.at = append(p.at, uint32(start+j))
				}
			}
			if len(words) > 0 {
				start += len(words) - 1 + 1024
			}
		}
		if p.count > 0 && !d.gone {
			out = append(out, p)
		}
	}
	return out
}

func readPostings(t *testing.T, w *goardex.Words, word string, places func(i int) bool) []posting {
	t.Helper()
	p, err := w.Find(word)
	if err != nil {
		t.Fatal(err)
	}
	var out []posting
	for i := 0; p.Next(); i++ {
		x := posting{doc: int(p.Doc()), count: p.Count()}
		if places(i) {
			at, err := p.Positions()
			again, _ := p.Positions()
			if err != nil || !slices.Equal(at, again) {
				t.Fatalf("positions of %q in document %d: %v, then %v, %v", word, p.Doc(), at, again, err)
			}
			x.at = slices.Clone(at)
		}
		out = append(out, x)
	}
	if p.Docs() != len(out) {
		t.Errorf("%q is in %d documents, not %d", word, len(out), p.Docs())
	}
	if at, err := p.Positions(); p.Next() || p.Count() != 0 || at != nil || err != nil {
		t.Errorf("after the last document with %q: count %d, positions %v, %v", word, p.Count(), at, err)
	}
	return out
}

func TestWordsAgainstScan(t *testing.T) {
	seen := 0
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 11))
		c := newSegments
		if seed%3 == 0 {
			c = newCorpus
		}
		checkWords(t, r, c(t, r, []int{0, 1, 40, 700}[r.IntN(4)]), &seen)
	}
	if seen < 20000 {
		t.Errorf("only %d postings, too few to test much", seen)
	}
}

func checkWords(t *testing.T, r *rand.Rand, c *corpus, seen *int) {
	t.Helper()
	for _, f := range []goardex.TextField{fTitle, fBody} {
		w, err := f.Words(c.ix)
		if err != nil {
			t.Fatal(err)
		}
		docs, total, counts := 0, 0, map[string]int{}
		for i := range c.docs {
			words, ok := c.docs[i].text(f)
			length := len(words)
			if c.docs[i].gone {
				length = 0
			} else if ok {
				docs++
			}
			if got := w.Length(goardex.Doc(i)); got != length {
				t.Fatalf("document %d has %d words in its %s, not %d", i, got, f.Name(), length)
			}
			total += length
			if slices.Sort(words); length > 0 {
				for _, x := range slices.Compact(words) {
					counts[x]++
				}
			}
		}
		if w.Docs() != docs || w.Total() != int64(total) || w.Length(c.ix.End()) != 0 {
			t.Fatalf("%s: %d documents with %d words, not %d with %d", f.Name(), w.Docs(), w.Total(), docs, total)
		}
		for _, prefix := range []string{"", "w", "w1", "\x00", "nothing"} {
			want := []goardex.Count{}
			for x, n := range counts {
				if strings.HasPrefix(x, prefix) {
					want = append(want, goardex.Count{Value: x, Docs: n})
				}
			}
			slices.SortFunc(want, func(a, b goardex.Count) int { return cmp.Compare(a.Value, b.Value) })
			if got, err := w.Counts(prefix); err != nil || !slices.Equal(got, want) {
				t.Fatalf("words of %s beginning %q: %v, %v, not %v", f.Name(), prefix, got, err, want)
			}
		}
		for _, x := range append(slices.Clone(c.words), "nothing") {
			every := r.IntN(4) // 0 for none, and else about one in so many
			places := func(int) bool { return f.Name() == "body" && every > 0 && r.IntN(every) == 0 }
			got, want := readPostings(t, w, x, places), c.scanPostings(f, x)
			if len(got) != len(want) {
				t.Fatalf("%q is in %d documents, not %d", x, len(got), len(want))
			}
			for i, p := range got {
				if p.doc != want[i].doc || p.count != want[i].count || p.at != nil && !slices.Equal(p.at, want[i].at) {
					t.Fatalf("%q: %v, not %v", x, p, want[i])
				}
			}
			*seen += len(got)
		}
	}
}

func TestWordsErrors(t *testing.T) {
	title := goardex.Text("title", whitespace.Analyzer)
	ix := open(t, build(t, []goardex.Field{title}, []goardex.Value{title.Value("a b a")}))
	if _, err := goardex.Text("other", whitespace.Analyzer).Words(ix); !errors.Is(err, goardex.ErrField) {
		t.Error(err)
	}
	if _, err := goardex.Text("title", gappy{}).Words(ix); !errors.Is(err, goardex.ErrAnalyzer) {
		t.Error(err)
	}
	w, err := title.Words(ix)
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.Find("a")
	if err != nil || !p.Next() || p.Count() != 2 {
		t.Fatal(p, err)
	}
	if _, err := p.Positions(); !errors.Is(err, goardex.ErrNoPositions) {
		t.Error(err)
	}
}

// Under the race detector this shows that a Words needs no lock.
func TestWordsShared(t *testing.T) {
	c := newSegments(t, rand.New(rand.NewPCG(1, 12)), 300)
	w, err := fBody.Words(c.ix)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for _, x := range c.words {
				p, err := w.Find(x)
				for err == nil && p.Next() {
					_, err = p.Positions()
				}
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
}
