// SPDX-License-Identifier: Apache-2.0

package compat

import (
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	bleve "github.com/blevesearch/bleve/v2/analysis"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/standard"
	"github.com/blevesearch/bleve/v2/analysis/lang/de"
	"github.com/blevesearch/bleve/v2/analysis/lang/en"
	"github.com/blevesearch/bleve/v2/analysis/lang/es"
	"github.com/blevesearch/bleve/v2/analysis/lang/fr"
	"github.com/blevesearch/bleve/v2/analysis/lang/it"
	"github.com/blevesearch/bleve/v2/registry"

	"golang.org/x/text/unicode/norm"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/german"
	"github.com/jpg/goardex/analysis/italian"
	"github.com/jpg/goardex/analysis/spanish"
	ours "github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/internal/letters"
)

type pair struct {
	name  string
	ours  analysis.Analyzer
	bleve bleve.Analyzer
	words []string
	ends  []string
	// fold, if set, is done to Bleve's words before they are compared.
	fold *strings.Replacer
	// stop, if set, finds words that only goardex leaves out.
	stop *regexp.Regexp
	// differs, if set, finds text that goardex treats in its own way.
	differs func(text string) bool
}

// French words are Bleve's without their accents, but for what Bleve misses
// because of an accent: an ending, a stopword, or a letter that it never folds.
var (
	frenchFold = strings.NewReplacer("à", "a", "á", "a", "â", "a", "ô", "o", "è", "e", "é", "e", "ê", "e",
		"ù", "u", "û", "u", "î", "i", "ç", "c")
	frenchStop = regexp.MustCompile(`(?i)^((l|m|t|qu|n|s|j|d|c|jusqu|quoiqu|lorsqu|puisqu)['’])?(a|meme|etaient|etais|etait|etant|etiez|etions|eumes|eutes|fumes|futes)$`)
	frenchEnds = regexp.MustCompile(`(e?au|ement|ivement|ieme|euse|teuse|ere|ive|folle|molle|nnelle|nnel|ete|ique|esse|inage|ation|ateur|atrice|teur|trice|isation|ualisation|isateur|ition|issement|cateur|catrice|ficateur|ficatrice|issant)[sx]*$`)
	// Bleve never folds these, or loses its place in a word that doubles a
	// letter in two spellings.
	frenchLetters = regexp.MustCompile(`[^a-zàáâçèéêîôùû]|[aàáâ]{2}|[cç]{2}|[eéèê]{2}|[iî]{2}|[oô]{2}|[uùû]{2}`)
	// Bleve keeps a word for both genders whole. It takes endings off numbers too.
	frenchDots = regexp.MustCompile(`(?i)\pL\pL+[.·‧][a-zè]+`)
	notLatin   = regexp.MustCompile(`[^\p{Latin}]+`)
)

func frenchDiffers(text string) bool {
	if strings.ContainsFunc(text, unicode.IsMark) || strings.ContainsAny(text, "0123456789") || frenchDots.MatchString(text) {
		return true
	}
	return slices.ContainsFunc(notLatin.Split(strings.ToLower(text), -1), func(w string) bool {
		if frenchLetters.MatchString(w) || strings.Contains(w, "hôtesse") || strings.Contains(w, "hotesse") {
			return true
		}
		folded := frenchEnds.FindString(frenchFold.Replace(w))
		return folded != "" && (strings.HasPrefix(folded, "ieme") || strings.HasPrefix(folded, "ere") || strings.HasPrefix(folded, "ete") ||
			!strings.HasSuffix(w, folded))
	})
}

func pairs(t testing.TB) []pair {
	cache := registry.NewCache()
	list := func(b []byte) (out []string) {
		m := bleve.NewTokenMap()
		if err := m.LoadBytes(b); err != nil {
			t.Fatal(err)
		}
		for w := range m {
			out = append(out, w)
		}
		return out
	}
	out := []pair{
		{name: "standard", ours: ours.Analyzer, words: list(en.EnglishStopWords)},
		{name: "french", ours: french.Analyzer, words: append(list(fr.FrenchStopWords), list(fr.FrenchArticles)...), ends: strings.Fields(
			"x aux eaux s es issement issements issant ement ivement ficatrice ficateur catrice cateur atrice ateur trice ième teuse teur euse ère ive folle molle nnelle nnel ète ique esse inage isation ualisation isateur ation ition ie r e ee ll"), differs: frenchDiffers, stop: frenchStop, fold: frenchFold},
		{name: "german", ours: german.Analyzer, words: list(de.GermanStopWords), ends: strings.Fields("ern em en er es e s st est bst ä ö ü ß ae oe ue que aue eue")},
		{name: "spanish", ours: spanish.Analyzer, words: list(es.SpanishStopWords), ends: strings.Fields("o a e os as es eses ces ción ñ ü")},
		{name: "italian", ours: italian.Analyzer, words: append(list(it.ItalianStopWords), list(it.ItalianArticles)...), ends: strings.Fields("e i a o ie he hi ii ia io à è ù")},
	}
	for i, name := range []string{standard.Name, fr.AnalyzerName, de.AnalyzerName, es.AnalyzerName, it.AnalyzerName} {
		a, err := cache.AnalyzerNamed(name)
		if err != nil {
			t.Fatal(err)
		}
		out[i].bleve = a
	}
	return out
}

func (p *pair) compare(t testing.TB, text string) (words int) {
	t.Helper()
	text = plainly(text)
	if p.differs != nil && p.differs(text) {
		return 0
	}
	show := func(word []byte, start, end, position int) string {
		return fmt.Sprintf("%q@%d:%d#%d ", word, start, end, position)
	}
	want, got := "", ""
	// Bleve changes its input.
	for _, w := range p.bleve.Analyze([]byte(text)) {
		if len(w.Term) > 0 && (p.stop == nil || !p.stop.MatchString(text[w.Start:w.End])) {
			if p.fold != nil {
				w.Term = []byte(p.fold.Replace(string(w.Term)))
			}
			want += show(w.Term, w.Start, w.End, w.Position-1)
			words++
		}
	}
	in := []byte(text)
	for _, w := range p.ours.Analyze(nil, in) {
		got += show(w.Word, w.Start, w.End, w.Position)
	}
	if string(in) != text {
		t.Fatalf("%s changed its input %q", p.name, text)
	}
	if got != want {
		t.Fatalf("%s(%q)\n got %s\nwant %s", p.name, text, got, want)
	}
	return words
}

// plainly spells a text as goardex spells the words that it finds, but for the capitals: with
// each accent in its letter, straight apostrophes, narrow digits and nothing that nobody
// sees. Bleve takes any other spelling for other words.
func plainly(text string) string {
	return norm.NFC.String(strings.Map(func(r rune) rune {
		switch {
		case r == '’' || r == 'ʼ':
			return '\''
		case 0xff00 < r && r < 0xff5f && (r == 0xff07 || unicode.IsLetter(r) || unicode.IsDigit(r)):
			return r - 0xfee0
		case hidden(r):
			return -1
		}
		return r
	}, text))
}

// hidden finds what Unicode calls Default_Ignorable_Code_Point, but for the letters that fill
// a place in Korean, the vowels of Khmer, and the character that keeps two letters apart.
func hidden(r rune) bool {
	switch r {
	case 0x115f, 0x1160, 0x3164, 0xffa0, 0x17b4, 0x17b5, 0x200c, 0xfff9, 0xfffa, 0xfffb:
		return false
	}
	return unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) &&
		!unicode.Is(unicode.Prepended_Concatenation_Mark, r) && (r < 0x13430 || r > 0x13440)
}

// Bleve garbles a word if a letter gets shorter in lower case.
func garbled(r rune) bool { return utf8.RuneLen(unicode.ToLower(r)) != utf8.RuneLen(r) }

// Bleve finds words by the tables of Unicode 8, from 2015. The characters that go another way
// in Unicode 17 are mostly new. The others are signs such as ¸, and all of them are in our own
// tables, so there are never more or fewer.
func TestEveryCharacter(t *testing.T) {
	p := pairs(t)[0]
	other := 0
	for r := rune(0); r <= utf8.MaxRune; r++ {
		if !utf8.ValidRune(r) || r == utf8.RuneError || garbled(r) || plainly(string(r)) != string(r) {
			continue
		}
		c := string(r)
		text := "q" + c + "b " + c + c + " 1" + c + "2 " + c
		var theirs, ours [][2]int
		for _, w := range p.bleve.Analyze([]byte(text)) {
			theirs = append(theirs, [2]int{w.Start, w.End})
		}
		for from, to := range analysis.Words([]byte(text)) {
			ours = append(ours, [2]int{from, to})
		}
		if !slices.Equal(theirs, ours) {
			other++
			continue
		}
		p.compare(t, text)
	}
	if other != 29043 {
		t.Errorf("%d characters are in other words than Bleve's", other)
	}
}

// Small spells every letter with every accent as the Go project's own package does.
func TestSpelling(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	var marks []rune
	for c := rune(0x300); c <= 0xffff; c++ {
		if unicode.Is(unicode.M, c) && !hidden(c) && c != 0x307 { // the dot goes from an i
			marks = append(marks, c)
		}
	}
	for c := rune(0xc0); c <= utf8.MaxRune; c++ {
		if !unicode.IsLetter(c) || unicode.ToLower(c) != c || hidden(c) || plainly(string(c)) != norm.NFC.String(string(c)) {
			continue
		}
		words := []string{string(c), norm.NFD.String(string(c))}
		if c <= 0xffff { // it takes a letter beyond that for another, and gives U+10041 an accent as A
			words = append(words, string(c)+"\u0301", string(c)+string(marks[r.IntN(len(marks))])+string(marks[r.IntN(len(marks))]))
		}
		for _, word := range words {
			if got, want := string(letters.Small(nil, []byte(word), false)), norm.NFC.String(word); got != want {
				t.Fatalf("%+q is %+q, not %+q", word, got, want)
			}
		}
	}
}

func TestRandomText(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	// Characters of every kind that matters to where words end, except the two
	// Korean tone marks. Bleve makes a word of one that follows a symbol outside
	// ASCII.
	kinds := []string{"a", "é", "Z", "Σ", "1", "٣", "'", "’", "\"", ".", ",", ":", ";", "·", "_", "‿", " ", " ", "-", "\r", "\n", "\u0085",
		"\u0301", "\u00ad", "\u200d", "א", "ב", "カ", "ー", "ｶ", "ひ", "漢", "々", "한", "ㄱ", "㈀", "🇫", "🇷", "😀", "ß", "ä", "&", "/", "$"}
	n := 300000
	if testing.Short() {
		n = 30000
	}
	words := 0
	for _, p := range pairs(t) {
		for range n {
			var b strings.Builder
			for range r.IntN(12) {
				switch r.IntN(6) {
				case 0:
					b.WriteString(p.words[r.IntN(len(p.words))])
				case 1:
					for range r.IntN(8) {
						b.WriteRune([]rune("abcdefghijklmnopqrstuvwxyzaeiouéèêàäöüßçñûîôËÉS")[r.IntN(47)])
					}
					if len(p.ends) > 0 {
						b.WriteString(p.ends[r.IntN(len(p.ends))])
					}
				default:
					b.WriteString(kinds[r.IntN(len(kinds))])
				}
			}
			words += p.compare(t, b.String())
		}
	}
	t.Log(words, "words")
}

// TestText compares a text file of your own, line by line.
func TestText(t *testing.T) {
	path := os.Getenv("COMPAT_TEXT")
	if path == "" {
		t.Skip("COMPAT_TEXT is not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	words := 0
	for _, p := range pairs(t) {
		for line := range strings.Lines(string(data)) {
			if !strings.ContainsFunc(line, garbled) {
				words += p.compare(t, line)
			}
		}
	}
	t.Log(words, "words")
}

func BenchmarkAnalyze(b *testing.B) {
	text := strings.Repeat("Vous accompagnez nos clientes dans l'univers de la Maison, avec élégance et précision. ", 10)
	for _, p := range pairs(b) {
		b.Run(p.name+"/goardex", func(b *testing.B) {
			b.ReportAllocs()
			var dst []analysis.Token
			for b.Loop() {
				dst = p.ours.Analyze(dst[:0], []byte(text))
			}
		})
		b.Run(p.name+"/bleve", func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				p.bleve.Analyze([]byte(text))
			}
		})
	}
}
