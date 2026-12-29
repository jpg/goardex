// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

func randomVectors(r *rand.Rand, n int) (a, b []float32, half []uint16) {
	for range n {
		a = append(a, float32(r.NormFloat64()))
		h := narrow(float32(r.NormFloat64() * math.Exp(r.NormFloat64()*3)))
		half = append(half, h)
		b = append(b, widen(h))
	}
	return a, b, half
}

func TestDot(t *testing.T) {
	t.Log("vector instructions:", native)
	r := rand.New(rand.NewPCG(1, 1))
	for n := range 310 {
		if n >= 300 { // some of several pieces
			n = piece*(n-299)/3 + r.IntN(40)
		}
		for shift := range 3 {
			a, b, half := randomVectors(r, n+shift)
			a, b, half = a[shift:], b[shift:], half[shift:]
			want, size := 0.0, 0.0
			for i := range a {
				p := float64(a[i]) * float64(b[i])
				want += p
				size += math.Abs(p)
			}
			for name, got := range map[string]float64{
				"dot": dot(a, b), "dotHalf": dotHalf(a, half), "dotGo": float64(dotGo(a, b)), "dotHalfGo": float64(dotHalfGo(a, half)),
			} {
				if math.Abs(got-want) > size*1e-6 {
					t.Fatalf("%s of %d numbers is %v, want %v", name, n, got, want)
				}
			}
			if x, y := dot(a, b), dotHalf(a, half); x != y {
				t.Fatalf("%d numbers: dot is %v and dotHalf %v", n, x, y)
			}
		}
	}
}

func BenchmarkDot(b *testing.B) {
	for _, n := range []int{100, 512, 1536} {
		x, y, half := randomVectors(rand.New(rand.NewPCG(1, 1)), n)
		for name, f := range map[string]func(){
			"full/go": func() { dotGo(x, y) }, "full": func() { dot(x, y) },
			"half/go": func() { dotHalfGo(x, half) }, "half": func() { dotHalf(x, half) },
		} {
			b.Run(fmt.Sprint(n, "/", name), func(b *testing.B) {
				for b.Loop() {
					f()
				}
			})
		}
	}
}

// Of two numbers as near, the one whose last bit is 0.
func TestNarrow(t *testing.T) {
	for bits, want := range map[uint32]uint16{
		0x3f808000: 0x3f80, 0x3f818000: 0x3f82, 0x3f807fff: 0x3f80, 0x3f808001: 0x3f81,
		0x7f7fffff: 0x7f7f, 0xff7fffff: 0xff7f, 0: 0, 0x80000000: 0x8000,
	} {
		if got := narrow(math.Float32frombits(bits)); got != want {
			t.Errorf("%#x becomes %#x, want %#x", bits, got, want)
		}
	}
}

// Rounding does not make a vector more than 1 like itself.
func TestLikeItself(t *testing.T) {
	for dims := 2; dims <= 100; dims++ {
		v := make([]float32, dims)
		for i := range v {
			v[i] = 1
		}
		all := &vectors{dims: dims, full: v, lengths: []float32{float32(math.Sqrt(float64(dims)))}}
		var l likeness
		if err := l.set(all, v); err != nil {
			t.Fatal(err)
		}
		if got := l.cosine(0); got > 1 || got < 1-1e-6 {
			t.Errorf("%d dimensions: %v", dims, got)
		}
	}
}
