// SPDX-License-Identifier: Apache-2.0

//go:build !(arm64 || amd64) || goardex_portable

package goardex

const native = false

func dotNative(a, b *float32, n int, s *[8]float32)             { panic("goardex: no dotNative") }
func dotHalfNative(a *float32, b *uint16, n int, s *[8]float32) { panic("goardex: no dotHalfNative") }
