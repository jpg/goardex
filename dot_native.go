// SPDX-License-Identifier: Apache-2.0

//go:build (arm64 || amd64) && !goardex_portable

package goardex

// dotNative multiplies n numbers of a and b, where n is a multiple of step and
// not 0, and leaves eight sums in s.
//
//go:noescape
func dotNative(a, b *float32, n int, s *[8]float32)

// dotHalfNative is dotNative for numbers of which b has the upper halves.
//
//go:noescape
func dotHalfNative(a *float32, b *uint16, n int, s *[8]float32)
