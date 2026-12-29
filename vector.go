// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"errors"
	"fmt"
	"math"
	"unsafe"

	"github.com/jpg/goaring"
)

// vectors is a field's Vectors section. One of full and half has the numbers.
type vectors struct {
	dims    int
	n       uint32
	form    uint32
	full    []float32
	half    []uint16
	scales  []float32
	lengths []float32
	present *goaring.Bitmap
}

func checkVector(v []float32, dims int) error {
	if len(v) != dims {
		return fmt.Errorf("%w: %d dimensions, not %d", ErrFieldType, len(v), dims)
	}
	sum := 0.0
	for _, x := range v {
		if x != x || x-x != 0 {
			return errors.New("a vector with NaN or infinity")
		}
		sum += float64(float64(x) * float64(x))
	}
	length := float32(math.Sqrt(sum))
	if length > math.MaxFloat32 || length == 0 && sum != 0 {
		return errors.New("a vector too long or too short to measure")
	}
	return nil
}

func vectorLength(v []float32) float32 { return float32(exactLength(v)) }

// exactLength is vectorLength without the last rounding, which matters for the smallest
// numbers.
func exactLength(v []float32) float64 {
	sum := 0.0
	for _, x := range v {
		sum += float64(float64(x) * float64(x))
	}
	return math.Sqrt(sum)
}

// widen turns the upper half of a float32 into the whole.
func widen(h uint16) float32 { return math.Float32frombits(uint32(h) << 16) }

// narrow is the nearest number that has only an upper half. Of two as near, it
// is the one whose last bit is 0.
func narrow(x float32) uint16 {
	b := math.Float32bits(x)
	h := b >> 16
	if low := b & 0xffff; low > 0x8000 || low == 0x8000 && h&1 == 1 {
		h++
	}
	if h&0x7f80 == 0x7f80 { // rounded up to infinity
		h--
	}
	return uint16(h)
}

// fitHalf finds a scale with which a vector's numbers all have 8 significant
// bits, and appends them to dst. A model that works in such numbers gives them,
// even if it then scales the vector to length 1.
func fitHalf(dst []uint16, v []float32) (out []uint16, scale float32, ok bool) {
	top := 0.0
	for _, x := range v {
		top = max(top, math.Abs(float64(x)))
	}
	if top == 0 {
		return append(dst, make([]uint16, len(v))...), 1, true
	}
	// The largest number is one of 128 to 255, over 128, times the scale.
	for m := 128; m < 256; m++ {
		s := top * 128 / float64(m)
		low, high := math.Inf(1), 0.0
		for _, x := range v {
			if x == 0 {
				continue
			}
			y := math.Abs(float64(x)) / s
			ratio := y / float64(widen(narrow(float32(y))))
			low, high = min(low, ratio), max(high, ratio)
			if !(high-low < 1.0/(1<<19)) {
				break
			}
		}
		if !(high-low < 1.0/(1<<19)) {
			continue
		}
		scale = float32(s * (low + high) / 2)
		if scale <= 0 || scale > math.MaxFloat32 {
			continue
		}
		start := len(dst)
		for _, x := range v {
			dst = append(dst, narrow(float32(float64(x)/float64(scale))))
		}
		if gives(dst[start:], scale, v) {
			return dst, scale, true
		}
		dst = dst[:start]
	}
	return dst, 0, false
}

// gives reports whether a reader gets v back, to within one part in 2^21, and can measure
// its length.
func gives(half []uint16, scale float32, v []float32) bool {
	sum := 0.0
	for i, x := range v {
		got := float64(float32(widen(half[i]) * scale))
		want := float64(x)
		if !(math.Abs(got-want) <= math.Abs(want)/(1<<21)) {
			return false
		}
		sum += float64(got * got)
	}
	return float32(math.Sqrt(sum)) <= math.MaxFloat32
}

// roundHalf appends a vector's numbers, rounded to 8 significant bits. The scale is 1, but
// for a vector with numbers so small that a float32 has fewer bits for them.
func roundHalf(dst []uint16, v []float32) (out []uint16, scale float32) {
	const least, up = 0x1p-126, 1 << 23
	small, top := false, 0.0
	for _, x := range v {
		size := math.Abs(float64(x))
		small, top = small || size > 0 && size < least, max(top, size)
	}
	scale = 1
	if small && top*up < math.MaxFloat32/2 {
		scale = 1.0 / up
	}
	start, sum := len(dst), 0.0
	for _, x := range v {
		h := narrow(x / scale)
		dst = append(dst, h)
		got := float64(widen(h)) * float64(scale)
		sum += float64(got * got)
	}
	if math.Sqrt(sum) >= math.MaxFloat32 {
		// Rounded up, the vector is too long to measure.
		for i, x := range v {
			dst[start+i] = uint16(math.Float32bits(x) >> 16)
		}
	}
	return dst, scale
}

func (f *fieldBuilder) vectorsSection(n uint32) (writing, error) {
	count := (len(f.vectors) + len(f.half)) / f.dims
	half, scales := f.half, f.scales
	fits := true
	for i := len(scales); i < count; i++ {
		v := f.vectors[i*f.dims : (i+1)*f.dims]
		var scale float32
		var ok bool
		if half, scale, ok = fitHalf(half, v); !ok {
			if !f.compact {
				fits = false
				break
			}
			half, scale = roundHalf(half, v)
		}
		if i == 0 { // most fields that do not fit show it here, before this takes room for all
			half, scales = append(make([]uint16, 0, len(f.vectors)), half...), make([]float32, 0, count)
		}
		scales = append(scales, scale)
	}
	form := uint32(1)
	if !fits || count == 0 && !f.compact {
		form = 0
	}
	out := le.AppendUint32(nil, uint32(f.dims))
	out = le.AppendUint32(out, uint32(count))
	out = le.AppendUint32(out, form)
	out = append(out, make([]byte, vectorsHeader-len(out))...)
	lengths := make([]float32, count)
	var end []byte // what follows the numbers
	if form == 0 {
		half = nil // the numbers are written as they are
		for i := range lengths {
			lengths[i] = vectorLength(f.vectors[i*f.dims : (i+1)*f.dims])
		}
	} else {
		end = make([]byte, 2*(len(half)%2)) // so that what follows is aligned to 4
		v := make([]float32, f.dims)
		for i, s := range scales {
			end = le.AppendUint32(end, math.Float32bits(s))
			lengths[i] = vectorLength(scaled(v, half[i*f.dims:], s))
		}
	}
	for _, l := range lengths {
		end = le.AppendUint32(end, math.Float32bits(l))
	}
	numbers := writeEach(half, le.AppendUint16)
	if form == 0 {
		numbers = writeEach(f.vectors, func(b []byte, x float32) []byte { return le.AppendUint32(b, math.Float32bits(x)) })
	}
	present, err := f.appendPresent(nil, n)
	return inTurn(asIs(out), numbers, asIs(end), asIs(present)), err
}

func scaled(dst []float32, half []uint16, scale float32) []float32 {
	for i := range dst {
		dst[i] = widen(half[i]) * scale
	}
	return dst
}

func openVectors(data []byte, dims int, n uint32) (*vectors, error) {
	if len(data) < vectorsHeader || le.Uint32(data) != uint32(dims) {
		return nil, damaged("vectors")
	}
	v := &vectors{dims: dims, n: le.Uint32(data[4:])}
	numbers := uint64(v.n) * uint64(dims)
	form := le.Uint32(data[8:])
	v.form = form
	var a, scales, lengths array
	rest, ok := data[vectorsHeader:], false
	switch form {
	case 0:
		if a, rest, ok = takeArray(rest, numbers, 4); !ok {
			return nil, damaged("vectors are cut short")
		}
		v.full = view[float32](a.b, 4)
	case 1:
		if a, rest, ok = takeArray(rest, numbers, 2); !ok {
			return nil, damaged("vectors are cut short")
		}
		v.half = view[uint16](a.b, 2)
		gap := alignUp(len(a.b), 4) - len(a.b)
		if gap > len(rest) {
			return nil, damaged("vectors are cut short")
		}
		if scales, rest, ok = takeArray(rest[gap:], uint64(v.n), 4); !ok {
			return nil, damaged("scales of vectors are cut short")
		}
		v.scales = view[float32](scales.b, 4)
	default:
		return nil, fmt.Errorf("%w: vectors of form %d", ErrVersion, form)
	}
	if lengths, rest, ok = takeArray(rest, uint64(v.n), 4); !ok {
		return nil, damaged("lengths of vectors are cut short")
	}
	v.lengths = view[float32](lengths.b, 4)
	var err error
	v.present, err = openPresent(rest, v.n, n)
	return v, err
}

// view reads numbers where they lie, or copies them if this machine cannot.
func view[T uint16 | float32](b []byte, size int) []T {
	n := len(b) / size
	if n == 0 {
		return nil
	}
	if p := unsafe.Pointer(&b[0]); littleEndian && uintptr(p)%uintptr(size) == 0 {
		return unsafe.Slice((*T)(p), n)
	}
	out := make([]T, n)
	switch out := any(out).(type) {
	case []uint16:
		for i := range out {
			out[i] = le.Uint16(b[2*i:])
		}
	case []float32:
		for i := range out {
			out[i] = math.Float32frombits(le.Uint32(b[4*i:]))
		}
	}
	return out
}

// index returns the place of a document's vector.
func (v *vectors) index(doc uint32) (int, bool) {
	if v.present == nil {
		return int(doc), true
	}
	if !v.present.Contains(doc) {
		return 0, false
	}
	return int(v.present.Rank(doc)), true
}

// read returns a vector, which is a copy if it is stored in 16 bits.
func (v *vectors) read(i int) []float32 {
	if v.half == nil {
		return v.readInto(nil, i)
	}
	return v.readInto(make([]float32, v.dims), i)
}

// readInto is read with room for the copy.
func (v *vectors) readInto(buf []float32, i int) []float32 {
	lo, hi := i*v.dims, (i+1)*v.dims
	if v.half == nil {
		return v.full[lo:hi:hi]
	}
	return scaled(buf, v.half[lo:hi], v.scales[i])
}

// likeness compares one vector with many.
type likeness struct {
	v      *vectors
	unit   []float32 // the vector to compare with, scaled to length 1
	length float64
}

// set gets ready to compare with q.
func (l *likeness) set(v *vectors, q []float32) error {
	if err := checkVector(q, v.dims); err != nil {
		return err
	}
	l.v, l.length = v, exactLength(q)
	l.unit = l.unit[:0]
	for _, x := range q {
		if l.length > 0 {
			x = float32(float64(x) / l.length)
		}
		l.unit = append(l.unit, x)
	}
	return nil
}

// cosine is the similarity of vector i, from -1 to 1.
func (l *likeness) cosine(i int) float64 {
	v := l.v
	length := float64(v.lengths[i])
	if l.length == 0 || !(length > 0) {
		return 0
	}
	lo, hi := i*v.dims, (i+1)*v.dims
	c := 0.0
	switch {
	case length < 1e-15 || length > 1e18:
		// Products of numbers this small or large do not fit a float32.
		x := v.read(i)
		for j, x := range x {
			c += float64(float64(x) * float64(l.unit[j]))
		}
		c /= exactLength(x)
	case v.half != nil:
		c = dotHalf(l.unit, v.half[lo:hi]) * float64(v.scales[i]) / length
	default:
		c = dot(l.unit, v.full[lo:hi]) / length
	}
	if c != c {
		return 0 // only a damaged file has such a vector
	}
	return max(-1, min(1, c))
}
