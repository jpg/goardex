// SPDX-License-Identifier: Apache-2.0

package spelling

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestLike(t *testing.T) {
	for _, c := range []struct {
		word, other  string
		whole, begin bool
	}{
		{"kuberentes", "kubernetes", true, true}, // two neighbours changed places
		{"kubernets", "kubernetes", true, true},
		{"kubernettes", "kubernetes", true, true},
		{"cubernetes", "kubernetes", true, true},
		{"kbuernets", "kubernetes", true, true},
		{"cubernets", "kubernetis", true, true},
		{"kuberen", "kubernetes", false, true},
		{"dte", "date", false, false}, // too short
		{"date", "rate", true, true},
		{"date", "rates", false, true},
		{"horlogère", "horlogerè", true, true},
		{"été", "ete", false, false},
		{"étés", "étes", true, true},
		{"word", "", false, false},
		{"", "word", false, true},
		{"", "", true, true},
		{"wordword", "\xff\xffwordword", true, true},
	} {
		if got := New([]byte(c.word), 2, false).Like([]byte(c.other)); got != c.whole {
			t.Errorf("%q, %q: %v", c.word, c.other, got)
		}
		if got := New([]byte(c.word), 2, true).Like([]byte(c.other)); got != c.begin {
			t.Errorf("%q, %q, the beginning: %v", c.word, c.other, got)
		}
	}
}

func TestCorrections(t *testing.T) {
	seen := map[string]bool{}
	Corrections([]byte("été"), func(w []byte) { seen[string(w)] = true })
	for _, want := range []string{"tété", "zété", "étéa", "éxté", "ité", "éte", "té", "éé", "ét", "téé", "éét", "éts"} {
		if !seen[want] {
			t.Errorf("no %q", want)
		}
	}
	// 26 in 4 places, 26 instead of each of 3, 3 without one, 2 swaps; "étté" comes twice
	if len(seen) != 26*4+26*3+3+2-1 {
		t.Errorf("%d corrections", len(seen))
	}
}

// mistakes counts them the plain way, with a number for each two beginnings. It returns those
// between the word and each beginning of the other.
func mistakes(word, other []rune) (counts []int) {
	rows := [][]int{make([]int, len(word)+1)}
	for j := range rows[0] {
		rows[0][j] = j
	}
	for i := 1; i <= len(other); i++ {
		row := []int{i}
		for j := 1; j <= len(word); j++ {
			n := 1 + min(rows[i-1][j], row[j-1], rows[i-1][j-1])
			if word[j-1] == other[i-1] {
				n = min(n, rows[i-1][j-1])
			}
			if i > 1 && j > 1 && word[j-1] == other[i-2] && word[j-2] == other[i-1] {
				n = min(n, rows[i-2][j-2]+1)
			}
			row = append(row, n)
		}
		rows = append(rows, row)
	}
	for _, row := range rows {
		counts = append(counts, row[len(word)])
	}
	return counts
}

// Like agrees with counting the mistakes, for words of any length.
func TestCount(t *testing.T) {
	r := rand.New(rand.NewPCG(8, 9))
	like := 0
	for range 100_000 {
		word := make([]rune, r.IntN(1+r.IntN(80)))
		for i := range word {
			word[i] = []rune("abcdé")[r.IntN(5)]
		}
		other := slices.Clone(word)
		for range r.IntN(4) {
			at := r.IntN(len(other) + 1)
			other = slices.Replace(other, at, min(at+r.IntN(3), len(other)), []rune("bad")[:r.IntN(3)]...)
		}
		most := r.IntN(3)
		allowed, counts := min(most, len(word)/4), mistakes(word, other)
		want := counts[len(other)] <= allowed
		if got := New([]byte(string(word)), most, false).Like([]byte(string(other))); got != want {
			t.Fatalf("%q, %q with %d mistakes: %v", string(word), string(other), most, got)
		}
		want = slices.Min(counts) <= allowed
		if got := New([]byte(string(word)), most, true).Like([]byte(string(other))); got != want {
			t.Fatalf("%q, the beginning of %q with %d mistakes: %v", string(word), string(other), most, got)
		}
		if want {
			like++
		}
	}
	if like < 20_000 || like > 80_000 {
		t.Errorf("%d are alike", like)
	}
}

// Next gives the same answers as Like for a sorted list.
func TestNext(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	var words [][]byte
	for range 3000 {
		w := make([]byte, r.IntN(9))
		for i := range w {
			w[i] = "abcé"[r.IntN(5)]
		}
		words = append(words, w)
	}
	slices.SortFunc(words, bytes.Compare)
	for _, word := range words[:500] {
		for _, begins := range []bool{false, true} {
			a, b := New(word, 2, begins), New(word, 2, begins)
			for i, other := range words {
				shared := 0
				if i > 0 {
					for shared < min(len(other), len(words[i-1])) && other[shared] == words[i-1][shared] {
						shared++
					}
				}
				if a.Next(other, shared) != b.Like(other) {
					t.Fatalf("%q, %q", word, other)
				}
			}
		}
	}
}

// Every way to make a mistake or two is forgiven, and a third is not, unless it is
// nearer than it was made.
func TestMistakes(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 20_000 {
		right := make([]byte, 8+r.IntN(5))
		for i := range right {
			right[i] = byte('a' + r.IntN(4))
		}
		wrong := append([]byte(nil), right...)
		mistakes := r.IntN(3)
		from := 0 // a character has part in one mistake at the most
		for range mistakes {
			i := from + r.IntN(2)
			switch r.IntN(4) {
			case 0:
				wrong = append(wrong[:i], wrong[i+1:]...)
				from = i
			case 1:
				wrong = append(wrong[:i], append([]byte{'x'}, wrong[i:]...)...)
				from = i + 1
			case 2:
				wrong[i] = 'y'
				from = i + 1
			case 3:
				wrong[i], wrong[i+1] = wrong[i+1], wrong[i]
				from = i + 2
			}
		}
		if !New(right, 2, false).Like(wrong) || !New(right, 2, true).Like(append(wrong, "and more"...)) {
			t.Fatalf("%s is not like %s after %d mistakes", right, wrong, mistakes)
		}
		if New(right, 2, false).Like(append(wrong, "zzzzz"...)) {
			t.Fatalf("%s is like %szzzzz", right, wrong)
		}
	}
}

// Nothing that Skip passes over is like the word, and it passes over a lot.
func TestSkip(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	letters := []string{"a", "b", "c", "é", "€", "\u00bf", "\U0010ffff", "\xff", "\xc3", "\ufffd"}
	var words [][]byte
	for range 5000 {
		var w []byte
		for range r.IntN(9) {
			w = append(w, letters[min(r.IntN(len(letters)), r.IntN(len(letters)))]...)
		}
		words = append(words, w)
	}
	slices.SortFunc(words, bytes.Compare)
	passed, ends := 0, 0
	for range 1000 {
		word := words[r.IntN(len(words))]
		for _, begins := range []bool{false, true} {
			w, plain := New(word, 2, begins), New(word, 2, begins)
			var next []byte
			end := false
			for _, other := range words {
				if end || next != nil && bytes.Compare(other, next) < 0 {
					passed++
					if plain.Like(other) {
						t.Fatalf("%q passed over %q", word, other)
					}
					continue
				}
				w.Like(other)
				if next, end = w.Skip(); next != nil && bytes.Compare(next, other) <= 0 {
					t.Fatalf("%q goes from %q back to %q", word, other, next)
				}
				if end {
					ends++
				}
			}
		}
	}
	if passed < 4_000_000 || ends == 0 {
		t.Errorf("passed over %d words, and saw the end %d times", passed, ends)
	}
}
