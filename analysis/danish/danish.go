// SPDX-License-Identifier: Apache-2.0

// Package danish splits Danish text into words, in lower case and with common endings
// removed. It leaves no word out.
//
// Endings go by the rules of Snowball 3.2. Accents that Danish does not have are removed
// first, but å, æ and ø stay, because they are letters of their own.
package danish

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball"
	rules "github.com/jpg/goardex/analysis/internal/snowball/danish"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = snowball.New(snowball.Language{
	Name:    "danish",
	Stem:    rules.Stem,
	Endings: rules.Endings,
	Native:  "åæø",
})
