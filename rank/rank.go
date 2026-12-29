// SPDX-License-Identifier: Apache-2.0

// Package rank has the signals that decide the order of a search's results.
// Each is a number for every document. [Sum] and [Product] combine them.
package rank

import (
	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/expr"
	"github.com/jpg/goardex/internal/inside"
)

// Signal is a number for each document.
type Signal = goardex.Signal

func signal(n expr.Node) Signal { return inside.Signal(n).(Signal) }

func combine(op expr.Op, parts []Signal) Signal {
	n := expr.Node{Op: op, Factor: 1}
	for _, p := range parts {
		n.Parts = append(n.Parts, inside.Node(p))
	}
	return signal(n)
}

// Sum adds signals, in the order written. The sum of nothing is 0.
func Sum(signals ...Signal) Signal { return combine(expr.Sum, signals) }

// Product multiplies signals, in the order written. The product of nothing
// is 1.
func Product(signals ...Signal) Signal { return combine(expr.Product, signals) }

// Text is the query's score.
func Text() Signal { return signal(expr.Node{Op: expr.Text, Factor: 1}) }

// TextOverBest is the query's score divided by the best that any match has, or
// by floor if that is larger. It is 0 if both are.
func TextOverBest(floor float64) Signal {
	return signal(expr.Node{Op: expr.TextOverBest, Factor: 1, Floor: floor})
}

// Decay is a signal that is 1 at an origin and falls with the distance from
// it, on both sides. S is the type of a distance, which is in metres from a place.
// The origin of a time is kept to the millisecond, as the index keeps times. Of a
// document with several places, the nearest counts.
type Decay[S any] struct {
	_ [0]*S // so that Go cannot convert one kind of Decay into another
	sealed
}

// sealed keeps the Signal in a Decay out of sight.
type sealed = Signal

func decay[T, S any](op expr.Op, f goardex.DecayField[T, S], origin T, scale S) Decay[S] {
	var zero S
	return Decay[S]{sealed: signal(expr.Node{Op: op, Factor: 1, Field: f, Origin: origin, Scale: scale, Offset: zero, To: 0.5})}
}

func (d Decay[S]) with(change func(*expr.Node)) Decay[S] {
	n := inside.Node(d.sealed)
	change(&n)
	return Decay[S]{sealed: signal(n)}
}

// Weight returns the signal multiplied by w, as that of any [Signal] does. Set the
// other options first: what it returns has only a weight.
func (d Decay[S]) Weight(w float64) Signal {
	if d.sealed == nil {
		return d // which a search refuses
	}
	return d.sealed.Weight(w)
}

// Gauss falls slowly, then fast, then slowly again.
func Gauss[T, S any](f goardex.DecayField[T, S], origin T, scale S) Decay[S] {
	return decay(expr.Gauss, f, origin, scale)
}

// Exp halves again at every scale.
func Exp[T, S any](f goardex.DecayField[T, S], origin T, scale S) Decay[S] {
	return decay(expr.Exp, f, origin, scale)
}

// Linear falls in a straight line, to 0.
func Linear[T, S any](f goardex.DecayField[T, S], origin T, scale S) Decay[S] {
	return decay(expr.Linear, f, origin, scale)
}

// To sets the value at a distance of one scale. It is 0.5 unless set.
func (d Decay[S]) To(value float64) Decay[S] {
	return d.with(func(n *expr.Node) { n.To = value })
}

// Offset sets how far from the origin the value stays 1.
func (d Decay[S]) Offset(distance S) Decay[S] {
	return d.with(func(n *expr.Node) { n.Offset = distance })
}

// OneSided makes the value 1 for everything after the origin. Places have no such
// side, and a search returns an error.
func (d Decay[S]) OneSided() Decay[S] {
	return d.with(func(n *expr.Node) { n.OneSided = true })
}

// Missing sets the value of a document without the field. It is 0 unless set.
func (d Decay[S]) Missing(value float64) Decay[S] {
	return d.with(func(n *expr.Node) { n.Missing = value })
}

// Similar is the cosine similarity of each document's vector to v, from -1
// to 1, or 0 for a document without one. To find only documents with a vector, filter by
// f.Has(). v must not change while the signal is in use.
func Similar(f goardex.VectorField, v []float32) Signal {
	return signal(expr.Node{Op: expr.Similar, Factor: 1, Field: f, Vector: v})
}

// Like is [Similar] with the vector of a document. If it has none, the search
// returns goardex.ErrNoVector.
func Like(f goardex.VectorField, doc goardex.Doc) Signal {
	return signal(expr.Node{Op: expr.Like, Factor: 1, Field: f, Doc: uint32(doc)})
}

// Closest is the value of the first level at which a document agrees with doc,
// or 0 if there is none.
func Closest(doc goardex.Doc, levels ...Agreement) Signal {
	n := expr.Node{Op: expr.Closest, Factor: 1, Doc: uint32(doc)}
	for _, l := range levels {
		n.Levels = append(n.Levels, l.level)
	}
	return signal(n)
}

// Agreement is a value for documents that agree on some fields.
type Agreement struct{ level expr.Level }

// Level says that documents agree if all of these fields are present and equal
// in both.
func Level(value float64, fields ...goardex.KeywordField) Agreement {
	l := expr.Level{Value: value}
	for _, f := range fields {
		l.Fields = append(l.Fields, f)
	}
	return Agreement{l}
}

// Lookup is the number that values has for the document's value in f, or
// otherwise if it has none, or the document has no value. values must not change
// while the signal is in use.
func Lookup[K comparable](f goardex.LookupField[K], values map[K]float64, otherwise float64) Signal {
	return signal(expr.Node{Op: expr.Lookup, Factor: 1, Field: f, Values: values, Otherwise: otherwise})
}

// Match is what [Func] is told about a document.
type Match struct {
	Doc goardex.Doc
	// Text is the query's score, and Best the best that any match has.
	Text, Best float64
}

// Func is whatever f returns. Goardex calls it once for every match, on the
// goroutine that searches.
func Func(f func(Match) float64) Signal {
	if f == nil {
		return signal(expr.Node{Op: expr.Func, Factor: 1})
	}
	return signal(expr.Node{Op: expr.Func, Factor: 1, Func: func(doc uint32, text, best float64) float64 {
		return f(Match{goardex.Doc(doc), text, best})
	}})
}
