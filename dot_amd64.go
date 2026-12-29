// SPDX-License-Identifier: Apache-2.0

//go:build !goardex_portable

package goardex

// native is whether this processor has AVX2 and FMA, and the operating system
// saves their registers.
var native = detect(cpuid, xgetbv)

// detect finds that out from what the processor says of itself. xgetbv crashes on one
// without OSXSAVE, so that is looked at first.
func detect(cpuid func(leaf, sub uint32) (eax, ebx, ecx, edx uint32), xgetbv func() uint32) bool {
	const (
		fma     = 1 << 12 // leaf 1, ECX
		osxsave = 1 << 27
		avx     = 1 << 28
		avx2    = 1 << 5 // leaf 7, EBX
		ymm     = 1<<1 | 1<<2
	)
	if most, _, _, _ := cpuid(0, 0); most < 7 {
		return false
	}
	const base = fma | osxsave | avx
	if _, _, c, _ := cpuid(1, 0); c&base != base {
		return false
	}
	_, b, _, _ := cpuid(7, 0)
	return xgetbv()&ymm == ymm && b&avx2 != 0
}

func cpuid(leaf, sub uint32) (eax, ebx, ecx, edx uint32)

// xgetbv returns the low half of register XCR0. It needs OSXSAVE.
func xgetbv() uint32
