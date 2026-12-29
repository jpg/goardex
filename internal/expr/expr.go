// SPDX-License-Identifier: Apache-2.0

// Package expr says what is in the signals that package rank makes and package
// goardex works out.
package expr

// Op says what a Node works out.
type Op uint8

const (
	Sum Op = iota + 1
	Product
	Text
	TextOverBest
	Gauss
	Exp
	Linear
	Similar
	Like
	Closest
	Lookup
	Func
)

// Node is a signal as the engine reads it. The engine knows the types behind
// each any, which this package cannot name.
type Node struct {
	Op     Op
	Factor float64
	Parts  []Node

	Floor float64 // TextOverBest

	Field any // a goardex field

	// Decay
	Origin, Scale, Offset any
	To, Missing           float64
	OneSided              bool

	Vector []float32 // Similar
	Doc    uint32    // Like, Closest
	Levels []Level

	Values    any // Lookup: a map from the field's type to float64
	Otherwise float64

	Func func(doc uint32, text, best float64) float64
}

// Level is one way for documents to agree.
type Level struct {
	Value  float64
	Fields []any
}
