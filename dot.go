// SPDX-License-Identifier: Apache-2.0

package goardex

const (
	step  = 32   // how many numbers the vector instructions take at a time
	piece = 1024 // how many products a float32 adds up without losing too much
)

// dot multiplies two vectors of the same length, number by number, and adds
// the products up.
func dot(a, b []float32) float64 {
	sum := 0.0
	for ; len(a) > piece; a, b = a[piece:], b[piece:] {
		sum += float64(dotPiece(a[:piece], b))
	}
	return sum + float64(dotPiece(a, b))
}

// dotHalf is dot for numbers of which b has the upper halves.
func dotHalf(a []float32, b []uint16) float64 {
	sum := 0.0
	for ; len(a) > piece; a, b = a[piece:], b[piece:] {
		sum += float64(dotHalfPiece(a[:piece], b))
	}
	return sum + float64(dotHalfPiece(a, b))
}

func dotPiece(a, b []float32) float32 {
	b = b[:len(a)]
	n := len(a) &^ (step - 1)
	if !native || n == 0 {
		return dotGo(a, b)
	}
	var s [8]float32
	dotNative(&a[0], &b[0], n, &s)
	return total(&s) + dotGo(a[n:], b[n:])
}

func dotHalfPiece(a []float32, b []uint16) float32 {
	b = b[:len(a)]
	n := len(a) &^ (step - 1)
	if !native || n == 0 {
		return dotHalfGo(a, b)
	}
	var s [8]float32
	dotHalfNative(&a[0], &b[0], n, &s)
	return total(&s) + dotHalfGo(a[n:], b[n:])
}

func total(s *[8]float32) float32 {
	return ((s[0] + s[1]) + (s[2] + s[3])) + ((s[4] + s[5]) + (s[6] + s[7]))
}

// dotGo is dot in plain Go. Eight sums at a time are as fast as that gets.
func dotGo(a, b []float32) float32 {
	b = b[:len(a)]
	var s [8]float32
	i := 0
	for ; i+8 <= len(a); i += 8 {
		x, y := a[i:i+8:i+8], b[i:i+8:i+8]
		s[0] += x[0] * y[0]
		s[1] += x[1] * y[1]
		s[2] += x[2] * y[2]
		s[3] += x[3] * y[3]
		s[4] += x[4] * y[4]
		s[5] += x[5] * y[5]
		s[6] += x[6] * y[6]
		s[7] += x[7] * y[7]
	}
	for ; i < len(a); i++ {
		s[0] += a[i] * b[i]
	}
	return total(&s)
}

// dotHalfGo is dotHalf in plain Go.
func dotHalfGo(a []float32, b []uint16) float32 {
	b = b[:len(a)]
	var s [8]float32
	i := 0
	for ; i+8 <= len(a); i += 8 {
		x, y := a[i:i+8:i+8], b[i:i+8:i+8]
		s[0] += x[0] * widen(y[0])
		s[1] += x[1] * widen(y[1])
		s[2] += x[2] * widen(y[2])
		s[3] += x[3] * widen(y[3])
		s[4] += x[4] * widen(y[4])
		s[5] += x[5] * widen(y[5])
		s[6] += x[6] * widen(y[6])
		s[7] += x[7] * widen(y[7])
	}
	for ; i < len(a); i++ {
		s[0] += a[i] * widen(b[i])
	}
	return total(&s)
}
