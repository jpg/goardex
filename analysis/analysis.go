// SPDX-License-Identifier: Apache-2.0

// Package analysis says what turns text into words. The packages below it do
// so for one language each.
package analysis

// Analyzer turns text into words. It must be safe for several goroutines to
// use at once, and must not change the text.
//
// An index records the name and version of each field's analyser, and refuses
// to search a text field with any other. Change the version whenever the same
// text can give different words.
type Analyzer interface {
	Name() string
	Version() uint32
	// Analyze appends the words of text to dst. A word must not be empty, or a Builder
	// refuses the document. Several words can have the same position, such as "some" and
	// "something" in "someThing". But each time the same word comes back its position must
	// be higher, or a Builder refuses the document if the field keeps positions. Words of
	// more than 65,535 bytes are left out.
	Analyze(dst []Token, text []byte) []Token
}

// Completer is an Analyzer that changes words so much that the beginning of a word
// may not be the beginning of what it becomes. Without this, a search for a word
// that is still being typed looks for the words that begin with what Analyze makes
// of it.
type Completer interface {
	Analyzer
	// Complete says what the words that begin with this one can become: those that
	// begin with prefix, and others. It must be safe for several goroutines to use
	// at once.
	Complete(word []byte) (prefix []byte, others [][]byte)
}

// Phraser is an Analyzer that finds other words in a phrase that is searched for than in
// a text. It is for one that gives a place several words: "someThing else" can be the
// words "some", "thing" and "else", and also "something" in the place of "some". A phrase
// needs every word that Analyze gives, so without this "something else" would find
// nothing, and "someThing else" only what is written like that.
type Phraser interface {
	Analyzer
	// AnalyzePhrase is Analyze for the text of a phrase. A document has the phrase if
	// it has each of these words, as far apart as they are here.
	AnalyzePhrase(dst []Token, text []byte) []Token
}

// Token is a word and where it is.
type Token struct {
	// Word may share memory with the text.
	Word []byte
	// Start and End are where the word is in the text, in bytes, as it was given to
	// Analyze. An index does not keep them. Package highlight cuts the text there.
	Start, End int
	// Position counts words, from 0. A word that was left out, such as "the", still
	// counts. A phrase looks for its words as far apart as their positions are.
	Position int
}
