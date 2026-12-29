// SPDX-License-Identifier: Apache-2.0

package analysis_test

import (
	"bytes"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/german"
	"github.com/jpg/goardex/analysis/italian"
	"github.com/jpg/goardex/analysis/plain"
	"github.com/jpg/goardex/analysis/spanish"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/analysis/whitespace"
)

// The files in testdata/1.0 have what each analyser gives in 1.0, with where each word is,
// and what someone may be typing. None of it changes once 1.0 is out, with any version of Go
// and on any processor. Until then, go test -run TestSaved -save ./analysis makes them again.
var save = flag.Bool("save", false, "write the files in testdata/1.0 again")

func all() []analysis.Analyzer {
	return append([]analysis.Analyzer{plain.Analyzer, whitespace.Analyzer, standard.Analyzer, english.Analyzer, french.Analyzer,
		german.Analyzer, italian.Analyzer, spanish.Analyzer}, bySnowball...)
}

func TestSaved(t *testing.T) {
	data, err := os.ReadFile("testdata/texts.txt")
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string][]string{} // for all with the name "", or for one
	language := ""
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSuffix(line, "\n")
		if name, ok := strings.CutPrefix(line, "# "); ok && !strings.Contains(name, " ") {
			language = name
		} else if !ok && line != "" {
			text, err := strconv.Unquote(`"` + strings.ReplaceAll(line, `"`, `\"`) + `"`)
			if err != nil {
				t.Fatal(line, err)
			}
			texts[language] = append(texts[language], text)
		}
	}
	for _, a := range all() {
		t.Run(a.Name(), func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			fmt.Fprintf(&out, "%s %d\n", a.Name(), a.Version())
			for _, text := range slices.Concat(texts[""], texts[a.Name()]) {
				in := []byte(text)
				fmt.Fprintf(&out, "\n%+q\n", text)
				for _, w := range a.Analyze(nil, in) {
					fmt.Fprintf(&out, "%d:%d #%d %s", w.Start, w.End, w.Position, w.Word)
					typed(t, &out, a, in[w.Start:w.End], w.Word)
					fmt.Fprintln(&out)
				}
				if string(in) != text {
					t.Fatalf("%q was changed", text)
				}
			}
			every := sha256.New()
			last := rune(0x3000)
			if a == standard.Analyzer {
				last = unicode.MaxRune
			}
			for r := range last {
				if !utf8.ValidRune(r) {
					continue
				}
				c := string(r)
				for _, w := range a.Analyze(nil, []byte("Re"+c+"lojes "+c+" 1"+c+"2")) {
					fmt.Fprintf(every, "%x %d:%d #%d\n", w.Word, w.Start, w.End, w.Position)
				}
			}
			fmt.Fprintf(&out, "\nevery character below %U: %x\n", last, every.Sum(nil))

			path := filepath.Join("testdata/1.0", a.Name()+".txt")
			if *save {
				if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out.Bytes(), want) {
				got, want := strings.Split(out.String(), "\n"), strings.Split(string(want), "\n")
				for i := range min(len(got), len(want)) {
					if got[i] != want[i] {
						t.Fatalf("line %d is now\n%s, and was\n%s", i+1, got[i], want[i])
					}
				}
				t.Fatalf("%d lines, and there were %d", len(got), len(want))
			}
		})
	}
}

// typed adds what a word can become once its first three letters are typed, and then all of
// it. Whoever has typed all of a word has to find it.
func typed(t *testing.T, out *bytes.Buffer, a analysis.Analyzer, text, word []byte) {
	c, ok := a.(analysis.Completer)
	if !ok {
		return
	}
	first := text
	if letters := []rune(string(text)); len(letters) > 3 {
		first = []byte(string(letters[:3]))
	}
	for _, part := range [][]byte{first, text} {
		prefix, others := c.Complete(part)
		fmt.Fprintf(out, " | %s* %s", prefix, bytes.Join(others, []byte(" ")))
		if len(part) == len(text) && !bytes.HasPrefix(word, prefix) && !slices.ContainsFunc(others, func(o []byte) bool { return bytes.Equal(o, word) }) {
			t.Errorf("%s does not become %s", text, word)
		}
	}
}
