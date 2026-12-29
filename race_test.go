// SPDX-License-Identifier: Apache-2.0

//go:build race

package goardex_test

// The race detector allocates memory of its own.
const raceDetector = true
