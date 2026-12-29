// SPDX-License-Identifier: Apache-2.0

//go:build !goardex_portable

#include "textflag.h"

// Eight registers of four sums each, V16 to V23, keep the processor's
// multipliers busy while each sum waits for the one before it.

#define CLEAR \
	VEOR V16.B16, V16.B16, V16.B16 \
	VEOR V17.B16, V17.B16, V17.B16 \
	VEOR V18.B16, V18.B16, V18.B16 \
	VEOR V19.B16, V19.B16, V19.B16 \
	VEOR V20.B16, V20.B16, V20.B16 \
	VEOR V21.B16, V21.B16, V21.B16 \
	VEOR V22.B16, V22.B16, V22.B16 \
	VEOR V23.B16, V23.B16, V23.B16

// FINISH leaves eight sums in s. Go's assembler has no vector addition of
// float32s, so it multiplies by 1 and adds.
#define FINISH \
	FMOVS $1.0, F30              \
	VDUP  V30.S[0], V30.S4       \
	VFMLA V18.S4, V30.S4, V16.S4 \
	VFMLA V19.S4, V30.S4, V17.S4 \
	VFMLA V22.S4, V30.S4, V20.S4 \
	VFMLA V23.S4, V30.S4, V21.S4 \
	VFMLA V20.S4, V30.S4, V16.S4 \
	VFMLA V21.S4, V30.S4, V17.S4 \
	VST1  [V16.S4, V17.S4], (R3)

// func dotNative(a, b *float32, n int, s *[8]float32)
TEXT ·dotNative(SB), NOSPLIT, $0-32
	MOVD a+0(FP), R0
	MOVD b+8(FP), R1
	MOVD n+16(FP), R2
	MOVD s+24(FP), R3
	CLEAR

loop:
	VLD1.P 64(R0), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1.P 64(R0), [V4.S4, V5.S4, V6.S4, V7.S4]
	VLD1.P 64(R1), [V8.S4, V9.S4, V10.S4, V11.S4]
	VLD1.P 64(R1), [V12.S4, V13.S4, V14.S4, V15.S4]
	VFMLA  V8.S4, V0.S4, V16.S4
	VFMLA  V9.S4, V1.S4, V17.S4
	VFMLA  V10.S4, V2.S4, V18.S4
	VFMLA  V11.S4, V3.S4, V19.S4
	VFMLA  V12.S4, V4.S4, V20.S4
	VFMLA  V13.S4, V5.S4, V21.S4
	VFMLA  V14.S4, V6.S4, V22.S4
	VFMLA  V15.S4, V7.S4, V23.S4
	SUBS   $32, R2, R2
	BNE    loop
	FINISH
	RET

// func dotHalfNative(a *float32, b *uint16, n int, s *[8]float32)
TEXT ·dotHalfNative(SB), NOSPLIT, $0-32
	MOVD a+0(FP), R0
	MOVD b+8(FP), R1
	MOVD n+16(FP), R2
	MOVD s+24(FP), R3
	CLEAR
	VEOR V31.B16, V31.B16, V31.B16

loop:
	VLD1.P 64(R0), [V0.S4, V1.S4, V2.S4, V3.S4]
	VLD1.P 64(R0), [V4.S4, V5.S4, V6.S4, V7.S4]
	VLD1.P 64(R1), [V24.H8, V25.H8, V26.H8, V27.H8]

	// Put 16 bits of 0 below each number.
	VZIP1 V24.H8, V31.H8, V8.H8
	VZIP2 V24.H8, V31.H8, V9.H8
	VZIP1 V25.H8, V31.H8, V10.H8
	VZIP2 V25.H8, V31.H8, V11.H8
	VZIP1 V26.H8, V31.H8, V12.H8
	VZIP2 V26.H8, V31.H8, V13.H8
	VZIP1 V27.H8, V31.H8, V14.H8
	VZIP2 V27.H8, V31.H8, V15.H8
	VFMLA V8.S4, V0.S4, V16.S4
	VFMLA V9.S4, V1.S4, V17.S4
	VFMLA V10.S4, V2.S4, V18.S4
	VFMLA V11.S4, V3.S4, V19.S4
	VFMLA V12.S4, V4.S4, V20.S4
	VFMLA V13.S4, V5.S4, V21.S4
	VFMLA V14.S4, V6.S4, V22.S4
	VFMLA V15.S4, V7.S4, V23.S4
	SUBS  $32, R2, R2
	BNE   loop
	FINISH
	RET
