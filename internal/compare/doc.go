// SPDX-License-Identifier: Apache-2.0

// Package compare checks and times goardex against legacy, which is Bleve, in the cases
// that came up when programs changed over from it. It is a module of its own, so that
// nothing else depends on Bleve.
//
//	go test -bench .
package compare
