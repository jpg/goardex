// SPDX-License-Identifier: Apache-2.0

//go:build ignore

// This program writes the tables of package segment and the lists of stopwords,
// from Bleve and from two files of Unicode 17.0.0, WordBreakProperty.txt and Scripts.txt. They
// are at https://www.unicode.org/Public/17.0.0/ucd, the first in the folder auxiliary. Put them
// in a folder, and run this one here with go run generate.go and the name of that folder.
package main

import (
	"bytes"
	"fmt"
	"go/format"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/blevesearch/bleve/v2/analysis"
	"github.com/blevesearch/bleve/v2/analysis/lang/de"
	"github.com/blevesearch/bleve/v2/analysis/lang/en"
	"github.com/blevesearch/bleve/v2/analysis/lang/es"
	"github.com/blevesearch/bleve/v2/analysis/lang/fr"
	"github.com/blevesearch/bleve/v2/analysis/lang/it"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 {
		log.Fatal("say which folder has WordBreakProperty.txt and Scripts.txt")
	}
	props := append(readProperties(filepath.Join(os.Args[1], "WordBreakProperty.txt"), "Double_Quote", "Single_Quote", "Hebrew_Letter",
		"CR", "LF", "Newline", "Extend", "Format", "Katakana", "ALetter", "MidLetter", "MidNum", "MidNumLet", "Numeric", "ExtendNumLet",
		"Regional_Indicator"), readProperties(filepath.Join(os.Args[1], "Scripts.txt"), "Hangul", "Han", "Hiragana")...)
	writeTables(props)
	for name, list := range map[string][]byte{
		"standard": en.EnglishStopWords, "english": en.EnglishStopWords, "french": fr.FrenchStopWords, "german": de.GermanStopWords,
		"spanish": es.SpanishStopWords, "italian": it.ItalianStopWords,
	} {
		writeStopwords(name, list)
	}
}

// property is a set of characters.
type property struct {
	name   string
	ranges [][2]rune
}

// readProperties reads a file of the Unicode Character Database.
func readProperties(path string, names ...string) []property {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	if !strings.Contains(string(data[:min(len(data), 200)]), "17.0") {
		log.Fatal(path, " is not of Unicode 17.0.0")
	}
	out := make([]property, len(names))
	for i, name := range names {
		out[i].name = name
	}
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		chars, name, ok := strings.Cut(line, ";")
		if !ok {
			continue
		}
		if name = strings.TrimSpace(name); name == "ZWJ" {
			name = "Extend" // the rules for emoji are not needed, because those are no words
		}
		i := slices.Index(names, name)
		if i < 0 {
			continue
		}
		from, to, ok := strings.Cut(strings.TrimSpace(chars), "..")
		if !ok {
			to = from
		}
		out[i].ranges = append(out[i].ranges, [2]rune{number(from), number(to)})
	}
	return out
}

func number(s string) rune {
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		log.Fatal(err)
	}
	return rune(n)
}

func (p *property) has(r rune) bool {
	return slices.ContainsFunc(p.ranges, func(in [2]rune) bool { return in[0] <= r && r <= in[1] })
}

// A pattern is a machine with one start and one end. Steps without a class
// (-1) need no character.
type machine struct{ steps [][]step }

type step struct{ class, to int }

type pattern func(m *machine, from int) (to int)

func (m *machine) state() int {
	m.steps = append(m.steps, nil)
	return len(m.steps) - 1
}

func (m *machine) step(from, class, to int) { m.steps[from] = append(m.steps[from], step{class, to}) }

func seq(ps ...pattern) pattern {
	return func(m *machine, from int) int {
		for _, p := range ps {
			from = p(m, from)
		}
		return from
	}
}

func or(ps ...pattern) pattern {
	return func(m *machine, from int) int {
		end := m.state()
		for _, p := range ps {
			start := m.state()
			m.step(from, -1, start)
			m.step(p(m, start), -1, end)
		}
		return end
	}
}

func many(p pattern) pattern {
	return func(m *machine, from int) int {
		loop := m.state()
		m.step(from, -1, loop)
		m.step(p(m, loop), -1, loop)
		end := m.state()
		m.step(loop, -1, end)
		return end
	}
}

func some(p pattern) pattern { return seq(p, many(p)) }

const (
	noMatch = iota
	word
	skip
)

func writeTables(props []property) {
	// Give each set of properties that some character has a class.
	names := []string{""}
	classOf := func(r rune) int {
		if r >= 0xd800 && r < 0xe000 {
			return 0
		}
		var has []string
		for _, p := range props {
			if p.has(r) {
				has = append(has, p.name)
			}
		}
		name := strings.Join(has, "+")
		i := slices.Index(names, name)
		if i < 0 {
			i = len(names)
			names = append(names, name)
		}
		return i
	}
	const lowest = 0x250
	var low []byte
	var starts []uint32
	last := -1
	for r := rune(0); r <= utf8.MaxRune; r++ {
		c := classOf(r)
		if r < lowest {
			low = append(low, byte(c))
		}
		if c != last {
			starts = append(starts, uint32(r)<<8|uint32(c))
			last = c
		}
	}

	is := func(wanted ...string) pattern {
		return func(m *machine, from int) int {
			to := m.state()
			for c, name := range names {
				for _, w := range wanted {
					if slices.Contains(strings.Split(name, "+"), w) {
						m.step(from, c, to)
						break
					}
				}
			}
			return to
		}
	}
	// These are the rules of segment_words.rl, with the names it uses.
	rest := many(is("Extend", "Format"))
	ex := func(wanted ...string) pattern { return seq(is(wanted...), rest) }
	numeric, extend, katakana := ex("Numeric"), ex("ExtendNumLet"), ex("Katakana")
	hebrew, letter := ex("Hebrew_Letter"), ex("Hebrew_Letter", "ALetter")
	midLetter := ex("MidLetter", "MidNumLet", "Single_Quote")
	midNumeric := ex("MidNum", "MidNumLet", "Single_Quote")
	extends := many(extend)
	numbers := seq(numeric, many(seq(or(extends, midNumeric), numeric)))
	letters := seq(letter, many(seq(or(extends, midLetter), letter)))
	katakanas := seq(katakana, many(seq(extends, katakana)))
	quoted := seq(hebrew, or(ex("Single_Quote"), seq(ex("Double_Quote"), hebrew)))
	patterns := []struct {
		pattern
		kind int
	}{
		{seq(extends, numbers, extends), word},
		{some(ex("Hangul")), word},
		{some(katakana), word},
		{seq(extends, or(katakanas, some(or(quoted, numbers, letters, extend))),
			many(seq(some(extend), or(katakanas, some(or(quoted, numbers, letters))))), extends), word},
		{ex("Han"), word},
		{ex("Hiragana"), word},
		{some(ex("Regional_Indicator")), skip},
		{seq(is("CR"), is("LF")), skip},
		{some(is("Extend", "Format")), skip},
		// Anything else takes the marks after it.
		{ex("", "Double_Quote", "Single_Quote", "MidNum", "MidNumLet", "MidLetter"), skip},
	}

	var m machine
	start := m.state()
	kinds := map[int]int{} // an end, and the place of its pattern
	for i, p := range patterns {
		from := m.state()
		m.step(start, -1, from)
		kinds[p.pattern(&m, from)] = i
	}

	// Make it deterministic. State 0 is a dead end.
	var sets [][]int
	var table [][]int
	var accepts []int
	index := map[string]int{}
	var add func(set []int) int
	add = func(set []int) int {
		seen := map[int]bool{}
		for len(set) > 0 {
			s := set[len(set)-1]
			set = set[:len(set)-1]
			if seen[s] {
				continue
			}
			seen[s] = true
			for _, t := range m.steps[s] {
				if t.class < 0 {
					set = append(set, t.to)
				}
			}
		}
		for s := range seen {
			set = append(set, s)
		}
		slices.Sort(set)
		key := fmt.Sprint(set)
		if i, ok := index[key]; ok {
			return i
		}
		i := len(sets)
		index[key] = i
		sets = append(sets, set)
		first := len(patterns)
		for _, s := range set {
			if p, ok := kinds[s]; ok {
				first = min(first, p)
			}
		}
		accept := noMatch
		if first < len(patterns) {
			accept = patterns[first].kind
		}
		accepts = append(accepts, accept)
		return i
	}
	add(nil)
	add([]int{start})
	for i := 0; i < len(sets); i++ {
		row := make([]int, len(names))
		for c := range names {
			var to []int
			for _, s := range sets[i] {
				for _, t := range m.steps[s] {
					if t.class == c {
						to = append(to, t.to)
					}
				}
			}
			row[c] = add(to)
		}
		table = append(table, row)
	}

	// Join states that cannot be told apart, until none are left.
	group := slices.Clone(accepts)
	for {
		next, count := make([]int, len(group)), map[string]int{}
		for i := range group {
			key := []int{group[i]}
			for _, to := range table[i] {
				key = append(key, group[to])
			}
			k := fmt.Sprint(key)
			if _, ok := count[k]; !ok {
				count[k] = len(count)
			}
			next[i] = count[k]
		}
		same := len(count) == distinct(group)
		group = next
		if same {
			break
		}
	}
	states := distinct(group)
	small, kind := make([][]int, states), make([]int, states)
	for i, g := range group {
		if small[g] == nil {
			for _, to := range table[i] {
				small[g] = append(small[g], group[to])
			}
			kind[g] = accepts[i]
		}
	}
	if group[0] != 0 {
		log.Fatal("the dead end moved")
	}

	var b bytes.Buffer
	fmt.Fprintf(&b, `// SPDX-License-Identifier: Apache-2.0

// Code generated by internal/compat/generate.go. DO NOT EDIT.

package segment

// The rules are those of github.com/blevesearch/segment v0.9.1, Copyright (c) 2015
// Couchbase, Inc., Apache License 2.0. What each character is comes from the word break
// properties and scripts of Unicode 17.0.0. See NOTICE.

const (
	classes = %d
	start = %d
	lowest = %#x
)

`, len(names), group[1], lowest)
	fmt.Fprintln(&b, "// The classes are:\n//")
	for i, n := range names {
		if n == "" {
			n = "anything else"
		}
		fmt.Fprintf(&b, "//\t%d: %s\n", i, n)
	}
	fmt.Fprintf(&b, "\n// next has a row for each state, with the state after each class. 0 is the end.\nvar next = [...][classes]uint8{\n")
	for _, row := range small {
		fmt.Fprintf(&b, "{")
		for _, to := range row {
			fmt.Fprintf(&b, "%d,", to)
		}
		fmt.Fprintf(&b, "},\n")
	}
	fmt.Fprintf(&b, "}\n\n// kinds says what each state has found.\nvar kinds = [...]uint8{")
	for _, k := range kind {
		fmt.Fprintf(&b, "%d,", k)
	}
	fmt.Fprintf(&b, "}\n\n// low has the classes of the characters below lowest.\nvar low = [lowest]uint8{")
	for i, c := range low {
		if i%32 == 0 {
			fmt.Fprintln(&b)
		}
		fmt.Fprintf(&b, "%d,", c)
	}
	fmt.Fprintf(&b, "\n}\n\n// starts has the first character of every run of one class, times 256, plus the\n// class.\nvar starts = [...]uint32{")
	for i, s := range starts {
		if i%10 == 0 {
			fmt.Fprintln(&b)
		}
		fmt.Fprintf(&b, "%#x,", s)
	}
	fmt.Fprintf(&b, "\n}\n")
	write("../../analysis/internal/segment/tables.go", b.Bytes())
}

func distinct(group []int) int {
	g := slices.Clone(group)
	slices.Sort(g)
	return len(slices.Compact(g))
}

func writeStopwords(name string, list []byte) {
	m := analysis.NewTokenMap()
	if err := m.LoadBytes(list); err != nil {
		log.Fatal(err)
	}
	var all []string
	for w := range m {
		all = append(all, w)
	}
	slices.Sort(all)
	var b bytes.Buffer
	fmt.Fprintf(&b, `// SPDX-License-Identifier: Apache-2.0

// Code generated by internal/compat/generate.go. DO NOT EDIT.

package %s

import "github.com/jpg/goardex/analysis/internal/words"

// The list is that of Bleve 2.6.1, which has it from Lucene and Snowball. See
// NOTICE.
var stopwords = words.Set(`, name)
	line := 100
	for _, w := range all {
		q := strconv.Quote(w) + ", "
		if line += len(q); line > 90 {
			fmt.Fprintf(&b, "\n\t")
			line = len(q)
		}
		b.WriteString(q)
	}
	b.WriteString("\n)\n")
	write("../../analysis/"+name+"/stopwords.go", b.Bytes())
}

func write(path string, src []byte) {
	out, err := format.Source(src)
	if err != nil {
		log.Fatal(path, ": ", err)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		log.Fatal(err)
	}
}
