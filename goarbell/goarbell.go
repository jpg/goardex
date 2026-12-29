// SPDX-License-Identifier: Apache-2.0

// Package goarbell is search in reverse. It keeps what many people want, and
// when something new arrives it finds everyone whose wish it meets.
//
// A wish is a [goardex.Filter], and an item is its [goardex.Value]s, so what finds
// an item in a search also finds it for somebody who is waiting. Queries can be
// wishes too, phrases among them, with [goardex.Query.Filter]. See the example.
//
// A wish is a yes or no question, so Goarbell does not rank. It cuts a large
// number of people down to those who could want the item, and leaves it to the
// caller to put them in order, or to ask anything else of them.
//
// # Concurrency
//
// An [Index] never changes, and any number of goroutines can use it at once. A
// [Builder] is for one goroutine. It can go on changing wishes and making the
// next Index while others match against the last. The package starts no
// goroutines.
package goarbell

import "errors"

// Errors about fields are those of goardex, such as [goardex.ErrField].
var (
	// ErrFormat reports data that is not a goarbell file.
	ErrFormat = errors.New("goarbell: not an index")
	// ErrVersion reports a file that needs a newer goarbell.
	ErrVersion = errors.New("goarbell: the index needs a newer version")
	// ErrDamaged reports a goarbell file with impossible contents.
	ErrDamaged = errors.New("goarbell: damaged index")
	// ErrNoWish reports a key or number that no wish has.
	ErrNoWish = errors.New("goarbell: no such wish")
)
