// SPDX-License-Identifier: Apache-2.0

// Command prepare makes the wishes and items of the race:
//
//	prepare docs.tsv directory
//
// docs.tsv has the articles, as the prepare command of Goardex's race writes them: the
// time of the last edit, the wiki, the categories with | between them, the title and the
// text, with tabs between.
package main

import (
	"bufio"
	"encoding/json"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jpg/goardex/goarbell/internal/compare/race/data"
)

const (
	most  = 1_000_000
	items = 400
)

func main() {
	log.SetFlags(0)
	people(os.Args[2])
	articles(os.Args[1], os.Args[2])
}

type file struct {
	f *os.File
	w *bufio.Writer
	*json.Encoder
}

func create(dir, name string) file {
	f, err := os.Create(filepath.Join(dir, name))
	check(err)
	w := bufio.NewWriterSize(f, 1<<20)
	return file{f, w, json.NewEncoder(w)}
}

func (f file) add(v any) { check(f.Encode(v)) }

func (f file) close() {
	check(f.w.Flush())
	check(f.f.Close())
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// wishes writes the first 70,000 wishes to a file of their own too.
type wishes struct {
	n           int
	small, full file
}

func createWishes(dir, test string) *wishes {
	return &wishes{0, create(dir, test+"-70k.wishes"), create(dir, test+"-1m.wishes")}
}

func (w *wishes) add(v data.Wish) {
	if w.n++; w.n <= 70_000 {
		w.small.add(v)
	}
	w.full.add(v)
}

func (w *wishes) close() {
	w.small.close()
	w.full.close()
}

// pick favours the first of n values.
func pick(r *rand.Rand, prefix string, n int) string {
	u := r.Float64()
	return prefix + strconv.Itoa(int(u*u*u*float64(n)))
}

func some(r *rand.Rand, chance float64, prefix string, n int) []string {
	if r.Float64() >= chance {
		return nil
	}
	var out []string
	for range 1 + r.IntN(3) {
		if v := pick(r, prefix, n); !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func people(dir string) {
	r := rand.New(rand.NewPCG(2026, 12))
	choices, pay := createWishes(dir, "choices"), createWishes(dir, "pay")
	for range most {
		w := data.Wish{
			City:       some(r, .9, "city", 1000),
			Brand:      some(r, .4, "brand", 300),
			Contract:   some(r, .3, "contract", 6),
			Seniority:  some(r, .3, "seniority", 6),
			Department: some(r, .3, "department", 20),
		}
		if r.Float64() < .1 {
			if v := pick(r, "brand", 300); !slices.Contains(w.Brand, v) {
				w.NotBrand = []string{v}
			}
		}
		choices.add(w)
		if r.Float64() < .5 {
			w.Pay = int64(30_000 + 1000*r.IntN(100))
		}
		pay.add(w)
	}
	choices.close()
	pay.close()

	jobs := create(dir, "jobs.items")
	for range items {
		v := data.Item{
			City:       pick(r, "city", 1000),
			Brand:      pick(r, "brand", 300),
			Contract:   pick(r, "contract", 6),
			Seniority:  pick(r, "seniority", 6),
			Department: pick(r, "department", 20),
		}
		if r.Float64() < .8 {
			v.Pay = int64(30_000 + r.IntN(100_000))
		}
		jobs.add(v)
	}
	jobs.close()
}

// articles takes the first of docs.tsv, which are in a random order, as items, and the
// next ones for the wishes.
func articles(docs, dir string) {
	f, err := os.Open(docs)
	check(err)
	defer f.Close()
	r := rand.New(rand.NewPCG(2026, 13))
	out, words := create(dir, "articles.items"), createWishes(dir, "words")
	in := bufio.NewScanner(f)
	in.Buffer(nil, 1<<28)
	for n := 0; words.n < most && in.Scan(); n++ {
		part := strings.Split(in.Text(), "\t")
		var categories []string
		if part[2] != "" {
			categories = strings.Split(part[2], "|")
		}
		if n < items {
			out.add(data.Item{Category: categories, Text: strings.TrimSpace(part[3] + " " + part[4])})
			continue
		}
		title := strings.Fields(part[3])
		slices.Sort(title)
		title = slices.Compact(title)
		if len(title) == 0 {
			continue
		}
		r.Shuffle(len(title), func(i, j int) { title[i], title[j] = title[j], title[i] })
		w := data.Wish{Words: title[:min(len(title), 1+r.IntN(3))]}
		if len(categories) > 0 && r.IntN(2) == 0 {
			w.Category = []string{categories[r.IntN(len(categories))]}
		}
		words.add(w)
	}
	check(in.Err())
	if words.n < most {
		log.Fatalf("only %d wishes from the articles", words.n)
	}
	out.close()
	words.close()
}
