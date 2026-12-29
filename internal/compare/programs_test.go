// SPDX-License-Identifier: Apache-2.0

package compare

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/search/query"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/live"
)

// What this file checks and times came up when goardex took the place of legacy, which
// is Bleve, in programs that people use. The documents are made up. Legacy is faster in
// some of these cases, and they are here so that we see it.

const (
	documents = 10_000
	repos     = 500
	limit     = 10
)

type note struct {
	title, text string
	repo        int64
}

var (
	key    = goardex.Key("id")
	title  = goardex.Text("title", standard.Analyzer)
	text   = goardex.Text("text", standard.Analyzer)
	parted = text.WithParts()
	repo   = goardex.Int64("repo")
)

func (n note) values(id string, text goardex.TextField) []goardex.Value {
	return []goardex.Value{key.Value(id), title.Value(n.title), text.Value(n.text), repo.Value(n.repo)}
}

// notes have about 100 words each, from 60,000 made-up ones. The first of those are the
// most common. One note is very long.
func notes() ([]note, []string) {
	r := rand.New(rand.NewPCG(1, 1))
	words := make([]string, 60_000)
	for i := range words {
		var b strings.Builder
		for range 2 + r.IntN(4) {
			b.WriteByte("bcdfghklmnprstvz"[r.IntN(16)])
			b.WriteByte("aeiou"[r.IntN(5)])
		}
		words[i] = b.String() + strconv.Itoa(i%10)
	}
	some := func(n int) string {
		var b strings.Builder
		for range n {
			u := r.Float64()
			b.WriteString(words[int(u*u*u*float64(len(words)))])
			b.WriteByte(' ')
		}
		return b.String()
	}
	out := make([]note, documents)
	for i := range out {
		out[i] = note{some(6), some(20 + r.IntN(160)), int64(r.IntN(repos))}
	}
	out[77].text = some(2000)
	return out, words
}

func openLegacy(t testing.TB, dir string) bleve.Index {
	t.Helper()
	// It keeps no text and no positions, as goardex does here.
	words, number := bleve.NewTextFieldMapping(), bleve.NewNumericFieldMapping()
	words.Analyzer = "standard"
	words.Store, words.IncludeInAll, words.IncludeTermVectors, words.DocValues = false, false, false, false
	number.Store, number.IncludeInAll = false, false
	doc := bleve.NewDocumentStaticMapping()
	doc.AddFieldMappingsAt("title", words)
	doc.AddFieldMappingsAt("text", words)
	doc.AddFieldMappingsAt("repo", number)
	m := bleve.NewIndexMapping()
	m.DefaultMapping = doc
	ix, err := bleve.New(filepath.Join(dir, "legacy"), m)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func (n note) legacy() map[string]any {
	return map[string]any{"title": n.title, "text": n.text, "repo": float64(n.repo)}
}

// both has the same notes in each library, in a folder.
type both struct {
	goardex *live.Writer
	legacy  bleve.Index
	notes   []note
	words   []string
	dir     string
}

func addAll(t testing.TB, dir string, text goardex.TextField, notes []note) *live.Writer {
	t.Helper()
	w, err := live.OpenMapped(dir, key, title, text, repo)
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range notes {
		if err := w.Set(n.values(strconv.Itoa(i), text)...); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
	return w
}

func addAllLegacy(t testing.TB, dir string, notes []note) bleve.Index {
	t.Helper()
	ix := openLegacy(t, dir)
	batch := ix.NewBatch()
	for i, n := range notes {
		if err := batch.Index(strconv.Itoa(i), n.legacy()); err != nil {
			t.Fatal(err)
		}
		if batch.Size() == 1000 || i == len(notes)-1 {
			if err := ix.Batch(batch); err != nil {
				t.Fatal(err)
			}
			batch.Reset()
		}
	}
	return ix
}

func newBoth(t testing.TB, field goardex.TextField) *both {
	b := &both{dir: t.TempDir()}
	b.notes, b.words = notes()
	b.goardex = addAll(t, filepath.Join(b.dir, "goardex"), field, b.notes)
	b.legacy = addAllLegacy(t, b.dir, b.notes)
	t.Cleanup(func() {
		if err := b.goardex.Close(); err != nil {
			t.Error(err)
		}
		if err := b.legacy.Close(); err != nil {
			t.Error(err)
		}
	})
	return b
}

func (b *both) find(t testing.TB, r goardex.Request) int {
	m, err := b.goardex.Map()
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	r.Limit = limit
	res, err := m.Search(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return res.Total
}

func (b *both) findLegacy(t testing.TB, q query.Query) int {
	res, err := b.legacy.Search(bleve.NewSearchRequestOptions(q, limit, 0, false))
	if err != nil {
		t.Fatal(err)
	}
	return int(res.Total)
}

func matchLegacy(words string, mistakes int) query.Query {
	q := bleve.NewMatchQuery(words)
	q.SetField("text")
	q.SetFuzziness(mistakes)
	q.SetOperator(query.MatchQueryOperatorAnd)
	return q
}

func inLegacy(numbers []int64) query.Query {
	var each []query.Query
	for _, n := range numbers {
		v, yes := float64(n), true
		q := bleve.NewNumericRangeInclusiveQuery(&v, &v, &yes, &yes)
		q.SetField("repo")
		each = append(each, q)
	}
	return bleve.NewDisjunctionQuery(each...)
}

// kind is a way that programs search, with several searches.
type kind struct {
	name    string
	goardex []goardex.Request
	legacy  []query.Query
}

func (b *both) kinds() []kind {
	r := rand.New(rand.NewPCG(2, 1))
	word := func() string { return b.words[r.IntN(3000)] }
	numbers := func(n int) []int64 {
		v := make([]int64, n)
		for i, x := range r.Perm(repos)[:n] {
			v[i] = int64(x)
		}
		return v
	}
	mistaken := func(w string) string { // another letter in the middle
		i := len(w) / 2
		return w[:i] + "x" + w[i+1:]
	}
	long := func() (w string) {
		for len(w) < 8 {
			w = word()
		}
		return w
	}
	of := func(name string, f func() (goardex.Request, query.Query)) kind {
		k := kind{name: name}
		for range 20 {
			g, l := f()
			k.goardex, k.legacy = append(k.goardex, g), append(k.legacy, l)
		}
		return k
	}
	inRepos := func(n int) func() (goardex.Request, query.Query) {
		return func() (goardex.Request, query.Query) {
			w, in := word(), numbers(n)
			return goardex.Request{Query: text.MatchAll(w), Filter: repo.In(in...)},
				bleve.NewConjunctionQuery(matchLegacy(w, 0), inLegacy(in))
		}
	}
	return []kind{
		of("one word", func() (goardex.Request, query.Query) {
			w := word()
			return goardex.Request{Query: text.MatchAll(w)}, matchLegacy(w, 0)
		}),
		of("three words", func() (goardex.Request, query.Query) {
			w := b.words[r.IntN(100)] + " " + b.words[r.IntN(100)] + " " + b.words[r.IntN(100)]
			return goardex.Request{Query: text.MatchAll(w)}, matchLegacy(w, 0)
		}),
		of("2,000 words", func() (goardex.Request, query.Query) { // a long text that was pasted
			w := b.notes[77].text
			return goardex.Request{Query: text.MatchAll(w)}, matchLegacy(w, 0)
		}),
		of("in 1 number", inRepos(1)),
		of("in 400 numbers", inRepos(400)),
		of("1 mistake", func() (goardex.Request, query.Query) {
			w := mistaken(long())
			return goardex.Request{Query: text.MatchAll(w).Fuzzy(1)}, matchLegacy(w, 1)
		}),
		of("2 mistakes", func() (goardex.Request, query.Query) {
			w := mistaken(long())
			w = "x" + w[1:]
			return goardex.Request{Query: text.MatchAll(w).Fuzzy(2)}, matchLegacy(w, 2)
		}),
		of("inside words", func() (goardex.Request, query.Query) {
			w := long()[2:7]
			q := bleve.NewWildcardQuery("*" + w + "*")
			q.SetField("text")
			return goardex.Request{Query: text.MatchInside(w)}, q
		}),
	}
}

// Both find as many documents, with and without parts.
func TestSameFound(t *testing.T) {
	for name, field := range map[string]goardex.TextField{"plain": text, "parts": parted} {
		t.Run(name, func(t *testing.T) {
			b := newBoth(t, field)
			for _, k := range b.kinds() {
				found := 0
				for i := range k.goardex {
					got, want := b.find(t, k.goardex[i]), b.findLegacy(t, k.legacy[i])
					if got != want {
						t.Errorf("%s, search %d: %d documents, legacy %d", k.name, i, got, want)
					}
					found += got
				}
				if found == 0 {
					t.Errorf("%s finds nothing", k.name)
				}
			}
		})
	}
}

func BenchmarkInProgramsSearch(b *testing.B) {
	c := newBoth(b, text)
	parts := addAll(b, b.TempDir(), parted, c.notes)
	defer parts.Close()
	for _, k := range c.kinds() {
		b.Run(k.name+"/legacy", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				c.findLegacy(b, k.legacy[i%len(k.legacy)])
			}
		})
		b.Run(k.name+"/goardex", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				c.find(b, k.goardex[i%len(k.goardex)])
			}
		})
		if k.name != "inside words" {
			continue
		}
		b.Run(k.name+"/goardex-parts", func(b *testing.B) {
			b.ReportAllocs()
			c := both{goardex: parts}
			for i := 0; b.Loop(); i++ {
				c.find(b, k.goardex[i%len(k.goardex)])
			}
		})
	}
}

// saver changes one document of many, as a program does when somebody edits something.
func (b *both) saver(t testing.TB) (goardex, legacy func()) {
	r := rand.New(rand.NewPCG(3, 1))
	next := func() (string, note) {
		return strconv.Itoa(r.IntN(len(b.notes))), b.notes[r.IntN(len(b.notes))]
	}
	return func() {
			id, n := next()
			if err := b.goardex.Set(n.values(id, text)...); err != nil {
				t.Error(err)
			}
			if err := b.goardex.Commit(); err != nil {
				t.Error(err)
			}
		}, func() {
			id, n := next()
			if err := b.legacy.Index(id, n.legacy()); err != nil {
				t.Error(err)
			}
		}
}

func BenchmarkInProgramsSave(b *testing.B) {
	c := newBoth(b, text)
	save, saveLegacy := c.saver(b)
	one, words := c.kinds()[0], c.kinds()[1]
	for _, s := range []struct {
		name   string
		save   func()
		search func(i int)
	}{
		{"legacy", saveLegacy, func(i int) { c.findLegacy(b, one.legacy[i%20]); c.findLegacy(b, words.legacy[i%20]) }},
		{"goardex", save, func(i int) { c.find(b, one.goardex[i%20]); c.find(b, words.goardex[i%20]) }},
	} {
		b.Run("one document/"+s.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				s.save()
			}
		})
		// Two searches, of which the first may have to get ready.
		b.Run("first searches after it/"+s.name, func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				b.StopTimer()
				s.save()
				b.StartTimer()
				s.search(i)
			}
		})
		b.Run("searches meanwhile/"+s.name, func(b *testing.B) {
			stop, done := make(chan bool), make(chan bool)
			go func() {
				defer close(done)
				for {
					select {
					case <-stop:
						return
					default:
						s.save()
					}
				}
			}()
			b.RunParallel(func(pb *testing.PB) {
				for i := 0; pb.Next(); i++ {
					s.search(i)
				}
			})
			close(stop)
			<-done
		})
	}
}

func size(t testing.TB, dir string) float64 {
	n := int64(0)
	if err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err == nil {
			n += info.Size()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return float64(n) / 1e6
}

func BenchmarkInProgramsBuild(b *testing.B) {
	all, _ := notes()
	for _, n := range []int{300, documents} { // the smaller number one at a time
		name := fmt.Sprintf("%d at once", n)
		if n == 300 {
			name = "300 one at a time"
		}
		b.Run(name+"/legacy", func(b *testing.B) {
			for b.Loop() {
				dir := b.TempDir()
				var ix bleve.Index
				if n == documents {
					ix = addAllLegacy(b, dir, all)
				} else {
					ix = openLegacy(b, dir)
					for i, d := range all[:n] {
						if err := ix.Index(strconv.Itoa(i), d.legacy()); err != nil {
							b.Fatal(err)
						}
					}
				}
				if err := ix.Close(); err != nil {
					b.Fatal(err)
				}
				if n == documents { // one at a time leaves files for later merges
					b.ReportMetric(size(b, dir), "MB-on-disk")
				}
			}
		})
		b.Run(name+"/goardex", func(b *testing.B) {
			for b.Loop() {
				dir := b.TempDir()
				var w *live.Writer
				if n == documents {
					w = addAll(b, dir, text, all)
				} else {
					w = addAll(b, dir, text, nil)
					for i, d := range all[:n] {
						if err := w.Set(d.values(strconv.Itoa(i), text)...); err != nil {
							b.Fatal(err)
						}
						if err := w.Commit(); err != nil {
							b.Fatal(err)
						}
					}
				}
				if err := w.Close(); err != nil {
					b.Fatal(err)
				}
				if n == documents { // one at a time leaves files for later merges
					b.ReportMetric(size(b, dir), "MB-on-disk")
				}
			}
		})
	}
}

// held is how many MB of its own memory the program has in use.
func held() float64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / 1e6
}

// BenchmarkInProgramsOpen opens an index and searches it once. MB-held is what the
// program then has in its own memory. What the system keeps of files is not in it.
func BenchmarkInProgramsOpen(b *testing.B) {
	c := newBoth(b, text)
	one := c.kinds()[0]
	if err := c.legacy.Close(); err != nil {
		b.Fatal(err)
	}
	defer func() { // for the cleanup
		var err error
		if c.legacy, err = bleve.Open(filepath.Join(c.dir, "legacy")); err != nil {
			b.Fatal(err)
		}
	}()
	search := func(ix *goardex.Index) {
		r := one.goardex[0]
		r.Limit = limit
		if _, err := ix.Search(b.Context(), r); err != nil {
			b.Fatal(err)
		}
	}
	dir := filepath.Join(c.dir, "goardex")
	for _, s := range []struct {
		name string
		open func() (closeIt func() error)
	}{
		{"legacy", func() func() error {
			ix, err := bleve.Open(filepath.Join(c.dir, "legacy"))
			if err != nil {
				b.Fatal(err)
			}
			if _, err := ix.Search(bleve.NewSearchRequestOptions(one.legacy[0], limit, 0, false)); err != nil {
				b.Fatal(err)
			}
			return ix.Close
		}},
		{"goardex-in-memory", func() func() error {
			ix, err := live.Read(dir)
			if err != nil {
				b.Fatal(err)
			}
			search(ix)
			return func() error { runtime.KeepAlive(ix); return nil }
		}},
		{"goardex-from-disk", func() func() error {
			m, err := live.Map(dir)
			if err != nil {
				b.Fatal(err)
			}
			search(m.Index)
			return m.Close
		}},
	} {
		b.Run(s.name, func(b *testing.B) {
			var memory []float64
			for b.Loop() {
				b.StopTimer()
				before := held()
				b.StartTimer()
				closeIt := s.open()
				b.StopTimer()
				memory = append(memory, held()-before)
				if err := closeIt(); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
			slices.Sort(memory)
			b.ReportMetric(memory[len(memory)/2], "MB-held")
		})
	}
}

// BenchmarkInProgramsStrings has a list of files, and shows where they are from two
// fields of strings. Only goardex runs, since this is to compare it with itself.
func BenchmarkInProgramsStrings(b *testing.B) {
	const files, page = 200_000, 100
	folder, dir := goardex.Keyword("folder"), b.TempDir()
	w, err := live.Open(dir, key, folder)
	if err != nil {
		b.Fatal(err)
	}
	r := rand.New(rand.NewPCG(4, 1))
	for i := range files {
		in := fmt.Sprintf("/films/a folder with a long name %d", r.IntN(files/20))
		if err := w.Set(key.Value(fmt.Sprintf("%s/a file %d.mkv", in, i)), folder.Value(in)); err != nil {
			b.Fatal(err)
		}
	}
	if err := errors.Join(w.Commit(), w.Close()); err != nil {
		b.Fatal(err)
	}
	open := func() (*live.Mapped, goardex.Column[string], goardex.Column[string]) {
		m, err := live.Map(dir)
		if err != nil {
			b.Fatal(err)
		}
		paths, err1 := key.Column(m.Index)
		folders, err2 := folder.Column(m.Index)
		if err := errors.Join(err1, err2); err != nil {
			b.Fatal(err)
		}
		return m, paths, folders
	}
	b.Run("open", func(b *testing.B) {
		var memory float64
		for b.Loop() {
			b.StopTimer()
			before := held()
			b.StartTimer()
			m, paths, folders := open()
			b.StopTimer()
			memory = held() - before
			paths.At(0)
			folders.At(0)
			if err := m.Close(); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
		b.ReportMetric(memory, "MB-held")
	})
	m, paths, folders := open()
	defer m.Close()
	for _, s := range []struct {
		name string
		n    int
	}{{"a page of 100", page}, {"every file", files}} {
		b.Run(s.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for range s.n {
					doc := goardex.Doc(r.IntN(files))
					paths.At(doc)
					folders.At(doc)
				}
			}
		})
	}
}
