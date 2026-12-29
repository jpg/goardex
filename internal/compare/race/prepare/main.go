// SPDX-License-Identifier: Apache-2.0

// Command prepare turns Wikipedia's search dumps into the race's documents and
// queries. Usage: prepare queries.txt out-directory dump.json.bz2...
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

type article struct {
	Title     string   `json:"title"`
	Text      string   `json:"text"`
	Category  []string `json:"category"`
	Timestamp string   `json:"timestamp"`
	Wiki      string   `json:"wiki"`
	PageID    int64    `json:"page_id"`
	Namespace int      `json:"namespace"`
}

type doc struct {
	order uint64
	line  string
	cats  []string
}

func words(s string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	}) {
		if len(w) > 255 {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(w)
	}
	return b.String()
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func read(path string) (docs []doc) {
	cmd := exec.Command("bzip2", "-dc", path)
	out, err := cmd.StdoutPipe()
	must(err)
	must(cmd.Start())
	r := bufio.NewReaderSize(out, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && !strings.HasPrefix(string(line[:min(len(line), 10)]), `{"index"`) {
			var a article
			must(json.Unmarshal(line, &a))
			if a.Namespace == 0 && a.Title != "" {
				t, err := time.Parse(time.RFC3339, a.Timestamp)
				must(err)
				wiki := strings.TrimSuffix(a.Wiki, "wiki")
				h := fnv.New64a()
				fmt.Fprintf(h, "%s/%d", wiki, a.PageID)
				var cats []string
				for _, c := range a.Category {
					c = strings.ReplaceAll(words(c), " ", "_")
					if c != "" && !slices.Contains(cats, c) {
						cats = append(cats, c)
					}
				}
				docs = append(docs, doc{h.Sum64(), fmt.Sprintf("%d\t%s\t%s\t%s\t%s\n",
					t.UnixMilli(), wiki, strings.Join(cats, "|"), words(a.Title), words(a.Text)), cats})
			}
		}
		if err != nil {
			break
		}
	}
	must(cmd.Wait())
	return docs
}

func main() {
	parts := make([][]doc, len(os.Args)-3)
	var wg sync.WaitGroup
	for i, path := range os.Args[3:] {
		wg.Add(1)
		go func() { defer wg.Done(); parts[i] = read(path) }()
	}
	wg.Wait()
	docs := slices.Concat(parts...)
	slices.SortFunc(docs, func(a, b doc) int {
		if a.order != b.order {
			if a.order < b.order {
				return -1
			}
			return 1
		}
		return strings.Compare(a.line, b.line)
	})
	f, err := os.Create(filepath.Join(os.Args[2], "docs.tsv"))
	must(err)
	w := bufio.NewWriterSize(f, 1<<20)
	count := map[string]int{}
	for _, d := range docs {
		_, err := w.WriteString(d.line)
		must(err)
		for _, c := range d.cats {
			count[c]++
		}
	}
	must(w.Flush())
	must(f.Close())

	var cats []string
	for c, n := range count {
		if n*1000 >= len(docs) && n*50 <= len(docs) {
			cats = append(cats, c)
		}
	}
	slices.Sort(cats)
	rnd := rand.New(rand.NewSource(1))
	raw, err := os.ReadFile(os.Args[1])
	must(err)
	seen := map[string]bool{}
	q, err := os.Create(filepath.Join(os.Args[2], "queries.tsv"))
	must(err)
	n := 0
	for _, line := range strings.Split(string(raw), "\n") {
		var j struct{ Query string }
		if json.Unmarshal([]byte(line), &j) != nil {
			continue
		}
		var ws []string
		for _, w := range strings.Fields(words(j.Query)) {
			if !slices.Contains(ws, w) {
				ws = append(ws, w)
			}
		}
		text := strings.Join(ws, " ")
		if len(ws) < 2 || seen[text] {
			continue
		}
		seen[text] = true
		n++
		fmt.Fprintf(q, "%s\t%s\n", text, cats[rnd.Intn(len(cats))])
	}
	must(q.Close())
	fmt.Printf("%d articles, %d queries, %d categories to filter by\n", len(docs), n, len(cats))
}
