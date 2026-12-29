// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/binary"
	"math"

	"github.com/blevesearch/bleve/v2"
	_ "github.com/blevesearch/bleve/v2/analysis/analyzer/custom"
	_ "github.com/blevesearch/bleve/v2/analysis/analyzer/keyword"
	_ "github.com/blevesearch/bleve/v2/analysis/tokenizer/whitespace"
	"github.com/blevesearch/bleve/v2/mapping"
	bsearch "github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/query"
)

func buildLegacy(docs, out string) {
	m := bleve.NewIndexMapping()
	m.ScoringModel = "bm25"
	must(m.AddCustomAnalyzer("words", map[string]any{"type": "custom", "tokenizer": "whitespace"}))
	d := bleve.NewDocumentStaticMapping()
	field := func(name string, f *mapping.FieldMapping, analyzer string, docValues bool) {
		f.Analyzer, f.Store, f.IncludeInAll, f.IncludeTermVectors, f.DocValues = analyzer, false, false, false, docValues
		d.AddFieldMappingsAt(name, f)
	}
	field("title", bleve.NewTextFieldMapping(), "words", false)
	field("text", bleve.NewTextFieldMapping(), "words", false)
	field("category", bleve.NewKeywordFieldMapping(), "keyword", false)
	field("wiki", bleve.NewKeywordFieldMapping(), "keyword", false)
	field("edited", bleve.NewNumericFieldMapping(), "", true)
	m.DefaultMapping = d
	b, err := bleve.NewBuilder(out, m, map[string]any{"batchSize": 10000})
	must(err)
	eachDoc(docs, func(n int, at int64, w string, cats []string, ti, te string) {
		must(b.Index(string(binary.BigEndian.AppendUint32(nil, uint32(n))), map[string]any{
			"title": ti, "text": te, "category": cats, "wiki": w, "edited": float64(at),
		}))
	})
	must(b.Close())
}

type legacyEngine struct {
	ix   bleve.Index
	n    int
	hits []hit
}

func openLegacy(path string) engine {
	ix, err := bleve.Open(path)
	must(err)
	n, err := ix.DocCount()
	must(err)
	return &legacyEngine{ix: ix, n: int(n)}
}

func term(field, value string) query.Query {
	q := bleve.NewTermQuery(value)
	q.SetField(field)
	return q
}

func (e *legacyEngine) search(test string, s search) (int, []hit) {
	var q query.Query
	if test == "newest" {
		b := bleve.NewBooleanQuery()
		b.AddMust(bleve.NewMatchAllQuery())
		b.AddFilter(term("wiki", "en"))
		b.AddMustNot(term("category", s.category))
		q = b
	} else {
		ti, te := bleve.NewMatchQuery(s.words), bleve.NewMatchQuery(s.words)
		ti.SetField("title")
		ti.SetBoost(3)
		te.SetField("text")
		if test == "all10total" {
			ti.SetOperator(query.MatchQueryOperatorAnd)
			te.SetOperator(query.MatchQueryOperatorAnd)
		}
		q = bleve.NewDisjunctionQuery(ti, te)
	}
	filter := func(f query.Query) {
		b := bleve.NewBooleanQuery()
		b.AddMust(q)
		b.AddFilter(f)
		q = b
	}
	switch test {
	case "wide":
		filter(term("wiki", "en"))
	case "narrow", "filtered":
		filter(term("category", s.category))
	case "recent":
		from := float64(recent)
		f := bleve.NewNumericRangeQuery(&from, nil)
		f.SetField("edited")
		filter(f)
	case "decay":
		q = query.NewCustomScoreQueryWithScorer(q, func(_ context.Context, d *bsearch.DocumentMatch) (float64, error) {
			at, _ := d.Fields["edited"].(float64)
			return d.Score * math.Exp(-math.Ln2*math.Abs(origin-at)/float64(year.Milliseconds())), nil
		}, []string{"edited"}, nil)
	}
	r := bleve.NewSearchRequestOptions(q, 10, 0, false)
	switch test {
	case "newest":
		r.SortBy([]string{"-edited"})
	case "count":
		r.Size, r.Score = 0, "none"
	case "matches", "filtered":
		r.Size, r.Score = e.n, "none"
	}
	res, err := e.ix.Search(r)
	must(err)
	e.hits = e.hits[:0]
	if test == "matches" || test == "filtered" {
		x := uint32(0)
		for _, h := range res.Hits {
			x += binary.BigEndian.Uint32([]byte(h.ID))
		}
		return int(res.Total), append(e.hits, hit{x, 0})
	}
	for _, h := range res.Hits {
		e.hits = append(e.hits, hit{binary.BigEndian.Uint32([]byte(h.ID)), h.Score})
	}
	return int(res.Total), e.hits
}
