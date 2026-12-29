// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/jpg/goardex/internal/expr"
)

// Callers cannot make these, because the types of rank and of the fields do not
// let them. If a part of goardex ever does, a search must refuse it.
func TestUnknownRequests(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	decay := expr.Node{Op: expr.Gauss, Factor: 1, Field: dNum, Origin: int64(0), Scale: int64(1), Offset: int64(0), To: 0.5}
	badScale, badOffset, badOrigin := decay, decay, decay
	badScale.Scale, badOffset.Offset, badOrigin.Origin = "1", "1", "1"
	for want, r := range map[string]Request{
		"goardex: filter 200":                                  {Filter: Filter{&filterNode{op: 200}}},
		"goardex: query 200":                                   {Query: Query{&queryNode{op: 200, weight: 1}}},
		"goardex: an empty Signal":                             {Rank: signal(expr.Node{Factor: 1})},
		`field "num": goardex: signal 200`:                     {Rank: signal(expr.Node{Op: 200, Factor: 1, Field: dNum})},
		`field "num": goardex: distance of type string`:        {Rank: signal(badScale)},
		`field "num": goardex: value of type string`:           {Rank: signal(badOrigin)},
		`field "num": goardex: Lookup of map[int]float64`:      {Rank: signal(expr.Node{Op: expr.Lookup, Factor: 1, Field: dNum, Values: map[int]float64{}})},
		`field "title": goardex: no such field`:                {Filter: hasFilter(Multilingual("title"))},
		"goardex: a query's weight is finite and not negative": {Query: Query{}.Weight(-1)},
		"goardex: document 0 has a score of +Inf":              {Limit: 1, Rank: signal(expr.Node{Op: expr.Func, Factor: 1, Func: func(uint32, float64, float64) float64 { return math.Inf(1) }})},
	} {
		if _, err := ix.Search(t.Context(), r); err == nil || err.Error() != want {
			t.Errorf("%v, want %s", err, want)
		}
	}
	if _, err := ix.Search(t.Context(), Request{Rank: signal(badOffset)}); err == nil {
		t.Error("an offset of another type")
	}
	if res, err := ix.Search(t.Context(), Request{Query: Query{}.Weight(2), Limit: 1}); err != nil || res.Total != 100 || res.Hits[0].Score != 0 {
		t.Errorf("a weight for every document: %+v, %v", res, err)
	}
}

// Sets that a search makes for itself must open again. If one does not, the
// answer would be wrong, so the program stops.
func TestSetThatCannotBeRead(t *testing.T) {
	defer func() {
		if got, _ := recover().(string); !strings.HasPrefix(got, "goardex: internal error: a set that cannot be read: ") {
			t.Errorf("panicked with %q", got)
		}
	}()
	t.Errorf("made %v", new(matcher).fromSorted([]uint32{2, 1}))
}

func newTextBuilder(t *testing.T) *Builder {
	b, err := NewBuilder(dText)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBuilderLimits(t *testing.T) {
	b := newTextBuilder(t)
	b.n = math.MaxUint32
	if err := b.Add(); err == nil || err.Error() != "goardex: too many documents" {
		t.Error(err)
	}

	b = newTextBuilder(t)
	b.mostWords = 3
	if err := b.Add(dText.Value("one two", "three")); err != nil {
		t.Error(err)
	}
	if err := b.Add(dText.Value("one two", "three four")); err == nil || !strings.HasSuffix(err.Error(), ": too many words") {
		t.Error(err)
	}

	b = newTextBuilder(t)
	b.fields[0].lists.blocks = make([][]byte, maxBlocks)
	if err := b.Add(dText.Value("one")); !errors.Is(err, errFull) {
		t.Error(err)
	}
}

// A Builder whose lists are out of order must not write an index of them.
func TestBuilderOutOfOrder(t *testing.T) {
	for _, field := range []Field{dID, dText, dTags, dNum, dVec, dCard, dAt} {
		b, err := NewBuilder(field)
		if err != nil {
			t.Fatal(err)
		}
		b.n = 3
		f := b.fields[0]
		f.present, f.ends, f.lengths = []uint32{2, 1}, make([]uint64, 3), make([]uint32, 3)
		f.numbers, f.values, f.vectors = make([]number, 2), make([]uint32, 2), make([]float32, 6)
		f.lists = lists{}
		f.lists.add(nil, 0)
		f.lists.words[0].n = 1
		if n, err := b.WriteTo(io.Discard); n != 0 || err == nil {
			t.Errorf("%s: wrote %d bytes, %v", field.Name(), n, err)
		}
		if err := b.WriteSplit(io.Discard, io.Discard); err == nil {
			t.Errorf("%s: WriteSplit gave no error", field.Name())
		}
	}

	// A word's documents are laid out twice: to measure them, and to write them.
	b := newTextBuilder(t)
	for range 3 {
		if err := b.Add(dText.Value("one")); err != nil {
			t.Fatal(err)
		}
	}
	sections, err := b.sections()
	if err != nil {
		t.Fatal(err)
	}
	b.fields[0].lists.words[0].first = math.MaxUint32 // so that the next is 0
	if _, err := writeFile(io.Discard, b.n, [16]byte{}, sections); err == nil {
		t.Error("wrote documents out of order")
	}
	if _, err := b.WriteTo(io.Discard); err == nil {
		t.Error("measured documents out of order")
	}
}

// Matches is written in pieces, and any of them can fail.
func TestWriteFails(t *testing.T) {
	b := newTextBuilder(t)
	r := rand.New(rand.NewPCG(1, 1))
	for range 4000 {
		var words []string
		for range 80 {
			words = append(words, string(rune('a'+r.IntN(200))))
		}
		if err := b.Add(dText.Value(strings.Join(words, " "))); err != nil {
			t.Fatal(err)
		}
	}
	var whole bytes.Buffer
	if _, err := b.WriteTo(&whole); err != nil {
		t.Fatal(err)
	}
	if whole.Len() < 3*writeBytes {
		t.Fatalf("%d bytes are too few to need several pieces", whole.Len())
	}
	for limit := 0; limit < whole.Len(); limit += writeBytes / 5 {
		if n, err := b.WriteTo(&failAfter{limit}); n != int64(limit) || !errors.Is(err, errFail) {
			t.Errorf("room for %d: wrote %d, %v", limit, n, err)
		}
		if err := b.WriteSplit(&failAfter{limit}, io.Discard); !errors.Is(err, errFail) {
			t.Errorf("room for %d in the first file: %v", limit, err)
		}
		if err := b.WriteSplit(io.Discard, &failAfter{limit}, dText); !errors.Is(err, errFail) {
			t.Errorf("room for %d in the second file: %v", limit, err)
		}
	}
}

func TestOffsetWidth(t *testing.T) {
	for top, want := range map[uint64]uint8{0: 4, 300: 4, math.MaxUint32: 4, math.MaxUint32 + 1: 8, math.MaxUint64: 8} {
		if got := offsetWidth(top); got != want {
			t.Errorf("offsets up to %d have %d bytes, want %d", top, got, want)
		}
	}
}

func TestVectorLimits(t *testing.T) {
	const most = math.MaxFloat32
	if err := checkVector([]float32{most, 0}, 2); err != nil {
		t.Error(err)
	}
	if err := checkVector([]float32{most, most}, 2); err == nil {
		t.Error("a vector whose length is not a float32")
	}
	if got := widen(narrow(most)); got > most || got < most*(1-1.0/128) {
		t.Errorf("the largest number becomes %v", got)
	}
	for name, v := range map[string][]float32{
		// The numbers nearly share a scale, so that one is tried. In the first it is
		// too large for a float32, and in the second it gives one number back wrong.
		"scale":     {most, most / 2 * (1 + 1.0/(1<<20))},
		"rounding":  {1, 0.5 * (1 + 3.5/(1<<21))},
		"no scale":  {1, 1.0 / 3, 1.0 / 7, 0.123456},
		"its scale": {0.3, 0.3 * 0.75, 0, -0.3 / 128},
	} {
		half, scale, ok := fitHalf([]uint16{5}, v)
		if half[0] != 5 {
			t.Errorf("%s: the vector before it changed", name)
		}
		if ok != (name == "its scale") {
			t.Errorf("%s: %v", name, ok)
		}
		if !ok && len(half) != 1 {
			t.Errorf("%s: %d numbers are left", name, len(half)-1)
		}
		if ok && !gives(half[1:], scale, v) {
			t.Errorf("%s: a reader gets another vector", name)
		}
	}
}

// A page after the last result is empty, and no document is kept to find that out.
func TestPastTheEnd(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	for offset, want := range map[int]int{99: 1, 100: 0, 101: 0, math.MaxInt - 1: 0} {
		s := ix.NewSearcher()
		res, err := s.Search(t.Context(), Request{Limit: 1, Offset: offset})
		if err != nil || res.Total != 100 || len(res.Hits) != want {
			t.Errorf("from %d: %+v, %v", offset, res, err)
		}
		if n := len(s.top); want == 0 && n != 0 {
			t.Errorf("from %d: %d documents are kept", offset, n)
		}
	}
}
