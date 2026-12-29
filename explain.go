// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"context"
	"fmt"
	"slices"

	"github.com/jpg/goardex/internal/expr"
)

// Explanation is a number and the parts that it was made from.
type Explanation struct {
	// Match says whether the document matches, for the whole and for each part
	// of the query. It is always true for a signal.
	Match bool
	Name  string
	Value float64
	Parts []Explanation
}

// Explain says how the search gives this document its score, which is the same to the
// last digit. If the document is not a match, it says which parts of the query are.
func (s *Searcher) Explain(ctx context.Context, r Request, doc Doc) (*Explanation, error) {
	own, d, err := s.scorer.ix.locate(doc)
	if err != nil {
		return nil, err
	}
	defer s.release()
	r = r.refined()
	all, best := s.parts, 0.0
	found := make([]found, len(all))
	if err := begin(ctx, r, all, found); err != nil {
		return nil, err
	}
	for i, s := range all {
		if found[i].matches == nil {
			found[i].matches, err = s.join(nil, r.Filter)
		}
		if err == nil {
			err = s.scoreText(ctx, r.Query, found[i].matches)
		}
		if err != nil {
			return nil, err
		}
		best = max(best, s.ranker.best)
	}
	at := slices.IndexFunc(all, func(s *Searcher) bool { return s.scorer.ix == own })
	s, rank := all[at], found[at].rank
	s.ranker.best = best
	match := found[at].matches.Contains(d)
	text, _ := s.explainQuery(r.Query, 0, d, 1)
	if !match {
		return &Explanation{Name: "not a match", Parts: []Explanation{text}}, nil
	}
	if rank == nil {
		return &text, ctx.Err()
	}
	s.docs[0] = d
	s.gather(s.docs[:1])
	out := s.explainSignal(rank, 0)
	if out.Value-out.Value != 0 {
		return nil, badScore(doc, out.Value)
	}
	if rank.op != expr.Text && r.Query.node != nil {
		out = Explanation{Match: true, Name: "score", Value: out.Value, Parts: []Explanation{out, text}}
	}
	return &out, ctx.Err()
}

// explainQuery also returns the numbers that the search adds up, in its order. In another
// order the last digit can differ.
func (s *Searcher) explainQuery(q Query, at int, doc uint32, weight float64) (e Explanation, added []float64) {
	n := q.node
	if n == nil {
		return Explanation{Match: true, Name: "every document"}, nil
	}
	weight *= n.weight
	st := s.states[at]
	e.Match = st.set != nil && st.set.Contains(doc)
	switch n.op {
	case matchOp, phraseOp:
		e.Name = fmt.Sprintf("%s matches %q", n.field.name, n.text)
		if n.op == phraseOp {
			e.Name = fmt.Sprintf("%s has the phrase %q", n.field.name, n.text)
		}
		for i := st.lo; i < st.hi; i++ {
			l := &s.lists[i]
			count := uint64(l.count)
			if l.set == nil && l.doc != doc || l.set != nil && !l.set.Contains(doc) {
				continue
			}
			if l.set != nil {
				count = l.counts.at(int(l.set.Rank(doc))) + 1
			}
			e.Match = e.Match || st.set == nil
			name := ""
			switch {
			case l.words > 0:
				name = "the phrase"
			case l.inside != "":
				name = fmt.Sprintf("words with %q inside", l.inside)
			case l.like != "" && l.typed != "":
				name = fmt.Sprintf("words beginning like %q", l.typed)
			case l.like != "":
				name = fmt.Sprintf("words like %q", l.like)
			case l.typed != "":
				name = fmt.Sprintf("words beginning %q", l.typed)
			default:
				st.field.words.read(&s.entry, l.number)
				name = fmt.Sprintf("word %q", s.entry.word)
			}
			length := st.field.lengths.at(int(doc))
			f := s.factors(st.field, l, weight)
			part := Explanation{
				Match: true, Name: name, Value: f.score(count, length),
				Parts: []Explanation{
					{Match: true, Name: "weight", Value: weight},
					{Match: true, Name: "times in the search", Value: float64(l.times)},
					{Match: true, Name: "times in the document", Value: float64(count)},
					{Match: true, Name: "words in the document", Value: float64(length)},
					{Match: true, Name: "words in the average document", Value: st.field.average},
				},
			}
			if l.words == 0 {
				part.Parts = append(part.Parts, Explanation{Match: true, Name: "documents with the word", Value: float64(s.counted[l.counted].df)})
			} else {
				s.findTerms(n) // again, for their names
				for i, t := range s.terms {
					name := fmt.Sprintf("documents with %q", t.word)
					part.Parts = append(part.Parts, Explanation{Match: true, Name: name, Value: float64(s.counted[l.counted+i].df)})
				}
			}
			part.Parts = append(part.Parts, Explanation{Match: true, Name: "rarity", Value: s.rarity(l)})
			e.Parts, added = append(e.Parts, part), append(added, part.Value)
		}
	case scoreOp:
		e.Name = "a filter's score"
		if e.Match {
			e.Value = weight * n.score
		}
		return e, []float64{e.Value}
	default:
		e.Name = map[queryOp]string{anyOp: "any of", allOp: "all of", optionalOp: "the first, and the rest if they match"}[n.op]
		child := at + 1
		for _, k := range n.kids {
			part, more := s.explainQuery(k, child, doc, weight)
			if e.Parts = append(e.Parts, part); part.Match {
				added = append(added, more...)
			}
			child = s.states[child].next
		}
	}
	if n.op == anyOp {
		e.Match = slices.ContainsFunc(e.Parts, func(p Explanation) bool { return p.Match })
	}
	if !e.Match {
		return e, nil
	}
	for _, x := range added {
		e.Value += x
	}
	return e, added
}

var signalNames = map[expr.Op]string{
	expr.Sum: "sum", expr.Product: "product", expr.Text: "text", expr.TextOverBest: "text over best",
	expr.Gauss: "Gauss", expr.Exp: "Exp", expr.Linear: "Linear", expr.Similar: "similar", expr.Like: "like",
	expr.Closest: "closest", expr.Lookup: "lookup", expr.Func: "function",
}

// explainSignal explains a signal's value for the document in s.docs[0]. It asks each part
// for its value once, because a Func can be slow, or give another number each time.
func (s *Searcher) explainSignal(p *part, depth int) Explanation {
	e := Explanation{Match: true, Name: signalNames[p.op]}
	if f, ok := p.node.Field.(Field); ok {
		e.Name += " " + f.Name()
	}
	if p.factor != 1 {
		e.Name += fmt.Sprintf(" × %v", p.factor)
	}
	if len(p.kids) == 0 {
		s.ranker.eval(p, depth, s.docs[:1], s.texts[:1], s.scores[:1])
		e.Value = s.scores[0]
		return e
	}
	if p.op == expr.Product {
		e.Value = 1
	}
	for _, k := range p.kids {
		part := s.explainSignal(k, depth+1)
		if e.Parts = append(e.Parts, part); p.op == expr.Product {
			e.Value *= part.Value
		} else {
			e.Value += part.Value
		}
	}
	e.Value *= p.factor
	return e
}
