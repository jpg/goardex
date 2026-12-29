// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"os"
	"syscall"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/rank"
	"github.com/jpg/goaring"
)

var (
	title    = goardex.Text("title", whitespace.Analyzer)
	text     = goardex.Text("text", whitespace.Analyzer)
	category = goardex.Keyword("category")
	wiki     = goardex.Keyword("wiki")
	edited   = goardex.Time("edited")
)

func buildGoardex(docs, out string) {
	b, err := goardex.NewBuilder(title, text, category, wiki, edited)
	must(err)
	eachDoc(docs, func(_ int, at int64, w string, cats []string, ti, te string) {
		must(b.Add(title.Value(ti), text.Value(te), category.Value(cats...), wiki.Value(w), edited.Value(time.UnixMilli(at))))
	})
	f, err := os.Create(out)
	must(err)
	w := bufio.NewWriterSize(f, 1<<20)
	_, err = b.WriteTo(w)
	must(err)
	must(w.Flush())
	must(f.Close())
}

type goardexEngine struct {
	s       *goardex.Searcher
	set     goaring.Bitmap
	numbers []uint32
	hits    []hit
}

func openGoardex(path string) engine {
	// Mapped, as Tantivy and Lucene do, so that only the parts a search reads take memory.
	f, err := os.Open(path)
	must(err)
	st, err := f.Stat()
	must(err)
	data, err := syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ, syscall.MAP_SHARED)
	must(err)
	ix, err := goardex.Open(data)
	must(err)
	must(ix.Check(title, text, category, wiki, edited))
	return &goardexEngine{s: ix.NewSearcher()}
}

func (e *goardexEngine) search(test string, s search) (int, []hit) {
	ctx := context.Background()
	r := goardex.Request{Limit: 10}
	switch test {
	case "newest":
		r.Filter = goardex.And(wiki.In("en"), goardex.Not(category.In(s.category)))
		r.Sort = []goardex.Order{edited.Descending()}
	case "all10total":
		r.Query = goardex.Any(title.MatchAll(s.words).Weight(3), text.MatchAll(s.words))
	default:
		r.Query = goardex.Any(title.Match(s.words).Weight(3), text.Match(s.words))
	}
	switch test {
	case "wide":
		r.Filter = wiki.In("en")
	case "narrow", "filtered":
		r.Filter = category.In(s.category)
	case "recent":
		r.Filter = edited.From(time.UnixMilli(recent))
	case "any10":
		r.NoTotal = true
	case "decay":
		r.Rank = rank.Product(rank.Text(), rank.Exp(edited, time.UnixMilli(origin), year))
	}
	switch test {
	case "count":
		n, err := e.s.Count(ctx, r.Query, r.Filter)
		must(err)
		return n, nil
	case "matches", "filtered":
		set, err := e.s.Matches(ctx, &e.set, r.Query, r.Filter)
		must(err)
		n := int(set.Count())
		if cap(e.numbers) < n {
			e.numbers = make([]uint32, n)
		}
		c := set.Cursor()
		c.Fill(e.numbers[:n])
		return n, sum(e.numbers[:n])
	}
	res, err := e.s.Search(ctx, r)
	must(err)
	e.hits = e.hits[:0]
	for _, h := range res.Hits {
		e.hits = append(e.hits, hit{uint32(h.Doc), h.Score})
	}
	return res.Total, e.hits
}

// sum stands for a list of numbers when answers are compared.
func sum(numbers []uint32) []hit {
	x := uint32(0)
	for _, n := range numbers {
		x += n
	}
	return []hit{{x, 0}}
}
