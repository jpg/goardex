// SPDX-License-Identifier: Apache-2.0

package letters

import (
	"math/rand/v2"
	"slices"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestSmall(t *testing.T) {
	for _, test := range []struct{ word, want, turkish string }{
		{"", "", ""},
		{"plain's", "plain's", "plain's"},
		{"Watch", "watch", "watch"},
		{"L’ÉTÉ", "l'été", "l'été"},
		{"мʼясо", "м'ясо", "м'ясо"},
		{"E\u0301te\u0301", "été", "été"},
		{"vie\u0302\u0323t", "việt", "việt"},
		{"vie\u0323\u0302t", "việt", "việt"},
		{"\u0301a", "\u0301a", "\u0301a"},
		{"x\u0301", "x\u0301", "x\u0301"},
		{"J\u030c", "ǰ", "ǰ"},
		{"Soft\u00adware", "software", "software"},
		{"Do\u200dor\u2060s\ufeff", "doors", "doors"},
		{"\u00ad", "", ""},
		{"KIZLAR", "kizlar", "kızlar"},
		{"İzmir", "izmir", "izmir"},
		{"I\u0307zmir", "izmir", "izmir"},
		{"i\u0307zmir", "izmir", "izmir"},
		{"IŞIK", "işik", "ışık"},
		{"MİLLÎ", "millî", "millî"},
		{"millî", "millî", "millî"},
		{"I\u0328\u0307", "į", "į"},
		{"ΟΔΟΣ", "οδος", "οδος"},
		{"ΟΔΟΣ\u00ad", "οδος", "οδος"},
		{"Σ", "ς", "ς"},
		{"σ", "σ", "σ"},
		{"Ο\u0301ΔΟΣ", "όδος", "όδος"},
		{"ΡΟΛΟΪ", "ρολοϊ", "ρολοϊ"},
		{"２０２４", "2024", "2024"},
		{"Ｏ＇Ｎｅｉｌｌ", "o'neill", "o'neill"},
		{"\u212b\u2126\u212a", "åωk", "åωk"},
		{"한글", "한글", "한글"},
		{"\u1112\u1161\u11ab\u1100\u1173\u11af", "한글", "한글"},
		{"하\u11ab", "한", "한"},
		{"か\u3099", "が", "が"},
		{"\u0918\u095c\u0940", "\u0918\u0921\u093c\u0940", "\u0918\u0921\u093c\u0940"},
		{"قرا\u0653ن", "قرآن", "قرآن"},
		{"می\u200cخواهم", "می\u200cخواهم", "می\u200cخواهم"},
		{"ᲗᲑᲘᲚᲘᲡᲘ", "თბილისი", "თბილისი"},
		{"漢\U000e0100", "漢", "漢"},
		{"a\xffb", "a\ufffdb", "a\ufffdb"},
	} {
		for turkish, want := range map[bool]string{false: test.want, true: test.turkish} {
			if got := string(Small([]byte("before "), []byte(test.word), turkish)); got != "before "+want {
				t.Errorf("Small(%q, %v) = %q, not %q", test.word, turkish, got, want)
			}
		}
		if IsSmall([]byte(test.word)) && test.want != test.word && utf8.ValidString(test.word) {
			t.Errorf("%q is small", test.word)
		}
	}
}

// Small works in two ways, one for words with letters to take apart. They agree about every
// character, and what they give is small.
func TestSmallTwice(t *testing.T) {
	for r := range rune(unicode.MaxRune + 1) {
		if !utf8.ValidRune(r) {
			continue
		}
		word := []byte("a" + string(r) + "b")
		for _, turkish := range []bool{false, true} {
			once := Small(nil, word, turkish)
			if whole := compose(nil, word, turkish); string(whole) != string(once) {
				t.Fatalf("%q is %q and %q", word, once, whole)
			}
			if again := Small(nil, once, turkish); string(again) != string(once) {
				t.Fatalf("%q is %q, and then %q", word, once, again)
			}
			if r < 0x300 && !IsSmall(once) {
				t.Fatalf("%q is not small", once)
			}
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	kinds := []rune("aIiEΣσĹ가하漢がÅйİ\u0307\u0301\u0323\u0327\u0308\u0345\u030c\u094d\u093c\u05b4\u05bc\u064e\u0651\u0653\u3099\u1100\u1161\u11a8\u00ad\u200d\u200c'’")
	for range 200000 {
		var word []rune
		for range r.IntN(8) {
			word = append(word, kinds[r.IntN(len(kinds))])
		}
		once := Small(nil, []byte(string(word)), false)
		if again := Small(nil, once, false); string(again) != string(once) {
			t.Fatalf("%q is %q, and then %q", string(word), once, again)
		}
		if IsSmall([]byte(string(word))) && string(once) != string(word) {
			t.Fatalf("%q is small, and Small gives %q", string(word), once)
		}
	}
}

// The tables are those of Go, while it has the same version of Unicode.
func TestTables(t *testing.T) {
	if !slices.IsSortedFunc(accented[:], func(a, b [4]rune) int { return int(a[0] - b[0]) }) {
		t.Error("the letters are not in order")
	}
	if unicode.Version != "17.0.0" {
		t.Skip("this Go has Unicode", unicode.Version)
	}
	for r := range rune(unicode.MaxRune + 1) {
		if small(r) != unicode.ToLower(r) || IsLetter(r) != unicode.IsLetter(r) || IsMark(r) != unicode.IsMark(r) {
			t.Fatalf("%q: %q %v %v", r, small(r), IsLetter(r), IsMark(r))
		}
	}
}

func TestBare(t *testing.T) {
	for word, want := range map[string]string{
		"":                   "",
		"été":                "été",
		"x\u0301":            "x",
		"كِتَاب":             "كتاب",
		"שָׁלוֹם":            "שלום",
		"हिन्दी":             "हिन्दी",
		"ب\u0670":            "ب",
		"\u05d9\u05b4\u05d9": "\u05d9\u05d9",
	} {
		if got := Bare(word); got != want {
			t.Errorf("Bare(%q) = %q, not %q", word, got, want)
		}
	}
}

func TestFold(t *testing.T) {
	for _, test := range []struct{ word, native, want string }{
		{"plain", "", "plain"},
		{"informações", "", "informacoes"},
		{"việt", "", "viet"},
		{"łódź", "", "lodz"},
		{"çığ", "", "cig"},
		{"đorđe", "", "dorde"},
		{"œuvre", "", "oeuvre"},
		{"straße", "", "strasse"},
		{"smørrebrød", "åæø", "smørrebrød"},
		{"smørrebrød", "", "smorrebrod"},
		{"ǿre", "", "ore"},
		{"æble ǽ ǣ", "", "aeble ae ae"},
		{"idé på ön", "åäö", "ide på ön"},
		{"ёлка", "", "елка"},
		{"йод її ў", "", "йод її ў"},
		{"καφές", "", "καφες"},
		{"東京", "", "東京"},
	} {
		if got := Fold(test.word, test.native); got != test.want {
			t.Errorf("Fold(%q, %q) = %q, not %q", test.word, test.native, got, test.want)
		}
	}
}
