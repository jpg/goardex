// SPDX-License-Identifier: Apache-2.0

//go:build !(arm64 || amd64) || goardex_portable

package goardex

import "testing"

// Where there are no vector instructions, nothing may ask for them.
func TestNoNative(t *testing.T) {
	for want, f := range map[string]func(){
		"goardex: no dotNative":     func() { dotNative(nil, nil, 0, nil) },
		"goardex: no dotHalfNative": func() { dotHalfNative(nil, nil, 0, nil) },
	} {
		func() {
			defer func() {
				if got := recover(); got != want {
					t.Errorf("panicked with %v, want %s", got, want)
				}
			}()
			f()
		}()
	}
}
