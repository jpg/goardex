// SPDX-License-Identifier: Apache-2.0

// Package norwegian splits Norwegian text into words, in lower case and with common
// endings removed. It leaves no word out.
//
// Endings go by the rules of Snowball 3.2. Accents that Norwegian does not have are
// removed first, but å, æ and ø stay, because they are letters of their own.
package norwegian

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball"
	rules "github.com/jpg/goardex/analysis/internal/snowball/norwegian"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = snowball.New(snowball.Language{
	Name:    "norwegian",
	Stem:    rules.Stem,
	Endings: rules.Endings,
	Native:  "åæø",
})
