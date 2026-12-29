// SPDX-License-Identifier: Apache-2.0

// Command goengines races Goardex and the legacy library, which is Bleve.
//
//	goengines goardex|legacy build docs.tsv index
//	goengines goardex|legacy serve index queries.tsv
//
// A server reads the name of a test on each line, and answers every search of
// it in turn: nanoseconds, total and best documents. "one" before a name
// answers the first search only.
package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// The latest edit in the data is before origin.
const (
	origin = 1797811200000
	recent = origin - 90*86400000
	year   = 365 * 24 * time.Hour
)

type search struct {
	words    string
	category string
}

type hit struct {
	doc   uint32
	score float64
}

type engine interface {
	// search answers one search. hits are valid until the next.
	search(test string, s search) (total int, hits []hit)
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func eachDoc(path string, f func(n int, edited int64, wiki string, cats []string, title, text string)) {
	file, err := os.Open(path)
	must(err)
	defer file.Close()
	r := bufio.NewReaderSize(file, 1<<20)
	for n := 0; ; n++ {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		p := strings.Split(line[:len(line)-1], "\t")
		edited, err := strconv.ParseInt(p[0], 10, 64)
		must(err)
		var cats []string
		if p[2] != "" {
			cats = strings.Split(p[2], "|")
		}
		f(n, edited, p[1], cats, p[3], p[4])
	}
}

func main() {
	name, mode, in, out := os.Args[1], os.Args[2], os.Args[3], os.Args[4]
	if mode == "build" {
		start := time.Now()
		switch name {
		case "goardex":
			buildGoardex(in, out)
		case "legacy":
			buildLegacy(in, out)
		}
		fmt.Printf("built in %.1f s\n", time.Since(start).Seconds())
		return
	}
	var e engine
	if name == "goardex" {
		e = openGoardex(in)
	} else {
		e = openLegacy(in)
	}
	var searches []search
	raw, err := os.ReadFile(out)
	must(err)
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		w, c, _ := strings.Cut(line, "\t")
		searches = append(searches, search{w, c})
	}
	w := bufio.NewWriterSize(os.Stdout, 1<<20)
	for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
		test, one := strings.CutPrefix(sc.Text(), "one ")
		todo := searches
		if one {
			todo = searches[:1]
		}
		for _, s := range todo {
			start := time.Now()
			total, hits := e.search(test, s)
			fmt.Fprintf(w, "%d\t%d\t", time.Since(start).Nanoseconds(), total)
			for _, h := range hits {
				fmt.Fprintf(w, "%d:%.4f ", h.doc, h.score)
			}
			w.WriteByte('\n')
		}
		w.WriteString("END\n")
		w.Flush()
	}
}
