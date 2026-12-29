// SPDX-License-Identifier: Apache-2.0

// Package hungarian splits Hungarian text into words, in lower case and with common
// endings removed. It leaves no word out.
//
// Endings go by the rules of Snowball 3.2. Accents are removed after that.
package hungarian

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball"
	rules "github.com/jpg/goardex/analysis/internal/snowball/hungarian"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = snowball.New(snowball.Language{
	Name:    "hungarian",
	Stem:    rules.Stem,
	Endings: rules.Endings,
})
