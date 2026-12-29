// SPDX-License-Identifier: Apache-2.0

package analysis_test

import (
	"bytes"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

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
	"github.com/jpg/goardex/analysis/plain"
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
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/analysis/yiddish"
)

func TestSimple(t *testing.T) {
	for _, test := range []struct {
		a          analysis.Analyzer
		text, want string
	}{
		{plain.Analyzer, "", ""},
		{plain.Analyzer, " Two words ", `" Two words "@0:11#0 `},
		{whitespace.Analyzer, "", ""},
		{whitespace.Analyzer, " \t\n", ""},
		{whitespace.Analyzer, "Two  words", `"Two"@0:3#0 "words"@5:10#1 `},
		{whitespace.Analyzer, "é\u00a0x\u2003\xff ", `"é"@0:2#0 "x"@4:5#1 "\xff"@8:9#2 `},
	} {
		got := ""
		for _, w := range test.a.Analyze(nil, []byte(test.text)) {
			got += fmt.Sprintf("%q@%d:%d#%d ", w.Word, w.Start, w.End, w.Position)
		}
		if got != test.want {
			t.Errorf("%s(%q) = %s, want %s", test.a.Name(), test.text, got, test.want)
		}
	}
}

func TestLanguages(t *testing.T) {
	for _, test := range []struct {
		a          analysis.Analyzer
		text, want string
	}{
		{standard.Analyzer, "The Watchmaker's 3.5 mm_tool, and İstanbul’s 東京", `"watchmaker's"@4:16#1 "3.5"@17:20#2 "mm_tool"@21:28#3 "istanbul's"@34:47#5 "東"@48:51#6 "京"@51:54#7 `},
		{standard.Analyzer, "ab\xffCd \xe2\x82", `"ab"@0:2#0 "cd"@3:5#1 `},
		{english.Analyzer, "The Watchmaker’s watches, don't and don’t, in node.js", `"watchmak"@4:18#1 "watch"@19:26#2 "node.js"@50:57#7 `},
		{french.Analyzer, "L'horlogère et les créations de l’Atelier", `"horlog"@0:12#0 "creation"@20:30#3 "ateli"@34:45#5 `},
		{french.Analyzer, "le cœur à prendre, sûr de l'été", `"coeu"@3:8#1 "prendr"@12:19#3 "sur"@21:25#4 `},
		{french.Analyzer, "un·e vendeur.se, e.l.f 3.e n.c nuits.st", `"vendeu"@6:16#1 "e.l.f"@18:23#2 "3"@24:25#3 "e"@26:27#4 "n.c"@28:31#5 "nuits.st"@32:40#6 `},
		{german.Analyzer, "Die Straßen für Verkäuferinnen", `"strass"@4:12#1 "verkauferinn"@18:33#3 `},
		{spanish.Analyzer, "Las canciones y los artesanos", `"cancion"@4:13#1 "artesan"@20:29#4 `},
		{italian.Analyzer, "Dell'orologeria, i gioielli", `"orologer"@0:15#0 "gioiell"@19:27#2 `},
	} {
		got := ""
		for _, w := range test.a.Analyze(nil, []byte(test.text)) {
			got += fmt.Sprintf("%q@%d:%d#%d ", w.Word, w.Start, w.End, w.Position)
		}
		if got != test.want {
			t.Errorf("%s(%q) =\n %s, want\n %s", test.a.Name(), test.text, got, test.want)
		}
	}
}

// Words with each ending that a language cuts off or changes, and each accent, and
// what is left of them. Bleve gives the same, except of "troisieme" and "couturiere",
// which it takes for other words without their accents.
func TestEndings(t *testing.T) {
	for _, test := range []struct {
		a     analysis.Analyzer
		words string // pairs of a word and what it becomes, "-" for one that is left out
	}{
		{standard.Analyzer, `ΟΔΟΣ οδος  Σ ς  ÇA ça`},
		{english.Analyzer, `watches watch  watchmaker's watchmak  café cafe  cafes cafe  a4s a4s  ox ox  skies sky  news news  glasses glass  glass glass
			ties tie  tied tie  replied repli  status status  gas gas  gaps gap  agreed agre  agreedly agre  feed feed  succeed succeed
			proceeded proceed  dying die  evening evening  innings inning  outing outing  sing sing  running run  adding add  egged egg
			rating rate  enabled enabl  sized size  hoping hope  hopping hop  boxed box  snowed snow  played play  pasted paste
			repeatedly repeat  happy happi  by -  say say  youth youth  yes yes  generic generic  generous generous
			relational relat  conditional condit  organization organiz  universal universal  decisiveness decis  hopefulness hope
			callousness callous  sensibility sensibl  sensibly sensibl  formally formal  formality formal  carefully care  fearlessly fearless
			biologist biolog  apology apolog  demagogy demagogi  analogous analog  quickly quick  sorely sore  ably abli  only -  early earli
			triplicate triplic  formative format  formalize formal  electricity electr  electrical electr  goodness good
			adjustment adjust  replacement replac  dependent depend  adoption adopt  decision decis  union union  revival reviv
			allowance allow  controller control  controlled control  excellent excel  probate probat  rate rate  cease ceas  tool tool  fall fall`},
		{french.Analyzer, `bijoux bijou  chevaux cheval  nouveaux nouveau  deux deu  avertissements averti  compatissant compati
			vraiment vraiment  massivement masif  modificatrice modifi  modificateur modifi  applicatrice apliqu  applicateur apliqu
			creatrice crer  createur crer  directrice direct  vendeuse vendeu  chanteuse chant  serveuse serveu
			troisieme trois  couturiere couturi  creative creatif  molle mou  folle fou  professionnelle profesion
			professionnel profesion  complete complet  mecanique mecan  petitesse petit  patinage patin  individualisation individuel
			organisation organ  organisateur organis  decoration deco  composition compos  galerie gal  belle bele`},
		{german.Analyzer, `kindern kind  gutes gut  blute blut  autobahns autobahn  hauses haus  kleinste klein
			bestellst bestell  grossten grosst  kaufst kauf  häuser haus  größe gross  schöner schon
			übung ubung  bruecke bruck  maedchen madch  quelle quell  neuesten neu  kleinere klein  bauer bau
			oele ole  àáâ aaa  òóô ooo  ïìíî iiii  ùúû uuu  lauf lauf`},
		{spanish.Analyzer, `relojero relojer  cliente client  clientes client  casas cas  intereses interes  luces luz
			canción cancion  español español  pingüino pinguin  sol sol  àèìòù aeiou  áéíóú aeiou
			âêîôû aeiou  äëïöü aeiou`},
		{italian.Analyzer, `oro oro  negozio negoz  negozi negoz  orologeria orologer  orologerie orologer  banche banc
			boutique boutiqu  gioielli gioiell  gioiello gioiell  vecchi vecc  vecchia vecch  qualità qualit
			cliente client  perché -  computer computer  àèìòùx aeioux  áéíóúx aeioux  âêîôûx aeioux
			äëïöüx aeioux`},
	} {
		checkWords(t, test.a, test.words)
	}
}

func checkWords(t *testing.T, a analysis.Analyzer, words string) {
	t.Helper()
	list := strings.Fields(words)
	for i := 0; i < len(list); i += 2 {
		got := "-"
		if found := a.Analyze(nil, []byte(list[i])); len(found) == 1 {
			got = string(found[0].Word)
		}
		if got != list[i+1] {
			t.Errorf("%s(%s) = %s, want %s", a.Name(), list[i], got, list[i+1])
		}
	}
}

// The words of the other languages lose their endings by the rules of Snowball, which are
// tested where they are, and then their accents.
func TestSnowball(t *testing.T) {
	for _, test := range []struct {
		a     analysis.Analyzer
		words string // as in TestEndings
	}{
		{arabic.Analyzer, `كتاب كتاب  الكتاب كتاب  كِتَاب كتاب`},
		{armenian.Analyzer, `գրքեր գրքեր  քաղաք քաղ  քաղաքներ քաղ`},
		{basque.Analyzer, `etxe etxe  etxeak etxe  liburu liburu  liburuak liburu`},
		{catalan.Analyzer, `llibres llibr  l'home hom  l’home hom  home hom  cançons cancon  cancons cancon`},
		{czech.Analyzer, `kniha knih  knihy knih  hodinky hodink  hodinek hodink`},
		{danish.Analyzer, `bog bog  bøger bøg  bøgerne bøg  café caf  cafe caf`},
		{dutch.Analyzer, `boek boek  boeken boek  horloges horlog  horloge horlog`},
		{esperanto.Analyzer, `libro libr  librojn libr  urbo urb  urboj urb`},
		{estonian.Analyzer, `raamat raama  raamatud raama  õpetaja õpetaja  õpetajad õpetaja`},
		{finnish.Analyzer, `kirja kirj  kirjat kirj  kirjassa kirj  kello kelo`},
		{greek.Analyzer, `βιβλίο βιβλι  βιβλία βιβλ  ΡΟΛΟΪ ρολο  ρολόι ρολ`},
		{hindi.Analyzer, `किताब किताब  किताबें किताब  घड़ी घड़  घड़ियाँ घड़`},
		{hungarian.Analyzer, `könyv konyv  könyvek konyv  óra or  órák ora`},
		{indonesian.Analyzer, `buku buku  bukunya buku  membaca baca  bacaan baca`},
		{irish.Analyzer, `leabhar leabhar  d'fhear fear  d’fhear fear  mhac mac  mac mac`},
		{lithuanian.Analyzer, `knyga knyg  knygos knyg  laikrodis laikrod  laikrodžiai laikrod`},
		{nepali.Analyzer, `किताब किताब  किताबहरू किताब  घर घर  घरमा घर`},
		{norwegian.Analyzer, `bok bok  bøker bøk  klokke klokk  klokkene klokk`},
		{persian.Analyzer, "کتاب کتاب  کتاب\u200cها کتاب  ساعت ساعت  ساعت\u200cهای ساعت"},
		{polish.Analyzer, `książka ksiazk  książki ksiazk  zegarek zegarek  zegarki zegark`},
		{portuguese.Analyzer, `relógio relogi  relógios relogi  informação inform  informações inform`},
		{romanian.Analyzer, `carte cart  cărți cart  ceasuri ceasur  ceas ceas`},
		{russian.Analyzer, `книга книг  книги книг  часов час  часы час  ёлка елк  елка елк`},
		{serbian.Analyzer, `књига knjig  knjiga knjig  knjige knjig  сат sat`},
		{sesotho.Analyzer, `buka buk  motho tho  batho tho`},
		{swedish.Analyzer, `klocka klock  klockorna klock  flicka flick  flickor flick  får får  far far  idé ide  ide ide`},
		{tamil.Analyzer, `புத்தகம் புத்தகம்  புத்தகங்கள் புத்தகம்`},
		{turkish.Analyzer, `kitap kitap  kitaplar kitap  İstanbul’da istanbul  istanbul istanbul  Işık isik  ışık isik`},
		{ukrainian.Analyzer, `книга книг  книги книг  годинник годин  годинники годин`},
		{yiddish.Analyzer, `בוך בוכ  זייגער זײג`},
	} {
		checkWords(t, test.a, test.words)
	}
}

// Texts that look the same give the same words, wherever the text came from.
func TestSameLooks(t *testing.T) {
	for _, test := range []struct {
		a     analysis.Analyzer
		texts string // that are the same, with a bar between them
		want  string
	}{
		{standard.Analyzer, "O'Neill|O’Neill|OʼNeill|Ｏ＇Ｎｅｉｌｌ|O’Ne\u00adill", `"o'neill"#0 `},
		{standard.Analyzer, "Don't|don’t", ``},
		{standard.Analyzer, "２０２４|2024", `"2024"#0 `},
		{standard.Analyzer, "한글|\u1112\u1161\u11ab\u1100\u1173\u11af", `"한글"#0 `},
		{standard.Analyzer, "ᲗᲑᲘᲚᲘᲡᲘ|თბილისი", `"თბილისი"#0 `},
		{standard.Analyzer, "𰻞", `"𰻞"#0 `},
		{english.Analyzer, "O'Neill|O’Neill|OʼNeill", `"o'neill"#0 `},
		{english.Analyzer, "Dvořák|Dvorak|Dvor\u030ca\u0301k", `"dvorak"#0 `},
		{english.Analyzer, "Čapek|Capek|C\u030capek", `"capek"#0 `},
		{english.Analyzer, "software|soft\u00adware|Software", `"softwar"#0 `},
		{english.Analyzer, "watchmaker's|watchmaker’s|watchmakerʼs|watchmaker", `"watchmak"#0 `},
		{french.Analyzer, "l'été en ville|l’e\u0301te\u0301 en ville", `"vile"#2 `},
		{french.Analyzer, "conseiller·ère|conseiller·e\u0300re|conseiller", `"conseil"#0 `},
		{french.Analyzer, "l'horloge|l’horloge|lʼhorloge|L’HORLOGE", `"horlog"#0 `},
		{german.Analyzer, "Häuser für alle|Ha\u0308user fu\u0308r alle", `"haus"#0 `},
		{spanish.Analyzer, "niño|nin\u0303o|NIÑO", `"niño"#0 `},
		{spanish.Analyzer, "canciones para niños|canciones para nin\u0303os", `"cancion"#0 "niñ"#2 `},
		{italian.Analyzer, "perché|perche\u0301", ``},
		{italian.Analyzer, "dell'orologeria|dell’orologeria|dellʼorologeria", `"orologer"#0 `},
		{turkish.Analyzer, "kızlar|KIZLAR|kızlar’da", `"kiz"#0 `},
		{turkish.Analyzer, "ışıklar|IŞIKLAR", `"isik"#0 `},
		{turkish.Analyzer, "İZMİR|İzmir|I\u0307zmir|izmir", `"izmir"#0 `},
		{ukrainian.Analyzer, "м'ясо|м’ясо|мʼясо", `"м'яс"#0 `},
		{hindi.Analyzer, "घड़ी|घड\u093cी|\u0918\u095cी", `"घड़"#0 `},
		{arabic.Analyzer, "قرآن|قرا\u0653ن", `"قرء"#0 `},
		{yiddish.Analyzer, "ייִדיש|\u05d9\ufb1dדיש", `"ייד"#0 `},
		{irish.Analyzer, "athair|t-athair|n-athair|T‑ATHAIR", `"athair"#0 `},
		{irish.Analyzer, "an t-uisce beo", `"an"#0 "uisce"#1 "beo"#2 `},
		{irish.Analyzer, "t-shirt", `"t"#0 "sirt"#1 `},
		{irish.Analyzer, "t-", `"t"#0 `},
		{catalan.Analyzer, "dóna|dóna-li|dóna-me'l|dóna-me-la", `"don"#0 `},
		{catalan.Analyzer, "comprar|comprar-les", `"compr"#0 `},
		{catalan.Analyzer, "a-la", `"a"#0 "la"#1 `},
		{catalan.Analyzer, "Rémy-les-Chevreuse", `"remy"#0 "les"#1 "chevr"#2 `},
		{nepali.Analyzer, "घरमा छ किताब", `"घर"#0 "छ"#1 "किताब"#2 `},
		{nepali.Analyzer, "यो", `"यो"#0 `},
	} {
		for text := range strings.SplitSeq(test.texts, "|") {
			got := ""
			for _, w := range test.a.Analyze(nil, []byte(text)) {
				got += fmt.Sprintf("%q#%d ", w.Word, w.Position)
			}
			if got != test.want {
				t.Errorf("%s(%q) = %s, want %s", test.a.Name(), text, got, test.want)
			}
		}
	}
}

// Units and model numbers stay as they are, whatever an ending would be.
func TestDigits(t *testing.T) {
	checkWords(t, french.Analyzer, `100mm 100mm  100ms 100ms  100m 100m  3.5mm 3.5mm  42mm 42mm  WW001 ww001  W001 w001  A1ère a1ere`)
}

// A very long word takes little more time and memory than as many short ones.
func TestLongWords(t *testing.T) {
	for _, a := range []analysis.Analyzer{portuguese.Analyzer, romanian.Analyzer, german.Analyzer, russian.Analyzer} {
		for _, letters := range []string{"ã", "i", "ß", "ae", "ё"} {
			text := []byte(strings.Repeat(letters, 60_000/len(letters)))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			tokens := a.Analyze(nil, text)
			runtime.ReadMemStats(&after)
			if got := after.TotalAlloc - before.TotalAlloc; got > 5<<20 {
				t.Errorf("%s, %s: %d MB for a word of 60 KB", a.Name(), letters, got>>20)
			}
			if len(tokens) != 1 || tokens[0].End != len(text) {
				t.Errorf("%s, %s: %d words", a.Name(), letters, len(tokens))
			}
		}
	}
	// It is found all the same, by the whole and by its beginning.
	word := []byte(strings.Repeat("coração", 100))
	whole := portuguese.Analyzer.Analyze(nil, word)[0].Word
	if string(whole) != strings.Repeat("coracao", 100) {
		t.Errorf("%s", whole)
	}
	if prefix, _ := portuguese.Analyzer.(analysis.Completer).Complete(word[:360]); !bytes.HasPrefix(whole, prefix) {
		t.Errorf("%s", prefix)
	}
}

// Someone who types a word in one of these languages sees it all the way too.
func TestSnowballComplete(t *testing.T) {
	for _, test := range []struct {
		a     analysis.Analyzer
		first int // how many letters it takes
		words string
	}{
		{swedish.Analyzer, 3, "klockorna flickornas möjligheterna"},
		{portuguese.Analyzer, 3, "informações relógios rapidamente"},
		{polish.Analyzer, 3, "książkami zegarkach"},
		{russian.Analyzer, 3, "часами дайверские"},
		{catalan.Analyzer, 3, "l'home cançons"},
		{irish.Analyzer, 3, "mhac"},
		{arabic.Analyzer, 5, "الكتاب"},
	} {
		for _, word := range strings.Fields(test.words) {
			whole := test.a.Analyze(nil, []byte(word))[0].Word
			letters := []rune(word)
			for n := test.first; n <= len(letters); n++ {
				prefix, others := test.a.(analysis.Completer).Complete([]byte(string(letters[:n])))
				if !strings.HasPrefix(string(whole), string(prefix)) && !slices.ContainsFunc(others, func(o []byte) bool { return string(o) == string(whole) }) {
					t.Errorf("%s does not become %s: %q or %q", string(letters[:n]), whole, prefix, others)
				}
			}
		}
	}
}

// An index has the name and the version of its analysers, so a change to either makes
// programs refuse the indexes they have. From 1.0 on none of these changes, and nor do the
// words that these tests want.
func TestNames(t *testing.T) {
	for want, a := range map[string]analysis.Analyzer{
		"plain 1": plain.Analyzer, "whitespace 1": whitespace.Analyzer, "standard 2": standard.Analyzer,
		"english 3": english.Analyzer, "french 4": french.Analyzer, "german 2": german.Analyzer,
		"italian 2": italian.Analyzer, "spanish 2": spanish.Analyzer,
		"arabic 2":     arabic.Analyzer,
		"armenian 2":   armenian.Analyzer,
		"basque 2":     basque.Analyzer,
		"catalan 2":    catalan.Analyzer,
		"czech 2":      czech.Analyzer,
		"danish 2":     danish.Analyzer,
		"dutch 2":      dutch.Analyzer,
		"esperanto 2":  esperanto.Analyzer,
		"estonian 2":   estonian.Analyzer,
		"finnish 2":    finnish.Analyzer,
		"greek 2":      greek.Analyzer,
		"hindi 2":      hindi.Analyzer,
		"hungarian 2":  hungarian.Analyzer,
		"indonesian 2": indonesian.Analyzer,
		"irish 2":      irish.Analyzer,
		"lithuanian 2": lithuanian.Analyzer,
		"nepali 2":     nepali.Analyzer,
		"norwegian 2":  norwegian.Analyzer,
		"persian 2":    persian.Analyzer,
		"polish 2":     polish.Analyzer,
		"portuguese 2": portuguese.Analyzer,
		"romanian 2":   romanian.Analyzer,
		"russian 2":    russian.Analyzer,
		"serbian 2":    serbian.Analyzer,
		"sesotho 2":    sesotho.Analyzer,
		"swedish 2":    swedish.Analyzer,
		"tamil 2":      tamil.Analyzer,
		"turkish 2":    turkish.Analyzer,
		"ukrainian 2":  ukrainian.Analyzer,
		"yiddish 2":    yiddish.Analyzer,
	} {
		if got := fmt.Sprint(a.Name(), " ", a.Version()); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

// These are the same word, whichever way it is written.
func TestFrenchSpellings(t *testing.T) {
	for _, pair := range [][2]string{
		{"bijoutière", "bijoutiere"}, {"conseillères", "conseilleres"}, {"horlogère", "horlogere"},
		{"clé", "cle"}, {"opérations", "operations"}, {"Hôte", "hote"}, {"prêt-à-porter", "pret-a-porter"},
		{"troisième", "troisieme"}, {"complète", "complete"}, {"même", "meme"}, {"chef d'œuvre", "chef d'oeuvre"},
		{"Noël", "Noel"}, {"idéaux", "ideal"}, {"ideaux", "idéal"}, {"ÉLÈVE", "eleve"}, {"re\u0301gleur", "regleur"}, {"bijoutie\u0300re", "bijoutière"},
		{"conseiller·ère", "conseiller"}, {"Conseiller.ère de vente", "conseillère de vente"}, {"directeur‧rice", "directrice"},
		{"employé·e·s", "employés"}, {"l'employé.e.s", "employé"}, {"un·e chef.fe", "chef"}, {"hôte.sse", "hôtesse"}, {"OPÉRATEUR·TRICE", "operatrice"},
		{"Lætitia", "laetitia"}, {"señorita", "senorita"}, {"naïveté", "naivete"}, {"Louÿs", "louys"}, {"façonnier", "faconnier"},
	} {
		words := [2]string{}
		for i, text := range pair {
			for _, w := range french.Analyzer.Analyze(nil, []byte(text)) {
				words[i] += string(w.Word) + " "
			}
		}
		if words[0] != words[1] {
			t.Errorf("%q gives %s, and %q gives %s", pair[0], words[0], pair[1], words[1])
		}
	}
}

// Someone who types an English word sees it all the way too.
func TestEnglishComplete(t *testing.T) {
	complete := english.Analyzer.(analysis.Completer).Complete
	for _, word := range strings.Fields(`running hopping adding watches limited organizations operational configuration availability availably
		capabilities validating operator successfully management environmental consistency references readiness anonymously automatically
		weekly recursively happiness securities biologist technologies utilized watchmaker's dependencies stainless café`) {
		found := english.Analyzer.Analyze(nil, []byte(word))
		whole := found[0].Word
		letters := []rune(word)
		for n := 2; n <= len(letters); n++ {
			prefix, others := complete([]byte(string(letters[:n])))
			if !strings.HasPrefix(string(whole), string(prefix)) && !slices.ContainsFunc(others, func(o []byte) bool { return string(o) == string(whole) }) {
				t.Errorf("%s does not become %s: %q or %q", string(letters[:n]), whole, prefix, others)
			}
		}
	}
}

// Someone who types a French word sees it all the way, though the index has only
// what is left of it.
func TestFrenchComplete(t *testing.T) {
	complete := french.Analyzer.(analysis.Completer).Complete
	for _, word := range strings.Fields(`engagement horlogerie investissement avertissement appelle applicatrice modificateur
		directrice vendeuse vendeur creative nouveaux chevaux joaillier couturière professionnelle mécanique organisation
		décoration composition vraiment complète petitesse patinage individualisation l'horlogerie d'investissement cloître
		montres bijoux boutique responsable`) {
		found := french.Analyzer.Analyze(nil, []byte(word))
		whole := string(found[len(found)-1].Word)
		letters := []rune(word)
		first := 3 + strings.Index(word, "'") + 1
		for n := first; n <= len(letters); n++ {
			prefix, others := complete([]byte(string(letters[:n])))
			ok := strings.HasPrefix(whole, string(prefix))
			for _, o := range others {
				ok = ok || string(o) == whole
			}
			if !ok {
				t.Errorf("%s does not become %s: %q or %q", string(letters[:n]), whole, prefix, others)
			}
		}
	}
}

func TestWords(t *testing.T) {
	text := "The CPUCard's foo.bar, l'été — 3.5 東京!"
	var got []string
	for start, end := range analysis.Words([]byte(text)) {
		got = append(got, text[start:end])
	}
	if want := []string{"The", "CPUCard's", "foo.bar", "l'été", "3.5", "東", "京"}; !slices.Equal(got, want) {
		t.Errorf("%q, not %q", got, want)
	}
	if n := testing.AllocsPerRun(10, func() {
		for range analysis.Words([]byte("steel")) {
		}
	}); n > 1 {
		t.Errorf("%v allocations", n)
	}
	for range analysis.Words([]byte(text)) {
		break // which must stop it
	}
}

var bySnowball = []analysis.Analyzer{
	arabic.Analyzer, armenian.Analyzer, basque.Analyzer, catalan.Analyzer, czech.Analyzer, danish.Analyzer,
	dutch.Analyzer, esperanto.Analyzer, estonian.Analyzer, finnish.Analyzer, greek.Analyzer, hindi.Analyzer,
	hungarian.Analyzer, indonesian.Analyzer, irish.Analyzer, lithuanian.Analyzer, nepali.Analyzer, norwegian.Analyzer,
	persian.Analyzer, polish.Analyzer, portuguese.Analyzer, romanian.Analyzer, russian.Analyzer, serbian.Analyzer,
	sesotho.Analyzer, swedish.Analyzer, tamil.Analyzer, turkish.Analyzer, ukrainian.Analyzer, yiddish.Analyzer,
}
