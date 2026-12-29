// SPDX-License-Identifier: Apache-2.0

package whitespace

import (
	"math/rand/v2"
	"reflect"
	"testing"
	"unicode/utf8"

	"github.com/jpg/goardex/analysis"
)

// simple does what Analyze does, a letter at a time.
func simple(text []byte) (words []analysis.Token) {
	start := -1
	for i := 0; i <= len(text); {
		r, size := ' ', 1
		if i < len(text) {
			r, size = utf8.DecodeRune(text[i:])
		}
		if !isSpace(r) && start < 0 {
			start = i
		} else if isSpace(r) && start >= 0 {
			words = append(words, analysis.Token{Word: text[start:i], Start: start, End: i, Position: len(words)})
			start = -1
		}
		i += size
	}
	return words
}

func check(t *testing.T, text []byte) {
	if got, want := (analyzer{}).Analyze(nil, text), simple(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("%q:\n%v, want\n%v", text, got, want)
	}
}

// TestPlaces has each letter that matters at each place of the 64 bytes.
func TestPlaces(t *testing.T) {
	letters := []string{"\xc2", "\xe1\x9a", "\xe2\x80", "\xe3", "\xff", "a\u2003", "\u2003a", "a\u2003a"}
	for r := range rune(0x3100) {
		if r < 0x100 || isSpace(r) || isSpace(r-1) || isSpace(r+1) {
			letters = append(letters, string(r))
		}
	}
	for _, letter := range letters {
		for before := range 130 {
			for _, fill := range []string{"a", " "} {
				text := make([]byte, 0, 200)
				for range before {
					text = append(text, fill...)
				}
				text = append(text, letter...)
				check(t, text)
				check(t, append(text, "b c"...))
			}
		}
	}
}

func FuzzAnalyze(f *testing.F) {
	r := rand.New(rand.NewPCG(1, 1))
	pieces := []string{" ", "a", "word", "é", "\u00a0", "\u2003", "\u3000", "\u1680", "\t", "\r\n", "\xe2", "\x80", "\xc2", "’", "日本"}
	for range 300 {
		var text []byte
		for range r.IntN(200) {
			text = append(text, pieces[r.IntN(len(pieces))]...)
		}
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text []byte) { check(t, text) })
}
