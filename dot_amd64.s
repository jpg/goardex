// SPDX-License-Identifier: Apache-2.0

//go:build !goardex_portable

#include "textflag.h"

// Four registers of eight sums each, Y0 to Y3, keep the processor's
// multipliers busy while each sum waits for the one before it.

#define CLEAR \
	VXORPS Y0, Y0, Y0 \
	VXORPS Y1, Y1, Y1 \
	VXORPS Y2, Y2, Y2 \
	VXORPS Y3, Y3, Y3

// FINISH leaves eight sums in s.
#define FINISH \
	VADDPS  Y2, Y0, Y0 \
	VADDPS  Y3, Y1, Y1 \
	VADDPS  Y1, Y0, Y0 \
	VMOVUPS Y0, (DX)   \
	VZEROUPPER

// func dotNative(a, b *float32, n int, s *[8]float32)
TEXT ·dotNative(SB), NOSPLIT, $0-32
	MOVQ a+0(FP), AX
	MOVQ b+8(FP), BX
	MOVQ n+16(FP), CX
	MOVQ s+24(FP), DX
	CLEAR

loop:
	VMOVUPS     (BX), Y4
	VMOVUPS     32(BX), Y5
	VMOVUPS     64(BX), Y6
	VMOVUPS     96(BX), Y7
	VFMADD231PS (AX), Y4, Y0
	VFMADD231PS 32(AX), Y5, Y1
	VFMADD231PS 64(AX), Y6, Y2
	VFMADD231PS 96(AX), Y7, Y3
	ADDQ        $128, AX
	ADDQ        $128, BX
	SUBQ        $32, CX
	JNE         loop
	FINISH
	RET

// func dotHalfNative(a *float32, b *uint16, n int, s *[8]float32)
TEXT ·dotHalfNative(SB), NOSPLIT, $0-32
	MOVQ a+0(FP), AX
	MOVQ b+8(FP), BX
	MOVQ n+16(FP), CX
	MOVQ s+24(FP), DX
	CLEAR

loop:
	// Put 16 bits of 0 below each number.
	VPMOVZXWD   (BX), Y4
	VPMOVZXWD   16(BX), Y5
	VPMOVZXWD   32(BX), Y6
	VPMOVZXWD   48(BX), Y7
	VPSLLD      $16, Y4, Y4
	VPSLLD      $16, Y5, Y5
	VPSLLD      $16, Y6, Y6
	VPSLLD      $16, Y7, Y7
	VFMADD231PS (AX), Y4, Y0
	VFMADD231PS 32(AX), Y5, Y1
	VFMADD231PS 64(AX), Y6, Y2
	VFMADD231PS 96(AX), Y7, Y3
	ADDQ        $128, AX
	ADDQ        $64, BX
	SUBQ        $32, CX
	JNE         loop
	FINISH
	RET

// func cpuid(leaf, sub uint32) (eax, ebx, ecx, edx uint32)
TEXT ·cpuid(SB), NOSPLIT, $0-24
	MOVL leaf+0(FP), AX
	MOVL sub+4(FP), CX
	CPUID
	MOVL AX, eax+8(FP)
	MOVL BX, ebx+12(FP)
	MOVL CX, ecx+16(FP)
	MOVL DX, edx+20(FP)
	RET

// func xgetbv() uint32
TEXT ·xgetbv(SB), NOSPLIT, $0-4
	XORL CX, CX
	XGETBV
	MOVL AX, ret+0(FP)
	RET
