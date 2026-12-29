// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/plain"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/internal/inside"
)

func TestFilters(t *testing.T) {
	item := []goardex.Value{
		title.Value(inEnglish, "Diving watches", "in steel"), title.Value(inFrench, ""),
		brand.Value("Rolex", "Tudor"), city.Value(), year.Value(1950, 1990), price.Value(0),
		posted.Value(time.UnixMilli(5).Add(999 * time.Microsecond)), boxed.Value(false),
		shop.Value(places[0], places[4]),
	}
	french := []goardex.Value{title.Value(inEnglish, "Shop manager"), title.Value(inFrench, "Directeur de boutique")}
	steel, moon := title.In(inEnglish).Match("steel"), title.In(inEnglish).Match("moon")
	for _, c := range []struct {
		name string
		f    goardex.Filter
		item []goardex.Value
		want bool
	}{
		{"zero", goardex.Filter{}, item, true},
		{"not zero", goardex.Not(goardex.Filter{}), item, false},
		{"and of nothing", goardex.And(), item, true},
		{"or of nothing", goardex.Or(), item, false},
		{"in", brand.In("Omega", "Tudor"), item, true},
		{"in others", brand.In("Omega", "tudor"), item, false},
		{"in nothing", brand.In(), item, false},
		{"not in nothing", goardex.Not(brand.In()), item, true},
		{"both", goardex.And(brand.In("Rolex"), brand.In("Tudor")), item, true},
		{"one and not another", goardex.And(brand.In("Rolex"), goardex.Not(brand.In("Tudor"))), item, false},
		{"in, missing", city.In("Paris"), item, false},
		{"not in, missing", goardex.Not(city.In("Paris")), item, true},
		{"has", brand.Has(), item, true},
		{"has no values", city.Has(), item, false},
		{"from, exactly", year.From(1990), item, true},
		{"after", year.After(1990), item, false},
		{"up to, exactly", year.UpTo(1950), item, true},
		{"before", year.Before(1950), item, false},
		{"between two values", year.Range(goardex.Including[int64](1960), goardex.Including[int64](1980)), item, false},
		{"two values, each in its own range", goardex.And(year.UpTo(1960), year.From(1980)), item, true},
		{"after the largest", year.After(math.MaxInt64), item, false},
		{"before the smallest", year.Before(math.MinInt64), item, false},
		{"is one number", year.In(1950), item, true},
		{"is another", year.In(1951), item, false},
		{"is one of", year.In(1951, 1949, 1950), item, true},
		{"is none of", year.In(1951, 1949, 1989, 1991), item, false},
		{"not one of", goardex.Not(year.In(1951, 1990)), item, false},
		{"one of no numbers", year.In(), item, false},
		{"not one of no numbers", goardex.Not(year.In()), item, true},
		{"any number", year.Range(goardex.Bound[int64]{}, goardex.Bound[int64]{}), item, true},
		{"zero is not before zero", price.Before(math.Copysign(0, -1)), item, false},
		{"zero is from zero", price.From(math.Copysign(0, -1)), item, true},
		{"times to the millisecond", posted.UpTo(time.UnixMilli(5)), item, true},
		{"is", boxed.Is(false), item, true},
		{"is not", boxed.Is(true), item, false},
		{"another ending", title.In(inEnglish).MatchAll("steel WATCH").Filter(), item, true},
		{"every word", title.In(inEnglish).MatchAll("steel moon").Filter(), item, false},
		{"any word", title.In(inEnglish).Match("steel moon").Filter(), item, true},
		{"no words", title.In(inEnglish).MatchAll("the").Filter(), item, false},
		{"any of no words", title.In(inEnglish).Match("the").Filter(), item, false},
		{"an empty translation", title.Match("steel", inFrench, inEnglish).Filter(), item, true},
		{"at least two of three words", title.MatchAtLeast(2, "steel moon watch", inEnglish).Filter(), item, true},
		{"at least three of them", title.MatchAtLeast(3, "steel moon watch", inEnglish).Filter(), item, false},
		{"any query", goardex.Any(steel, moon).Filter(), item, true},
		{"every query", goardex.All(steel, moon).Filter(), item, false},
		{"an optional query that does not match", steel.Optional(moon).Filter(), item, true},
		{"an optional query that does", steel.Optional(steel).Filter(), item, true},
		{"only the optional query matches", moon.Optional(steel).Filter(), item, false},
		{"not, with an optional query", goardex.Not(steel.Optional(moon).Filter()), item, false},
		{"a phrase", title.Phrase("diving watch", inEnglish).Filter(), item, true},
		{"a phrase the other way round", title.Phrase("watch diving", inEnglish).Filter(), item, false},
		{"a phrase of two values", title.Phrase("watch in steel", inEnglish).Near(1000).Filter(), item, false},
		{"a phrase with other words between", title.Phrase("directeur boutique", inFrench).Filter(), french, false},
		{"a phrase with room for them", title.Phrase("directeur boutique", inFrench).Near(1).Filter(), french, true},
		{"a phrase with any word in one place", title.Phrase("directeur la boutique", inFrench).Filter(), french, true},
		{"not a phrase", goardex.Not(title.Phrase("steel watch", inEnglish).Filter()), item, true},
		{"a phrase of one word", title.Phrase("steel", inEnglish).Filter(), item, true},
		{"a phrase of no words", title.Phrase("the", inEnglish).Near(3).Filter(), item, false},
		{"in a circle", shop.Within(60_000, places[1]), item, true},
		{"not in a circle", shop.Within(40_000, places[1]), item, false},
		{"no place in a circle", shop.Within(3e7, places[1]), french, false},
		{"not in it for want of a place", goardex.Not(shop.Within(3e7, places[1])), french, true},
		{"in a box across the 180th meridian", shop.Box(places[4], places[5]), item, true},
		{"not in the rest of the world", shop.Box(goardex.LatLon{Lat: -18, Lon: -179}, goardex.LatLon{Lat: 0, Lon: 178}), item, false},
		{"has a place", shop.Has(), item, true},
		{"has a language", title.Has(), item, true},
		{"has no French", title.In(inFrench).Has(), item, false},

		{"in French", title.MatchAll("directeur de boutique", inFrench, inEnglish).Filter(), french, true},
		{"not in English if there is French", title.MatchAll("manager", inFrench, inEnglish).Filter(), french, false},
		{"in English first", title.MatchAll("manager", inEnglish, inFrench).Filter(), french, true},
		{"no text", title.Match("manager", inEnglish, inFrench).Filter(), nil, false},
		// French leaves out "de", so the English title need not have it.
		{"a word left out", title.MatchAll("de manager", inFrench, inEnglish).Filter(), french[:1], true},
		{"only words left out", title.MatchAll("de", inFrench, inEnglish).Filter(), []goardex.Value{title.Value(inEnglish, "Chef de Partie")}, true},
		{"an unknown language", title.MatchAll("manager", goardex.Language{Name: "it", Analyzer: plain.Analyzer}, inEnglish).Filter(), french, true},
		{"no known language", title.MatchAll("manager", goardex.Language{Name: "it", Analyzer: plain.Analyzer}).Filter(), french, false},
	} {
		b := newBuilder(t)
		set(t, b, "a", c.f)
		x := b.Index()
		got, err := x.Match(nil, c.item...)
		if err != nil {
			t.Fatal(err)
		}
		if e, _ := x.Explain(0, c.item...); got.Contains(0) != c.want || e.Match != c.want {
			t.Errorf("%s: Match says %v, Explain %+v", c.name, got.Contains(0), e)
		}
	}
}

func TestExplain(t *testing.T) {
	b := newBuilder(t)
	set(t, b, "ann", goardex.And(
		goardex.Or(brand.In("Rolex", "Omega"), goardex.Not(brand.Has())),
		goardex.Not(city.In("Paris")),
		title.In(inEnglish).MatchAll("steel watches").Filter(),
		title.In(inEnglish).Phrase("steel watch").Near(2).Filter(), title.In(inFrench).Phrase("chef de rang").Filter(),
		year.Range(goardex.Including[int64](1960), goardex.Excluding[int64](1970)), year.From(5), year.UpTo(-7),
		year.Range(goardex.Including[int64](7), goardex.Including[int64](7)), year.After(math.MaxInt64), goardex.Not(year.Range(goardex.Bound[int64]{}, goardex.Bound[int64]{})),
		shop.Within(1500, places[0]), goardex.Not(shop.Box(places[0], places[2])),
		price.From(-2.5), price.UpTo(1e6), posted.From(time.Unix(0, 0)),
	))
	x := b.Index()
	e, err := x.Explain(0, title.Value(inFrench, "Chef de rang"), title.Value(inEnglish, "A watch"), brand.Value("Omega"), city.Value("Paris"), year.Value(1965))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	var list func(e Explanation, indent string)
	list = func(e Explanation, indent string) {
		lines = append(lines, fmt.Sprint(indent, e.Match, " ", e.Name))
		for _, p := range e.Parts {
			list(p, indent+"  ")
		}
	}
	list(*e, "")
	slices.Sort(lines[1:])
	want := []string{
		"false all of",
		`    false not: brand has a value`, `    true brand is "Omega" or "Rolex"`,
		`  false not: city is "Paris"`, `  false not: year is any number`,
		`  false posted is from 1970-01-01T00:00:00Z`,
		`  false price is from -2.5`, `  false price is up to 1e+06`,
		`  false shop is within 1500 metres of 46.2, 6.15`,
		`  false title.en has the phrase "steel watch", with up to 2 more words`,
		`  false title.en has the word "steel"`, `  false title.en has the word "steel"`,
		`  false year is 7`, `  false year is in an empty range`, `  false year is up to -7`,
		`  true any of`, `  true not: shop is in the box from 46.2, 6.15 to 47.4, 8.5`, `  true title.en has the word "watch"`, `  true title.en has the word "watch"`,
		`  true title.fr has the phrase "chef … rang"`, `  true title.fr has the word "chef"`, `  true title.fr has the word "rang"`,
		`  true year is from 1960 to 1969`, `  true year is from 5`,
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if _, err := x.Explain(1); !errors.Is(err, ErrNoWish) {
		t.Error(err)
	}
	if _, err := x.Explain(0, goardex.Keyword("colour").Value("red")); !errors.Is(err, goardex.ErrField) {
		t.Error(err)
	}
}

// The largest of everything is still allowed.
func TestLimits(t *testing.T) {
	const most = 1<<16 - 1
	long := strings.Repeat("é", most/2) + "x"
	name := goardex.Keyword(strings.Repeat("n", 255))
	b, err := NewBuilder(brand, city, name)
	if err != nil {
		t.Fatal(err)
	}
	var conditions []goardex.Filter
	for i := range maxClauses {
		conditions = append(conditions, brand.In(fmt.Sprint(i)))
	}
	wishes := map[string]goardex.Filter{
		"1000 conditions": goardex.And(conditions...),
		"25 times 40":     goardex.Or(goardex.And(conditions[:25]...), goardex.And(conditions[25:65]...)),
		"a long value":    name.In(long),
		long:              city.In("Paris"),
	}
	for key, f := range wishes {
		set(t, b, key, f)
	}
	for _, x := range []*Index{b.Index(), open(t, save(t, b))} {
		check := func(want string, item ...goardex.Value) {
			t.Helper()
			got, err := x.Match(nil, item...)
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for wish := range got.All() {
				key, err := x.Key(wish)
				if err != nil {
					t.Fatal(err)
				}
				keys = append(keys, key)
			}
			slices.Sort(keys)
			if got := strings.Join(keys, ", "); got != want {
				t.Errorf("%.40q, want %.40q", got, want)
			}
		}
		var every []string
		for i := range maxClauses {
			every = append(every, fmt.Sprint(i))
		}
		check("a long value", name.Value(long))
		check(long, city.Value("Paris"))
		check("25 times 40", brand.Value(every[25:65]...))
		check("1000 conditions, 25 times 40", brand.Value(every...))
	}
}

// Changing one wish must not copy the sets that it is not in.
func TestShared(t *testing.T) {
	b := newBuilder(t)
	set(t, b, "ann", goardex.And(brand.In("u"), year.From(1)))
	set(t, b, "ben", city.In("v"))
	before := b.Index()
	if b.Index() != before {
		t.Error("another Index without a change")
	}
	set(t, b, "ben", city.In("w"))
	after := b.Index()
	kept := 0
	for _, l := range before.layers {
		if slices.Contains(after.layers, l) {
			kept++
		}
	}
	if kept != 2 || after.End() != 2 {
		t.Errorf("%d layers kept, next number %d", kept, after.End())
	}
	if !b.Remove("ben") || b.Remove("ben") {
		t.Error("Remove is wrong about ben")
	}
	set(t, b, "ben", city.In("w"))
	if wish, err := b.Index().Lookup("ben"); wish != 2 || err != nil {
		t.Errorf("ben came back as %d, %v", wish, err)
	}
	for key := range after.wishes() {
		if key != "ann" {
			t.Errorf("%s is before ann", key)
		}
		break
	}
	if _, err := after.Lookup("cleo"); !errors.Is(err, ErrNoWish) {
		t.Error(err)
	}
	if _, err := after.Key(9); !errors.Is(err, ErrNoWish) {
		t.Error(err)
	}
}

// odd is an analyser with a name and version of its choice.
type odd struct {
	analysis.Analyzer
	name    string
	version uint32
}

func (o odd) Name() string    { return o.name }
func (o odd) Version() uint32 { return o.version }

func TestErrors(t *testing.T) {
	has := func(err error, text string) {
		t.Helper()
		if err == nil || !strings.HasPrefix(err.Error(), "goarbell: ") || !strings.Contains(err.Error(), text) {
			t.Errorf("%v does not say %q", err, text)
		}
	}
	for text, fields := range map[string][]goardex.Field{
		"two fields are called":      {goardex.Keyword("a"), goardex.Int64("a")},
		"1 to 255 bytes":             {goardex.Keyword("")},
		"no analyser":                {goardex.Text("a", nil)},
		"not 1 to 255 bytes":         {goardex.Text("a", odd{plain.Analyzer, "", 1})},
		"not declared":               {goardex.Int64Field{}},
		"no languages":               {goardex.Multilingual("a")},
		"both need a name":           {goardex.Multilingual("a", goardex.Language{Name: "", Analyzer: plain.Analyzer})},
		"65536 fields; at most 6553": make([]goardex.Field, 1<<16),
	} {
		for i := range fields {
			if fields[i] == nil {
				fields[i] = goardex.Keyword("a")
			}
		}
		_, err := NewBuilder(fields...)
		has(err, text)
	}

	b := newBuilder(t)
	set(t, b, "ann", brand.In("Rolex"))
	long := strings.Repeat("x", 1<<16)
	deep := goardex.Filter{}
	for i := range 10 {
		deep = goardex.Or(deep, goardex.And(brand.In(fmt.Sprint(i)), city.In(fmt.Sprint(i))))
		if i == 0 {
			deep = goardex.And(brand.In("a"), city.In("a"))
		}
	}
	var wide []goardex.Filter
	for i := range maxClauses + 1 {
		wide = append(wide, brand.In(fmt.Sprint(i)))
	}
	several := func(from, to int) goardex.Filter { return goardex.And(wide[from:to]...) }
	letters := strings.Join(strings.Split("abcdefghijklmno", ""), "x ") + "x"
	colour := goardex.Keyword("colour")
	for text, f := range map[string]goardex.Filter{
		"no such field":                  colour.In("red"),
		"another type: keyword, not in":  goardex.Int64("brand").From(1),
		"another analyser":               goardex.Text("title.en", plain.Analyzer).Match("a").Filter(),
		"field \"title.en\"":             goardex.Text("title.en", nil).Match("a").Filter(),
		"NaN":                            price.From(math.NaN()),
		"NaN is not a value":             price.In(1, math.NaN()),
		"NaN is":                         price.UpTo(math.NaN()),
		"out of range":                   posted.From(time.Unix(math.MaxInt64/2, 0)),
		"65536 bytes":                    goardex.Or(brand.In(long)),
		"make it several wishes":         deep,
		"more than 1000 conditions":      goardex.And(wide...),
		"to more than 1000":              goardex.Or(brand.Has(), several(0, 32), several(40, 72)),
		"more than 1000 cond":            title.In(inEnglish).MatchAtLeast(12, letters).Filter(),
		"cannot name documents":          goardex.Not(goardex.Docs(1)),
		"cannot name doc":                goardex.And(goardex.Bitmap(goaring.Of(1))),
		"cannot ask about":               goardex.Stored("photo").Has(),
		"not finished":                   title.MatchPrefix("wat", inEnglish).Filter(),
		"cannot ask how":                 brand.Prefix("Ro"),
		"look inside words":              title.MatchInside("atch", inEnglish).Filter(),
		"forgive":                        title.Match("wacht", inEnglish).Fuzzy(1).Filter(),
		"field \"title.en\": goardex":    goardex.Text("title.en", nil).Phrase("a").Filter(),
		"from 0 to 1000 more":            title.Phrase("a watch", inEnglish).Near(1001).Filter(),
		"no place has":                   shop.Within(1, goardex.LatLon{Lat: 91}),
		"field \"shop\": goardex: a box": shop.Box(places[0], places[4]),
		"finite":                         title.Match("watch", inEnglish).Weight(-1).Filter(),
		"\"missing\": goardex: no such":  goardex.Not(goardex.Text("missing", english.Analyzer).Match("the").Filter()),
		"\"other\": goardex: no such":    goardex.Text("other", english.Analyzer).Phrase("the").Filter(),
		"another analyser: english ver":  goardex.Not(goardex.Text("title.en", odd{english.Analyzer, "plain", 1}).MatchAll("the").Filter()),
		"wish \"ann\"":                   goardex.And(goardex.Or(colour.Has()), brand.Has()),
	} {
		err := b.Set("ann", f)
		has(err, text)
		if strings.HasPrefix(text, "another analyser") != errors.Is(err, goardex.ErrAnalyzer) && !strings.HasPrefix(text, "field") {
			t.Error(err)
		}
	}
	has(b.Set(long, goardex.Filter{}), "a key of 65536 bytes")
	defer func(n uint64) { mostWishes = n }(mostWishes)
	mostWishes = 1
	has(b.Set("ben", goardex.Filter{}), "too many wishes")

	x := b.Index()
	if wish, err := x.Match(nil, brand.Value("Rolex")); err != nil || wish.Count() != 1 {
		t.Errorf("a wish that was refused changed the one before it: %v", err)
	}
	for text, v := range map[string]goardex.Value{
		"no such field":    colour.Value("red"),
		"another type":     goardex.Int64("brand").Value(1),
		"another analyser": goardex.Text("title.en", odd{english.Analyzer, "english", 99}).Value("a"),
		"NaN":              price.Value(1, math.NaN()),
		"given twice":      brand.Value("Rolex"),
		"65536 bytes":      city.Value("Paris", long, "Rome"),
	} {
		_, err := x.Match(nil, brand.Value(), v)
		has(err, text)
	}
	if wish, err := x.Match(nil, brand.Value("Rolex")); err != nil || wish.Count() != 1 {
		t.Errorf("an error left something behind: %v", err)
	}

	if !x.Has(brand) || !x.Has(title) || x.Has(colour) || x.Has(goardex.Multilingual("a")) ||
		x.Has(goardex.Key("id")) || x.Has(goardex.Vector("meaning", 3)) || x.Has(goardex.Stored("card")) {
		t.Error("Has is wrong")
	}
	if err := x.Check(all...); err != nil {
		t.Error(err)
	}
	has(x.Check(goardex.Multilingual("a")), "goarbell: ")
	has(x.Check(brand, colour, goardex.Int64("city")), "\"colour\": goardex: no such field\ngoarbell: field \"city\": ")
}

func TestFields(t *testing.T) {
	b := newBuilder(t)
	set(t, b, "ann", goardex.And(brand.In("Rolex", "Omega"), year.From(3), year.UpTo(4)))
	set(t, b, "ben", brand.In("Rolex"))
	got := b.Index().Fields()
	var names []string
	for _, f := range got {
		names = append(names, f.Name+" "+f.Type)
	}
	if want := "title.en text, title.fr text, brand keyword, city keyword, year int64, price float64, posted time, boxed bool, shop point"; strings.Join(names, ", ") != want {
		t.Errorf("%q", names)
	}
	if got[0].Analyzer != english.Analyzer.Name() || got[2].Wishes != 2 || got[4].Wishes != 1 || got[4].Size != 32 || got[3].Size != 0 || got[2].Size < 10 {
		t.Errorf("%+v", got)
	}
}

func TestTooComplex(t *testing.T) {
	for _, test := range []struct {
		n      int
		counts []int // of each kid's clauses
		want   int   // clauses, or 0 if there are too many
	}{
		{1, []int{4, 5, 6}, 120},
		{1, []int{32, 33, 1, 1}, 0},
		{1, []int{1, 1, 32, 33}, 0},
		{2, []int{1, 20, 30}, 20 + 30 + 20*30},
		{2, []int{1, 32, 33}, 0},
		{2, []int{1, 1, 32, 33}, 0},
		{2, []int{1, 31, 32}, 0},
		{2, []int{20, 30, 30}, 0},
	} {
		kids := make([][]clause, len(test.counts))
		for i, n := range test.counts {
			for j := range n {
				kids[i] = append(kids[i], clause{{slot: slot{uint16(i), inside.Range, false}, bounds: bounds{inside.Number(j), inside.Number(j)}}})
			}
		}
		got, err := atLeast(test.n, kids)
		if len(got) != test.want || (err != nil) != (test.want == 0) || err != nil && !errors.Is(err, errTooComplex) {
			t.Errorf("at least %d of %v: %d clauses and %v, want %d", test.n, test.counts, len(got), err, test.want)
		}
	}
}

// placing is an analyser that gives the words of a text these positions.
type placing struct {
	analysis.Analyzer
	at []int
}

func (p placing) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	from := len(dst)
	dst = p.Analyzer.Analyze(dst, text)
	for i := range dst[from:] {
		dst[from+i].Position = p.at[i]
	}
	return dst
}

// What Goardex refuses in a text, Goarbell does too, but only positions that it needs.
func TestWrongWords(t *testing.T) {
	item := func(at ...int) goardex.Value {
		return goardex.Text("text", placing{whitespace.Analyzer, at}).Value("red coat red", "coat red")
	}
	for _, phrased := range []bool{false, true} {
		f := goardex.Text("text", whitespace.Analyzer)
		b, err := NewBuilder(f)
		if err != nil {
			t.Fatal(err)
		}
		set(t, b, "ann", f.Match("coat").Filter())
		if phrased {
			set(t, b, "ben", f.Phrase("red coat").Filter())
		}
		x := b.Index()
		for text, v := range map[string]goardex.Value{
			"the position -1":         goardex.Text("text", placing{whitespace.Analyzer, []int{0, -1}}).Value("coat", "red coat"),
			"the position -2":         item(-2, 0, 1),
			"the position 2147483647": goardex.Text("text", placing{whitespace.Analyzer, []int{math.MaxInt32}}).Value("coat", "coat"),
			"twice, or went back":     item(5, 6, 5),
			"the same position twice": item(4, 6, 4),
		} {
			got, err := x.Match(nil, v)
			if !phrased && (err != nil || got.Count() != 1) || phrased && (err == nil || !strings.Contains(err.Error(), text)) {
				t.Errorf("%q, with a phrase %v: %v, %v", text, phrased, got, err)
			}
		}
		if got, err := x.Match(nil, item(0, 3, 1)); err != nil || got.Count() != 1 {
			t.Errorf("%v, %v", got, err)
		}
	}

	f := goardex.Text("text", emptying{whitespace.Analyzer})
	b, err := NewBuilder(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Index().Match(nil, f.Value("a")); err == nil || !strings.Contains(err.Error(), "an empty word") {
		t.Errorf("an empty word: %v", err)
	}
	f = goardex.Text("text", whitespace.Analyzer)
	if b, err = NewBuilder(f); err != nil {
		t.Fatal(err)
	}
	set(t, b, "ann", f.Match("coat").Filter())
	if got, err := b.Index().Match(nil, f.Value(strings.Repeat("x", 1<<16)+" coat")); err != nil || got.Count() != 1 {
		t.Errorf("beside a word that is too long: %v, %v", got, err)
	}
}

// emptying is an analyser that finds words without letters.
type emptying struct{ analysis.Analyzer }

func (emptying) Analyze(dst []analysis.Token, _ []byte) []analysis.Token {
	return append(dst, analysis.Token{})
}

func TestRangeText(t *testing.T) {
	inf := math.Inf(1)
	for want, f := range map[string]goardex.Filter{
		"below 0": price.Before(0), "up to 0": price.UpTo(0), "above 0": price.After(0), "from 0": price.From(0),
		"above 10 and below 20":  price.Range(goardex.Excluding(10.0), goardex.Excluding(20.0)),
		"above 10 to 20":         price.Range(goardex.Excluding(10.0), goardex.Including(20.0)),
		"from 0.1 and below 0.3": price.Range(goardex.Including(0.1), goardex.Excluding(0.3)),
		"from 0.1 to 0.3":        price.Range(goardex.Including(0.1), goardex.Including(0.3)),
		"in an empty range":      price.After(inf), "from +Inf": price.From(inf), "up to -Inf": price.UpTo(-inf), "above -Inf": price.After(-inf),
		"0": price.In(0), "any number": price.Range(goardex.Bound[float64]{}, goardex.Bound[float64]{}),
		"from 1970-01-01T00:00:00.123Z": posted.From(time.UnixMilli(123)),
		"from 1":                        year.After(0), "up to -1": year.Before(0), "from 3 to 4": year.Range(goardex.Excluding[int64](2), goardex.Excluding[int64](5)),
	} {
		b := newBuilder(t)
		set(t, b, "ann", f)
		e, err := b.Index().Explain(0)
		if err != nil {
			t.Fatal(err)
		}
		if _, got, _ := strings.Cut(e.Name, " is "); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for _, f := range []goardex.Filter{price.Before(-inf), price.After(inf)} {
		b := newBuilder(t)
		set(t, b, "ann", f)
		if e, _ := b.Index().Explain(0); e.Name != "price is in an empty range" {
			t.Error(e.Name)
		}
	}
}

// Wishes of very many shapes must not each take memory for everybody else.
func TestManyShapes(t *testing.T) {
	var fields []goardex.Field
	for i := range 13 {
		fields = append(fields, goardex.Keyword(fmt.Sprint(i)))
	}
	b, err := NewBuilder(fields...)
	if err != nil {
		t.Fatal(err)
	}
	const shapes = 1 << 13
	for i := range 2 * shapes {
		var either []goardex.Filter
		for j, f := range fields {
			if i/2>>j&1 == 1 {
				either = append(either, f.(goardex.KeywordField).In("x"))
			}
		}
		set(t, b, strconv.Itoa(i), goardex.Or(either...))
	}
	for i := range shapes {
		b.Remove(strconv.Itoa(2 * i)) // so that nobody has a neighbour
	}
	built := b.Index()
	for name, x := range map[string]*Index{"built": built, "opened": open(t, save(t, b))} {
		size := 0
		for _, l := range x.layers {
			if size += l.asks.MemSize(); l.free != nil {
				size += l.free.MemSize()
			}
		}
		if len(x.layers) != shapes || size > 5e6 { // the most is where the bytes of a file are the wrong way round
			t.Errorf("%s: %d layers take %d bytes", name, len(x.layers), size)
		}
		got, err := x.Match(nil, goardex.Keyword("3").Value("x"))
		if err != nil || got.Count() != shapes/2 {
			t.Errorf("%s: %d wishes, %v", name, got.Count(), err)
		}
	}
}

// A very long text must not make the matches after it slow.
func TestAfterLongText(t *testing.T) {
	f := goardex.Text("text", whitespace.Analyzer)
	b, err := NewBuilder(f)
	if err != nil {
		t.Fatal(err)
	}
	set(t, b, "ann", f.Phrase("a job").Filter())
	x := b.Index()
	match := func(text string, times int) time.Duration {
		start := time.Now()
		for range times {
			if _, err := x.Match(nil, f.Value(text)); err != nil {
				t.Fatal(err)
			}
		}
		return time.Since(start)
	}
	long := strings.Repeat("job ", 300_000)
	before := match("job", 2000)
	match(long, 1)
	if after := match("job", 2000); after > 20*before+500*time.Millisecond {
		t.Errorf("2,000 short texts take %v, and %v after a long one", before, after)
	}
}
