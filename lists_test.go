// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"errors"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jpg/goardex/analysis/whitespace"
)

func addWord(l *lists, word string) uint32 { return l.add([]byte(word), hashWord([]byte(word))) }

func TestLists(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var l lists
	type want struct{ docs, counts []uint32 }
	words := make([]want, 300)
	next := make([]uint64, len(words))
	for i := range words {
		addWord(&l, strconv.Itoa(i))
	}
	none, one := addWord(&l, "none"), addWord(&l, "one")
	l.put(one, 7, 3, nil)
	for range 400_000 {
		// The low words are common, and the high ones have wide gaps.
		w := int(float64(len(words)) * math.Pow(r.Float64(), 4))
		doc := next[w]
		if doc > math.MaxUint32 {
			continue
		}
		next[w] = doc + 1 + r.Uint64N(1<<(w%30))
		count := uint32(1)
		switch r.IntN(8) {
		case 0:
			count = 1 + r.Uint32N(200)
		case 1:
			count = 1 + r.Uint32N(math.MaxUint32)
		}
		l.put(uint32(w), uint32(doc), count, nil)
		words[w].docs, words[w].counts = append(words[w].docs, uint32(doc)), append(words[w].counts, count)
	}
	read := func(w uint32) (docs, counts []uint32) {
		var d wordDocs
		l.read(w, &d)
		return d.docs, d.counts
	}
	if docs, counts := read(none); len(docs)+len(counts) != 0 {
		t.Errorf("a word in no document is in %d", docs)
	}
	if docs, counts := read(one); !slices.Equal(docs, []uint32{7}) || !slices.Equal(counts, []uint32{3}) {
		t.Errorf("a word in one document came back as %d, %d", docs, counts)
	}
	for i, w := range words {
		docs, counts := read(uint32(i))
		if !slices.Equal(docs, w.docs) || !slices.Equal(counts, w.counts) {
			t.Fatalf("word %d: %d documents came back changed", i, len(w.docs))
		}
		if len(w.docs) > 0 && (l.words[i].n != uint32(len(w.docs)) || l.words[i].most != slices.Max(w.counts)) {
			t.Fatalf("word %d: %+v", i, l.words[i])
		}
	}
}

func TestListsLastDocument(t *testing.T) {
	var l lists
	w := addWord(&l, "word")
	l.put(w, 0, math.MaxUint32, nil)
	l.put(w, math.MaxUint32, math.MaxUint32, nil)
	var d wordDocs
	l.read(w, &d)
	if docs, counts := d.docs, d.counts; !slices.Equal(docs, []uint32{0, math.MaxUint32}) || !slices.Equal(counts, []uint32{math.MaxUint32, math.MaxUint32}) {
		t.Fatal(docs, counts)
	}
}

func TestBuilderFull(t *testing.T) {
	tag := Keyword("tag")
	b, err := NewBuilder(tag)
	if err != nil {
		t.Fatal(err)
	}
	l := &b.fields[0].lists
	l.blocks = make([][]byte, maxBlocks)
	if err := b.Add(tag.Value("a")); !errors.Is(err, errFull) {
		t.Fatal(err)
	}
	if b.n != 0 {
		t.Fatal("the document was added")
	}
	l.blocks, l.texts.blocks = nil, make([][]byte, maxTexts)
	if err := b.Add(tag.Value("a")); !errors.Is(err, errFull) {
		t.Fatal(err)
	}
	l.texts.blocks = nil
	if n := 1 << 20; l.full(n, 0, 0) {
		t.Errorf("no room for %d words", n)
	}
}

// What Add refuses leaves nothing behind.
func TestAddAgain(t *testing.T) {
	tag, num := Keyword("tag"), Int64("num")
	b, err := NewBuilder(tag, num)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := b.Add(tag.Value("a"), num.Value(1), tag.Value("b")); err == nil || !strings.Contains(err.Error(), "given twice") {
			t.Error(err)
		}
		if err := b.Add(tag.Value("a", "c", "a", "b", "d", "b"), num.Value(1)); err != nil {
			t.Error(err)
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
	if err := ix.Verify(); err != nil {
		t.Error(err)
	}
	all, err := tag.Column(ix)
	if err != nil {
		t.Fatal(err)
	}
	for doc := range Doc(2) {
		if got := slices.Collect(all.All(doc)); !slices.Equal(got, []string{"a", "b", "c", "d"}) {
			t.Error(got)
		}
	}
}

// A keyword is often cut from a whole line of a file, which must not stay in
// memory with it.
func TestBuilderKeepsOnlyItsWords(t *testing.T) {
	tag := Keyword("tag")
	b, err := NewBuilder(tag)
	if err != nil {
		t.Fatal(err)
	}
	const long = 1 << 20
	for i := range 64 {
		line := strings.Repeat(string(rune('0'+i)), long)
		if err := b.Add(tag.Value(line[:3])); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	if m.HeapAlloc > 32*long {
		t.Errorf("%d MB in use", m.HeapAlloc>>20)
	}
	runtime.KeepAlive(b)
}

// The table is used again for the next document, until its rounds begin again. Then some of
// the first words come back, with other numbers.
func TestRecent(t *testing.T) {
	var r recent
	for i, first := range []int{0, 1000, 2000, 50} {
		if i == 3 {
			r.round = math.MaxUint32
		}
		r.reset()
		var all []added
		for text := range 3 { // each with half the words of the one before, and as many more
			r.fit(len(all)+100, all)
			for word := range 100 {
				var at int
				if at, all = r.find([]byte(strconv.Itoa(first+50*text+word)), all); at != 50*text+word {
					t.Fatalf("time %d: word %d of text %d is at %d", i, word, text, at)
				}
			}
		}
		if len(all) != 200 {
			t.Fatalf("time %d: %d words", i, len(all))
		}
	}
}

// Two words can have the same hash.
func TestSameHash(t *testing.T) {
	seen := map[uint32]string{}
	body := Text("body", whitespace.Analyzer)
	for i := 0; ; i++ {
		b := strconv.Itoa(i)
		a, ok := seen[hashWord([]byte(b))]
		if seen[hashWord([]byte(b))] = b; !ok {
			continue
		}
		builder, err := NewBuilder(body)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{a + " " + b + " " + b, b} {
			if err := builder.Add(body.Value(text)); err != nil {
				t.Fatal(err)
			}
		}
		var data bytes.Buffer
		if _, err := builder.WriteTo(&data); err != nil {
			t.Fatal(err)
		}
		ix := opened(t, data.Bytes())
		if err := ix.Verify(); err != nil {
			t.Fatal(err)
		}
		for text, want := range map[string]int{a: 1, b: 2, a + " " + b: 1, b + " " + a: 1} {
			if n, err := ix.NewSearcher().Count(t.Context(), body.MatchAll(text), Filter{}); err != nil || n != want {
				t.Errorf("%s and %s have the same hash: %d documents have %s, %v", a, b, n, text, err)
			}
		}
		return
	}
}

// The words are in order, those that begin with the same 8 letters too.
func TestSorted(t *testing.T) {
	var l lists
	var want []string
	for i := range 2000 {
		word := strings.Repeat("same", i%4) + strconv.Itoa(i*7919%2000) + strings.Repeat("\x00", i%3)
		addWord(&l, word)
		want = append(want, word)
	}
	slices.Sort(want)
	for i, number := range l.sorted() {
		if string(l.word(number)) != want[i] {
			t.Fatalf("word %d is %q, not %q", i, l.word(number), want[i])
		}
	}
}

// A builder forgets a document's texts when the next one comes.
func TestTextsForgotten(t *testing.T) {
	body := Text("body", whitespace.Analyzer)
	b, err := NewBuilder(body)
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if err := b.Add(body.Value(strings.Repeat("word ", 1000))); err != nil {
			t.Fatal(err)
		}
	}
	if len(b.text) > 5000 {
		t.Errorf("%d bytes are kept", len(b.text))
	}
}

type failAfter struct{ left int }

var errFail = errors.New("no more room")

func (w *failAfter) Write(p []byte) (int, error) {
	n := min(w.left, len(p))
	w.left -= n
	if n < len(p) {
		return n, errFail
	}
	return n, nil
}

func TestWriteToCountsWhatItWrote(t *testing.T) {
	tag := Keyword("tag")
	b, err := NewBuilder(tag)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 50 {
		if err := b.Add(tag.Value("a", string(rune('b'+i%5)))); err != nil {
			t.Fatal(err)
		}
	}
	var whole bytes.Buffer
	size, err := b.WriteTo(&whole)
	if err != nil || size != int64(whole.Len()) {
		t.Fatal(size, whole.Len(), err)
	}
	for limit := range whole.Len() {
		if n, err := b.WriteTo(&failAfter{limit}); n != int64(limit) || !errors.Is(err, errFail) {
			t.Fatalf("room for %d: wrote %d, %v", limit, n, err)
		}
	}
}
