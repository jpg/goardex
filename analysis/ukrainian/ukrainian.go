// SPDX-License-Identifier: Apache-2.0

// Package ukrainian splits Ukrainian text into words, in lower case and with common
// endings removed. It leaves no word out.
//
// Endings go by the rules of Snowball 3.2. Accents are removed after that.
package ukrainian

import (
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball"
	rules "github.com/jpg/goardex/analysis/internal/snowball/ukrainian"
)

// Analyzer is safe for use by several goroutines at once.
var Analyzer analysis.Analyzer = snowball.New(snowball.Language{
	Name:    "ukrainian",
	Stem:    rules.Stem,
	Endings: rules.Endings,
})
