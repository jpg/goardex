// SPDX-License-Identifier: Apache-2.0

// Package snowball makes analysers from the rules of Snowball (https://snowballstem.org),
// which take the endings off the words of a language. The packages below it are the rules.
package snowball

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/internal/snowball/runtime"
	"github.com/jpg/goardex/analysis/internal/words"
	"github.com/jpg/goardex/internal/letters"
)

//go:generate ./generate.sh

// Language says how to find the words of a language.
type Language struct {
	Name string
	Stem func(*runtime.Env) bool
	// Endings are what Stem looks for.
	Endings [][]*runtime.Among
	// Native has the letters that look like others with an accent and are not. Any other
	// accent is then foreign, and goes before Stem sees the word. In a language without
	// them the rules may need the accents, so they go after it.
	Native string
	// Articles are cut off with the apostrophe after them.
	Articles map[string]struct{}
	// Join and Turkish are as in [words.Language].
	Join    func(parts [][]byte) (n int, word []byte)
	Turkish bool
	// Sounds says that Stem needs the marks that only change how a word sounds.
	Sounds bool
}

type analyzer struct {
	Language
	words   words.Language
	endings []string
}

// New returns the analyser for a language.
func New(l Language) analysis.Analyzer {
	a := &analyzer{Language: l}
	a.words = words.Language{Articles: l.Articles, Join: l.Join, Turkish: l.Turkish, Change: a.change}
	for _, list := range l.Endings {
		for _, ending := range list {
			// The rules for Portuguese write ã and õ like this.
			a.endings = append(a.endings, strings.NewReplacer("a~", "ã", "o~", "õ").Replace(ending.Str))
		}
	}
	slices.Sort(a.endings)
	a.endings = slices.Compact(a.endings)
	return a
}

func (a *analyzer) Name() string  { return a.Language.Name }
func (*analyzer) Version() uint32 { return 2 }

func (a *analyzer) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	return a.words.Analyze(dst, text)
}

// longest is how many bytes a word can have to lose its ending. No language has longer ones,
// and the time and memory that Stem takes can grow with the square of the length.
const longest = 500

func (a *analyzer) change(word string) string {
	bare := letters.Bare(word)
	if len(word) > longest {
		return letters.Fold(bare, a.Native)
	}
	if !a.Sounds {
		word = bare
	}
	if a.Native != "" {
		word = letters.Fold(word, a.Native)
	}
	env := runtime.NewEnv(word)
	a.Stem(env)
	stem := letters.Bare(env.Current())
	if stem == "" {
		stem = bare // the whole word looks like an ending, as short ones of Nepali do
	}
	return letters.Fold(stem, a.Native)
}

// Complete says how the words that begin with this one are in an index, while it is still
// being typed. An ending that has only begun is still there, so it tries how each could go
// on.
//
// Some languages also change how a word begins, such as Arabic with its article and Irish
// with "mhac" for "mac". If that has happened already, the words begin like what is left.
func (a *analyzer) Complete(word []byte) (prefix []byte, others [][]byte) {
	typed := ""
	whole := words.Language{Articles: a.Articles, Join: a.Join, Turkish: a.Turkish, Change: func(word string) string {
		typed = word
		return letters.Fold(letters.Bare(word), a.Native)
	}}
	for _, t := range whole.Analyze(nil, word) {
		prefix = t.Word
	}
	if left := a.change(typed); utf8.RuneCountInString(left) > 1 && !beginsAlike(left, string(prefix)) {
		prefix = []byte(left)
	}
	add := func(whole string) {
		changed := a.change(whole)
		if !strings.HasPrefix(changed, string(prefix)) && !slices.ContainsFunc(others, func(o []byte) bool { return string(o) == changed }) {
			others = append(others, []byte(changed))
		}
	}
	add(typed)
	for _, ending := range a.endings {
		for n := range ending {
			if n > 0 && strings.HasSuffix(typed, ending[:n]) {
				add(typed + ending[n:])
			}
		}
	}
	return prefix, others
}

// beginsAlike reports whether two words have the same first two letters.
func beginsAlike(a, b string) bool {
	_, first := utf8.DecodeRuneInString(a)
	_, second := utf8.DecodeRuneInString(a[first:])
	return strings.HasPrefix(b, a[:first+second])
}
