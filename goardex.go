// SPDX-License-Identifier: Apache-2.0

// Package goardex builds a search index into a file and searches it inside your
// own program.
//
// Fields are typed values, declared once and shared by the program that builds
// an index and the program that searches it. A [Builder] writes the file, [Open]
// reads it, and a [Request] says what to find, what to allow and how to rank it.
// See the example.
//
// These packages go with it:
//
//   - rank has the signals that a ranking is made of
//   - analysis and those below it turn text into words
//   - live changes an index: add, replace and delete
//   - highlight marks what a search found
//   - syntax reads what people type into a search box
//   - goarbell is search in reverse: it finds who wants a new item
//
// # Concurrency
//
// An [Index] and everything read from it are safe to share between goroutines.
// A [Searcher] is for one goroutine at a time, and a search runs on the
// goroutine that asked for it. A [Builder] is for one goroutine.
package goardex

import "errors"

// Doc is a document's number, from 0, in the order of adding. It means nothing
// in another index, or another build of the same one. Use a key field for a
// lasting name.
type Doc uint32

var (
	// ErrFormat reports data that is not a goardex file.
	ErrFormat = errors.New("goardex: not an index")
	// ErrVersion reports a file that needs a newer goardex.
	ErrVersion = errors.New("goardex: the index needs a newer version")
	// ErrDamaged reports a goardex file with impossible contents.
	ErrDamaged = errors.New("goardex: damaged index")
	// ErrField reports a field that the index does not have.
	ErrField = errors.New("goardex: no such field")
	// ErrFieldType reports a field that the index has with another type, or
	// other dimensions.
	ErrFieldType = errors.New("goardex: field has another type")
	// ErrAnalyzer reports a text field that was built with another analyser, or
	// another version of it.
	ErrAnalyzer = errors.New("goardex: field has another analyser")
	// ErrOtherFile reports a field whose values are in the build's second file,
	// which has not been joined. See [Index.Join].
	ErrOtherFile = errors.New("goardex: field is in another file")
	// ErrNoPositions reports a phrase in a field whose file does not say where
	// words are. See [TextField.WithPositions].
	ErrNoPositions = errors.New("goardex: field has no positions")
	// ErrNoDocument reports a key or number that no document has.
	ErrNoDocument = errors.New("goardex: no such document")
	// ErrNoVector reports a search for documents like one without a vector.
	ErrNoVector = errors.New("goardex: document has no vector")
)
