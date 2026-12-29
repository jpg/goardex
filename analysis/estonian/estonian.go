// SPDX-License-Identifier: Apache-2.0

// Package estonian splits Estonian text into words, in lower case and with common endings
// removed. It leaves no word out.
//
// Endings go by the rules of Snowball 3.2. Accents that Estonian does not have are
// removed first, but õ, ä, ö, ü, š and ž stay, because they are letters of their own.
package estonian

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball"
	rules "github.com/jpg/goardex/analysis/internal/snowball/estonian"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = snowball.New(snowball.Language{
	Name:    "estonian",
	Stem:    rules.Stem,
	Endings: rules.Endings,
	Native:  "õäöüšž",
})
