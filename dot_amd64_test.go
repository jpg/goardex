// SPDX-License-Identifier: Apache-2.0

//go:build !goardex_portable

package goardex

import "testing"

// Vector instructions that the processor lacks crash the program, and so does xgetbv
// on one that does not have it.
func TestDetect(t *testing.T) {
	const (
		leaf1 = 1<<12 | 1<<27 | 1<<28 // FMA, OSXSAVE, AVX
		avx2  = 1 << 5
		ymm   = 1<<1 | 1<<2
	)
	detected := func(most, c1, b7, saved uint32) bool {
		return detect(func(leaf, _ uint32) (a, b, c, d uint32) {
			switch {
			case leaf == 0:
				return most, 0, 0, 0
			case leaf > most:
				t.Fatalf("asked for leaf %d of %d", leaf, most)
			case leaf == 1:
				return 0, 0, c1, 0
			}
			return 0, b7, 0, 0
		}, func() uint32 {
			if c1&(1<<27) == 0 {
				t.Fatal("xgetbv without OSXSAVE")
			}
			return saved
		})
	}
	const all = 1<<32 - 1
	if !detected(7, leaf1, avx2, ymm) || !detected(all, all, all, all) {
		t.Error("not found where all of it is")
	}
	if detected(6, all, all, all) {
		t.Error("found without leaf 7")
	}
	for bit := range 32 {
		off := uint32(1) << bit
		if got, want := detected(7, all&^off, all, all), leaf1&off == 0; got != want {
			t.Errorf("leaf 1 without bit %d: %v", bit, got)
		}
		if got, want := detected(7, all, all&^off, all), avx2&off == 0; got != want {
			t.Errorf("leaf 7 without bit %d: %v", bit, got)
		}
		if got, want := detected(7, all, all, all&^off), ymm&off == 0; got != want {
			t.Errorf("XCR0 without bit %d: %v", bit, got)
		}
	}
}
