// SPDX-License-Identifier: Apache-2.0

// Package lang says how the goardex and goarbell commands turn the pages of each language into
// words. Each language has its analyser, and a wider one around that splits names and scripts
// without spaces.
package lang

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/arabic"
	"github.com/jpg/goardex/analysis/armenian"
	"github.com/jpg/goardex/analysis/basque"
	"github.com/jpg/goardex/analysis/catalan"
	"github.com/jpg/goardex/analysis/czech"
	"github.com/jpg/goardex/analysis/danish"
	"github.com/jpg/goardex/analysis/dutch"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/esperanto"
	"github.com/jpg/goardex/analysis/estonian"
	"github.com/jpg/goardex/analysis/finnish"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/german"
	"github.com/jpg/goardex/analysis/greek"
	"github.com/jpg/goardex/analysis/hindi"
	"github.com/jpg/goardex/analysis/hungarian"
	"github.com/jpg/goardex/analysis/indonesian"
	"github.com/jpg/goardex/analysis/irish"
	"github.com/jpg/goardex/analysis/italian"
	"github.com/jpg/goardex/analysis/lithuanian"
	"github.com/jpg/goardex/analysis/nepali"
	"github.com/jpg/goardex/analysis/norwegian"
	"github.com/jpg/goardex/analysis/persian"
	"github.com/jpg/goardex/analysis/polish"
	"github.com/jpg/goardex/analysis/portuguese"
	"github.com/jpg/goardex/analysis/romanian"
	"github.com/jpg/goardex/analysis/russian"
	"github.com/jpg/goardex/analysis/serbian"
	"github.com/jpg/goardex/analysis/sesotho"
	"github.com/jpg/goardex/analysis/spanish"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/analysis/swedish"
	"github.com/jpg/goardex/analysis/tamil"
	"github.com/jpg/goardex/analysis/turkish"
	"github.com/jpg/goardex/analysis/ukrainian"
	"github.com/jpg/goardex/analysis/yiddish"
	"github.com/jpg/goardex/internal/letters"
)

var analyzers = map[string]analysis.Analyzer{
	"ar": arabic.Analyzer, "ca": catalan.Analyzer, "cs": czech.Analyzer, "da": danish.Analyzer, "de": german.Analyzer,
	"el": greek.Analyzer, "en": english.Analyzer, "eo": esperanto.Analyzer, "es": spanish.Analyzer, "et": estonian.Analyzer,
	"eu": basque.Analyzer, "fa": persian.Analyzer, "fi": finnish.Analyzer, "fr": french.Analyzer, "ga": irish.Analyzer,
	"hi": hindi.Analyzer, "hu": hungarian.Analyzer, "hy": armenian.Analyzer, "id": indonesian.Analyzer, "it": italian.Analyzer,
	"lt": lithuanian.Analyzer, "nb": norwegian.Analyzer, "ne": nepali.Analyzer, "nl": dutch.Analyzer, "nn": norwegian.Analyzer,
	"no": norwegian.Analyzer, "pl": polish.Analyzer, "pt": portuguese.Analyzer, "ro": romanian.Analyzer, "ru": russian.Analyzer,
	"sr": serbian.Analyzer, "st": sesotho.Analyzer, "sv": swedish.Analyzer, "ta": tamil.Analyzer, "tr": turkish.Analyzer,
	"uk": ukrainian.Analyzer, "yi": yiddish.Analyzer,
}

// Names returns the languages that have an analyser of their own, in order.
func Names() []string { return slices.Sorted(maps.Keys(analyzers)) }

// Of returns a language, such as "pt-br", with the analyser that its pages get.
func Of(tag string) goardex.Language {
	a, ok := analyzers[Base(tag)]
	if !ok {
		a = anyLanguage{}
	}
	return goardex.Language{Name: tag, Analyzer: widened(a)}
}

// Tag is "pt-br" for "pt_BR".
func Tag(language string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(language), "_", "-"))
}

// Base is "pt" for "pt-br".
func Base(tag string) string {
	base, _, _ := strings.Cut(tag, "-")
	return base
}

// In returns a language with the analyser that a file names, which is not always the
// one that its pages would get now: a later goardex can know more languages. It reports false
// if this goardex does not have that analyser.
func In(tag string, f goardex.FieldInfo) (goardex.Language, bool) {
	known := []analysis.Analyzer{standard.Analyzer, anyLanguage{}} // earlier files have standard
	for _, a := range analyzers {
		known = append(known, a)
	}
	for _, a := range known {
		for _, a := range []analysis.Analyzer{a, widened(a)} {
			if a.Name() == f.Analyzer && a.Version() == f.AnalyzerVersion {
				return goardex.Language{Name: tag, Analyzer: a}, true
			}
		}
	}
	return goardex.Language{}, false
}

// Asking returns the language for a search. It finds the same words in what someone typed as
// in a page, without those that are only there to be found.
func Asking(l goardex.Language) goardex.Language {
	return with(l, func(w *wide) { w.asks = true })
}

// WithLetters returns the language for pages that no index keeps. In the scripts that are
// taken two letters at a time it also finds each letter alone, because a search for a single
// letter cannot look for words that begin with it there.
func WithLetters(l goardex.Language) goardex.Language {
	return with(l, func(w *wide) { w.letters = true })
}

func with(l goardex.Language, set func(*wide)) goardex.Language {
	switch a := l.Analyzer.(type) {
	case wide:
		set(&a)
		l.Analyzer = a
	case wideCompleter:
		set(&a.wide)
		l.Analyzer = a
	}
	return l
}

// anyLanguage is for languages without an analyser of their own. It takes no endings off,
// and leaves no word out.
type anyLanguage struct{}

func (anyLanguage) Name() string    { return "words" }
func (anyLanguage) Version() uint32 { return 2 }

func (anyLanguage) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	position := 0
	for start, end := range analysis.Words(text) {
		dst = append(dst, analysis.Token{Word: []byte(simple(text[start:end])), Start: start, End: end, Position: position})
		position++
	}
	return dst
}

// small spells a word as the analysers do.
func small(word []byte) []byte {
	if letters.IsSmall(word) {
		return word
	}
	return letters.Small(nil, word, false)
}

// simple is a word in small letters without accents.
func simple(word []byte) string {
	return letters.Fold(letters.Bare(string(small(word))), "")
}

// wide is an analyser that also finds
//
//   - the parts of names, such as "compose" and "yaml" in "compose.yaml", in the place of the
//     whole;
//   - each two neighbours in scripts that do not have spaces between words, or have words
//     that run on, such as Thai, Chinese and Korean;
//   - words whose ending goes by its accents, as someone writes them who leaves those out:
//     "informacoes" in "informações".
type wide struct {
	analysis.Analyzer
	asks    bool // see Asking
	letters bool // see WithLetters
}

// wideCompleter is for an analyser that is a [analysis.Completer].
type wideCompleter struct{ wide }

func widened(a analysis.Analyzer) analysis.Analyzer {
	w := wide{Analyzer: a}
	if _, ok := a.(analysis.Completer); ok {
		return wideCompleter{w}
	}
	return w
}

// An index says which analyser made it. Change ours whenever wide finds other words.
const wideVersion = 1

func (w wide) Name() string    { return "goardex-" + w.Analyzer.Name() }
func (w wide) Version() uint32 { return 100*w.Analyzer.Version() + wideVersion }

func (w wideCompleter) Complete(word []byte) (prefix []byte, others [][]byte) {
	if r, _ := utf8.DecodeRune(word); paired(r) {
		return small(word), nil
	}
	return w.Analyzer.(analysis.Completer).Complete(word)
}

func (w wide) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	position := 0
	for at := 0; at < len(text); {
		end := at + bytes.IndexFunc(text[at:], paired)
		if end < at {
			end = len(text)
		}
		dst, position = w.spaced(dst, text, at, end, position)
		if at = end; at == len(text) {
			break
		}
		if end = at + bytes.IndexFunc(text[at:], func(r rune) bool { return !paired(r) && !letters.IsMark(r) }); end < at {
			end = len(text)
		}
		dst, position = w.pairs(dst, text, at, end, position)
		at = end
	}
	return dst
}

// pairs finds each two neighbours. The last letter is there alone too. So a single letter
// is the beginning of a word of the index wherever it is.
func (w wide) pairs(dst []analysis.Token, text []byte, from, to, position int) ([]analysis.Token, int) {
	starts := make([]int, 0, 32)
	for i, r := range string(text[from:to]) {
		if i == 0 || !letters.IsMark(r) && !(0x1160 <= r && r < 0x1200) { // what follows the first letter of a Korean syllable
			starts = append(starts, from+i)
		}
	}
	n := len(starts)
	starts = append(starts, to)
	for i := range n {
		end := starts[min(i+2, n)]
		if i == n-1 && n > 1 && w.asks {
			break
		}
		word := small(text[starts[i]:end:end])
		dst = append(dst, analysis.Token{Word: word, Start: starts[i], End: end, Position: position + i})
		if !w.letters {
			continue
		}
		for at, r := range string(word) { // the first letter, without its marks and with them
			if at > 0 {
				dst = append(dst, analysis.Token{Word: word[:at:at], Start: starts[i], End: end, Position: position + i})
				if !letters.IsMark(r) {
					break
				}
			}
		}
	}
	return dst, position + n
}

// spaced finds the words of other scripts in a part of the text.
func (w wide) spaced(dst []analysis.Token, text []byte, from, to, position int) ([]analysis.Token, int) {
	part := text[from:to]
	begun, first := 0, position // what the analyser has not seen yet
	for start, end := range analysis.Words(part) {
		word := part[start:end]
		names := split(word)
		if len(names) == 0 || w.first(word) == w.first(word[names[0][0]:names[0][1]]) {
			position++ // the analyser cuts the word itself, such as "conseiller.ère" in French
			continue
		}
		at := len(dst)
		dst = w.words(dst, part, begun, start, from, first)
		before := len(dst)
		for i, n := range names {
			dst = w.words(dst, part, start+n[0], start+n[1], from, position+i)
		}
		if len(dst) == before && w.first(word) != "" { // only very common words, as in "to.do"
			dst = dst[:at]
			position++
			continue
		}
		position += len(names)
		begun, first = end, position
	}
	return w.words(dst, part, begun, len(part), from, first), position
}

// first is the first word that the analyser finds in a text.
func (w wide) first(text []byte) string {
	for _, t := range w.Analyzer.Analyze(nil, text) {
		return string(t.Word)
	}
	return ""
}

// words adds the words of part[from:to], which is base bytes into the text.
func (w wide) words(dst []analysis.Token, part []byte, from, to, base, position int) []analysis.Token {
	if from == to {
		return dst
	}
	at := len(dst)
	dst = w.Analyzer.Analyze(dst, part[from:to])
	var others []analysis.Token // see hasAccents
	var after []int             // where the word of each is, which they come after
	for i := range dst[at:] {
		t := &dst[at+i]
		written := part[from+t.Start : from+t.End]
		t.Start, t.End, t.Position = base+from+t.Start, base+from+t.End, position+t.Position
		if w.asks || !w.hasAccents() || !slices.ContainsFunc(written, func(b byte) bool { return b >= utf8.RuneSelf }) {
			continue
		}
		if bare := w.first([]byte(simple(written))); bare != "" && bare != string(t.Word) {
			others = append(others, analysis.Token{Word: []byte(bare), Start: t.Start, End: t.End, Position: t.Position})
			after = append(after, at+i)
		}
	}
	from = len(dst) - 1
	dst = append(dst, others...)
	for to, n := len(dst)-1, len(others)-1; n >= 0; to-- { // from the end, so that each moves once
		if from == after[n] {
			dst[to] = others[n]
			n--
		} else {
			dst[to] = dst[from]
			from--
		}
	}
	return dst
}

// hasAccents reports whether å, ö and the like are other forms of a letter in the language.
// In some they are letters of their own.
func (w wide) hasAccents() bool {
	switch w.Analyzer {
	case danish.Analyzer, estonian.Analyzer, finnish.Analyzer, norwegian.Analyzer, swedish.Analyzer:
		return false
	}
	return true
}

// split finds the parts of a name such as "compose.yaml", "max_connections" or "std:move".
// It returns nil for other words, for numbers and versions such as "3.5", "10_000" and
// "v1.2", and for abbreviations such as "e.g".
func split(word []byte) [][2]int {
	if !bytes.ContainsAny(word, "._:") {
		return nil
	}
	var parts [][2]int
	long := false
	from := 0
	add := func(to int) {
		if to > from {
			parts = append(parts, [2]int{from, to})
			long = long || utf8.RuneCount(word[from:to]) > 1
		}
	}
	digit := func(i int) bool { return i >= 0 && i < len(word) && '0' <= word[i] && word[i] <= '9' }
	for i, c := range word {
		if (c == '.' || c == ':') && !digit(i+1) || c == '_' && !(digit(i-1) && digit(i+1)) {
			add(i)
			from = i + 1
		}
	}
	add(len(word))
	if !long || len(parts) == 1 && parts[0] == [2]int{0, len(word)} {
		return nil
	}
	return parts
}

// paired reports whether a letter is from a script that wide takes two letters at a time.
func paired(r rune) bool {
	if r < 0xe00 {
		return false
	}
	return unicode.Is(pairedScripts, r) && (letters.IsLetter(r) || letters.IsMark(r)) || r == '〇'
}

// The ranges are fixed, and not those of package unicode, because they decide what is in an
// index.
var pairedScripts = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x0e00, Hi: 0x0eff, Stride: 1}, // Thai, Lao
		{Lo: 0x1000, Hi: 0x109f, Stride: 1}, // Burmese
		{Lo: 0x1100, Hi: 0x11ff, Stride: 1}, // Korean
		{Lo: 0x1780, Hi: 0x17ff, Stride: 1}, // Khmer
		{Lo: 0x3005, Hi: 0x3006, Stride: 1}, // Japanese, Chinese
		{Lo: 0x3041, Hi: 0x30ff, Stride: 1},
		{Lo: 0x3131, Hi: 0x318e, Stride: 1}, // Korean
		{Lo: 0x31f0, Hi: 0x31ff, Stride: 1},
		{Lo: 0x3400, Hi: 0x4dbf, Stride: 1},
		{Lo: 0x4e00, Hi: 0x9fff, Stride: 1},
		{Lo: 0xa9e0, Hi: 0xa9fe, Stride: 1}, // Burmese
		{Lo: 0xaa60, Hi: 0xaa7f, Stride: 1},
		{Lo: 0xac00, Hi: 0xd7a3, Stride: 1}, // Korean
		{Lo: 0xf900, Hi: 0xfaff, Stride: 1},
		{Lo: 0xff66, Hi: 0xff9f, Stride: 1}, // Japanese
	},
	R32: []unicode.Range32{{Lo: 0x20000, Hi: 0x323af, Stride: 1}},
}

// InPairs reports whether a word of a search is from a script that is taken two letters at a
// time.
func InPairs(word string) bool {
	r, _ := utf8.DecodeRuneInString(word)
	return paired(r)
}

// Alone reports whether a word of a search is a single letter of a script that is taken two
// letters at a time.
func Alone(word string) bool {
	_, size := utf8.DecodeRuneInString(word)
	return InPairs(word) && !strings.ContainsFunc(word[size:], func(r rune) bool { return !letters.IsMark(r) })
}

// IsName reports whether some of the words that wide found in a text are parts of the same
// thing: of a name such as "compose.yaml", or of what is written without spaces.
func IsName(text string, words []analysis.Token) bool {
	for i := 1; i < len(words); i++ {
		if from, to := words[i-1].End, words[i].Start; from > to || from < to && strings.Trim(text[from:to], "._:") == "" {
			return true
		}
	}
	return false
}
