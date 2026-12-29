// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"runtime"
	"testing"

	"github.com/jpg/goardex/analysis/whitespace"
)

// builderOf has vectors, whole or in 16 bits, and stored bytes. Every fifth
// document has neither.
func builderOf(t *testing.T, docs, dims, size int, compact bool) *Builder {
	t.Helper()
	r := rand.New(rand.NewPCG(12, 24))
	vector, card := Vector("vector", dims), Stored("card")
	if compact {
		vector = vector.Compact()
	}
	b, err := NewBuilder(vector, card)
	if err != nil {
		t.Fatal(err)
	}
	v, c := make([]float32, dims), make([]byte, size)
	for i := range docs {
		var values []Value
		if i%5 != 4 {
			for j := range v {
				v[j] = float32(r.NormFloat64())
			}
			for j := range c {
				c[j] = byte(r.Uint32())
			}
			values = []Value{vector.Value(v), card.Value(c)}
		}
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	return b
}

// Wherever the writing stops, WriteTo says how much was written and why.
func TestWriteToStopsAnywhere(t *testing.T) {
	for _, compact := range []bool{false, true} {
		for _, docs := range []int{9, 9000} { // 9000 are written in several parts
			b := builderOf(t, docs, 3, 7, compact)
			var whole bytes.Buffer
			if n, err := b.WriteTo(&whole); err != nil || n != int64(whole.Len()) {
				t.Fatal(n, whole.Len(), err)
			}
			ix, err := Open(whole.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if err := ix.Verify(); err != nil {
				t.Fatal(err)
			}
			for limit := 0; limit < whole.Len(); limit += 1 + docs/3 {
				w := &failAfter{limit}
				if n, err := b.WriteTo(w); n != int64(limit) || !errors.Is(err, errFail) {
					t.Fatalf("compact %v, room for %d of %d: wrote %d, %v", compact, limit, whole.Len(), n, err)
				}
			}
		}
	}
}

// Writing takes room for the vectors in 16 bits, and no other copy of them or
// of what is stored.
func TestWriteToCopiesLittle(t *testing.T) {
	const docs, dims, size = 4000, 512, 2048
	b := builderOf(t, docs, dims, size, true)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := b.WriteTo(io.Discard); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got, most := after.TotalAlloc-before.TotalAlloc, uint64(docs*dims*2+1<<20); got > most {
		t.Errorf("%d KB allocated; at most %d", got>>10, most>>10)
	}
}

// Every number of a compact vector comes back to within one part in 256, and Verify has
// nothing against the vector.
func TestRoundHalf(t *testing.T) {
	const tiny, huge = math.SmallestNonzeroFloat32, math.MaxFloat32
	r := rand.New(rand.NewPCG(3, 14))
	tests := [][]float32{
		{1.5e38, 3.0543447e38}, {1e38, 3.252e38}, {huge, 0}, {-huge, tiny}, {huge / 1.5, 1e-39}, // long
		{tiny, 1}, {1.11111e-42, 2.34567e-42}, {-3 * tiny, 257 * tiny}, {0x1.234p-126, 0x1.fffp-127}, {1e-40, 1e30}, // short
		{0, 0}, {0.3, -0.7},
	}
	for range 2000 {
		// Over the whole range of float32, and close together.
		a := math.Ldexp(1+r.Float64(), r.IntN(276)-149)
		tests = append(tests, []float32{float32(a), float32(math.Ldexp(a, -r.IntN(200)))}, []float32{float32(a), -float32(a * r.Float64())})
	}
	f := Vector("v", 2).Compact()
	b, err := NewBuilder(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range tests {
		if err := b.Add(f.Value(v)); err != nil {
			t.Fatal(v, err)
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
		t.Fatal(err)
	}
	all, err := f.Column(ix)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range tests {
		got, _ := all.At(Doc(i))
		most := 1.0001 / 256
		if exactLength(v) > huge*0.99 {
			most = 1.0 / 128
		}
		for j, x := range v {
			lost := math.Abs(float64(x)) < 0x1p-126 && max(math.Abs(float64(v[0])), math.Abs(float64(v[1]))) > 0x1p103
			if !lost && math.Abs(float64(got[j])-float64(x)) > math.Abs(float64(x))*most {
				t.Errorf("%v came back as %v", v, got)
			}
		}
	}

	// A model's own numbers fit in 16 bits, but not if the length then does not fit in 32.
	whole := Vector("v", 2)
	for _, sides := range [][3]float64{{3, 4, 5}, {5, 12, 13}, {8, 15, 17}, {7, 24, 25}, {20, 21, 29}, {12, 35, 37}, {28, 45, 53}, {33, 56, 65}} {
		b, err := NewBuilder(whole)
		if err != nil {
			t.Fatal(err)
		}
		v := []float32{float32(huge / sides[2] * sides[0]), float32(huge / sides[2] * sides[1])}
		if err := b.Add(whole.Value(v)); err != nil {
			continue
		}
		out.Reset()
		if _, err := b.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		if ix, err = Open(out.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := ix.Verify(); err != nil {
			t.Error(v, err)
		}
	}
}

// Fields that hold little take little memory, however many there are.
func TestSmallFields(t *testing.T) {
	var fields []Field
	var values []Value
	for i := range 128 {
		f := Text(fmt.Sprint("f", i), whitespace.Analyzer).WithPositions()
		fields, values = append(fields, f), append(values, f.Value("a few words"))
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	b, err := NewBuilder(fields...)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.WriteTo(io.Discard); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 6<<20 {
		t.Errorf("%d KB allocated", got>>10)
	}
}
