// SPDX-License-Identifier: Apache-2.0

package lang

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/english"
)

// tokens writes the words that an analyser finds, with their positions and what is there in
// the text.
func tokens(a analysis.Analyzer, text string) string {
	var out []string
	for _, t := range a.Analyze(nil, []byte(text)) {
		out = append(out, fmt.Sprintf("%s@%d=%s", t.Word, t.Position, text[t.Start:t.End]))
	}
	return strings.Join(out, " ")
}

func TestWide(t *testing.T) {
	for _, test := range []struct{ language, text, index, search string }{
		// Names have parts, and what follows keeps its place.
		{"en", "Edit compose.yaml now", "edit@0=Edit compos@1=compose yaml@2=yaml now@3=now", ""},
		{"en", "max_connections", "max@0=max connect@1=connections", ""},
		{"en", "std::move and http://x", "std@0=std move@1=move http@3=http x@4=x", ""},
		{"en", "__init__", "init@0=init", ""},
		{"en", "v1.2 3.5 10_000", "v1.2@0=v1.2 3.5@1=3.5 10_000@2=10_000", ""},
		{"en", "U.S. e.g. it", "u.s@0=U.S e.g@1=e.g", ""},
		{"en", "to.do list", "to.do@0=to.do list@1=list", ""},
		// The French analyser cuts such a word itself.
		{"fr", "conseiller.ère", "conseil@0=conseiller.ère", ""},
		// Scripts without spaces.
		{"th", "นาฬิกา", "นา@0=นา าฬิ@1=าฬิ ฬิก@2=ฬิก กา@3=กา า@4=า", ""},
		{"ja", "腕時計", "腕時@0=腕時 時計@1=時計 計@2=計", "腕時@0=腕時 時計@1=時計"},
		{"ja", "時", "時@0=時", "時@0=時"},
		{"en", "Rolex 腕時計 now", "rolex@0=Rolex 腕時@1=腕時 時計@2=時計 計@3=計 now@4=now", "rolex@0=Rolex 腕時@1=腕時 時計@2=時計 now@4=now"},
		{"ko", "한글", "한글@0=한글 글@1=글", "한글@0=한글"},
		{"ko", "\u1112\u1161\u11ab\u1100\u1173\u11af", "한글@0=\u1112\u1161\u11ab\u1100\u1173\u11af 글@1=\u1100\u1173\u11af", ""},
		{"ja", "か\u3099っこう", "がっ@0=か\u3099っ っこ@1=っこ こう@2=こう う@3=う", ""},
		// Accents that people leave out.
		{"pt", "informações", "inform@0=informações informaco@0=informações", "inform@0=informações"},
		{"pt", "informacoes", "informaco@0=informacoes", ""},
		{"sv", "får", "får@0=får", ""},
		// A language without an analyser loses no word.
		{"xx", "The Café", "the@0=The cafe@1=Café", ""},
		{"en", "", "", ""},
	} {
		l := Of(test.language)
		if got := tokens(l.Analyzer, test.text); got != test.index {
			t.Errorf("%s: %s\n got %s\nwant %s", test.language, test.text, got, test.index)
		}
		if test.search == "" {
			continue
		}
		if got := tokens(Asking(l).Analyzer, test.text); got != test.search {
			t.Errorf("a search for %s:\n got %s\nwant %s", test.text, got, test.search)
		}
	}
}

// A search for a single letter finds what begins with it, and without an index the page has to
// have those words itself.
func TestWithLetters(t *testing.T) {
	for _, test := range []struct{ language, text, want string }{
		{"ja", "腕時計", "腕時@0=腕時 腕@0=腕時 時計@1=時計 時@1=時計 計@2=計"},
		{"ja", "時", "時@0=時"},
		{"ja", "か\u3099\u3099っ", "が\u3099っ@0=か\u3099\u3099っ が@0=か\u3099\u3099っ が\u3099@0=か\u3099\u3099っ っ@1=っ"},
		{"ko", "한글", "한글@0=한글 한@0=한글 글@1=글"},
		{"en", "Steel watches", "steel@0=Steel watch@1=watches"},
		{"xx", "Steel", "steel@0=Steel"},
	} {
		l := WithLetters(Of(test.language))
		if got := tokens(l.Analyzer, test.text); got != test.want {
			t.Errorf("%s: %s\n got %s\nwant %s", test.language, test.text, got, test.want)
		}
		if of := Of(test.language).Analyzer; l.Analyzer.Name() != of.Name() || l.Analyzer.Version() != of.Version() {
			t.Error("another analyser")
		}
	}
	l := goardex.Language{Name: "en", Analyzer: english.Analyzer}
	if got := WithLetters(l); got != l {
		t.Error("an analyser of a program's own is changed")
	}
}

func TestTags(t *testing.T) {
	for tag, want := range map[string]string{" pt_BR ": "pt-br", "FR": "fr", "": ""} {
		if got := Tag(tag); got != want {
			t.Errorf("%q: %q", tag, got)
		}
	}
	for tag, want := range map[string]string{"zh-hant-hk": "zh", "fr": "fr", "": ""} {
		if got := Base(tag); got != want {
			t.Errorf("%q: %q", tag, got)
		}
	}
	if names := Names(); !slices.IsSorted(names) || len(names) != 37 || !slices.Contains(names, "nn") {
		t.Errorf("%q", names)
	}
}
