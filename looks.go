// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"bytes"
	"slices"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/internal/spelling"
)

func init() {
	inside.Looks = func(query any) []inside.Look { return query.(Query).looks(nil) }
}

// alike says which words a term stands for, if it may be unfinished or have mistakes.
type alike struct {
	part          []byte // of the words that it can be inside, if it can
	prefix        []byte // of the words that it can become, if it is unfinished
	whole, begins *spelling.Word
	typing        bool
	others        [][]byte // more words, in no part of the alphabet
}

func (n *queryNode) alike(t term) alike {
	if n.inside {
		return alike{part: t.word}
	}
	a := alike{prefix: t.word, typing: t.typing != ""}
	c, ending := n.field.analyzer.(analysis.Completer)
	if ending && a.typing {
		var others [][]byte
		a.prefix, others = c.Complete([]byte(t.typing))
		// The word can be finished. And others is the analyser's, perhaps for everybody.
		a.others = append([][]byte{t.word}, others...)
	}
	if n.fuzzy > 0 {
		a.whole, a.begins = spelling.New(t.word, n.fuzzy, false), spelling.New(a.prefix, n.fuzzy, true)
		if ending {
			for _, typed := range append(t.also, t.typed) {
				a.others = append(a.others, corrected(n.field.analyzer, typed)...)
			}
		}
	}
	slices.SortFunc(a.others, bytes.Compare)
	a.others = slices.CompactFunc(a.others, bytes.Equal) // a document counts once for each
	return a
}

// has reports whether a word is like the term, not counting others. shared is how many
// bytes it begins with that the last word asked about begins with too.
func (a *alike) has(word []byte, shared int) bool {
	if a.part != nil {
		return bytes.Contains(word, a.part)
	}
	if a.whole == nil {
		return bytes.HasPrefix(word, a.prefix)
	}
	like := a.whole.Next(word, shared)
	return a.typing && a.begins.Next(word, shared) || like
}

// skip says how far a sorted list of words can go on, after has said no. See
// [spelling.Word.Skip].
func (a *alike) skip() (next []byte, end bool) {
	next, end = a.whole.Skip()
	if a.typing {
		other, over := a.begins.Skip()
		if end || !over && bytes.Compare(other, next) < 0 {
			next, end = other, over
		}
	}
	return next, end
}

// looks adds what q looks for in texts to dst. Filters look for nothing there.
func (q Query) looks(dst []inside.Look) []inside.Look {
	n := q.node
	if n == nil || n.err != nil {
		return dst
	}
	for _, k := range n.kids {
		dst = k.looks(dst)
	}
	if n.op != matchOp && n.op != phraseOp || n.field.analyzer == nil {
		return dst
	}
	var m matcher
	look := inside.Look{Field: n.field.name, Analyzer: n.field.analyzer}
	if n.op == phraseOp {
		near, ok := m.findPhrase(n)
		if !ok {
			return dst
		}
		look.Order, look.Near = m.phrases.words, near
	} else {
		m.findTerms(n)
	}
	for _, t := range m.terms {
		term := inside.Term{Word: string(t.word)}
		if n.op == matchOp && (t.typing != "" || n.inside || n.fuzzy > 0) {
			a, others := n.alike(t), map[string]bool{}
			for _, o := range a.others {
				others[string(o)] = true
			}
			term.Like = func(word []byte) bool { return others[string(word)] || a.has(word, 0) }
		}
		look.Terms = append(look.Terms, term)
	}
	return append(dst, look)
}
