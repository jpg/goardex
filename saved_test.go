// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/analysis/french"
	"github.com/jpg/goardex/analysis/german"
	"github.com/jpg/goardex/analysis/italian"
	"github.com/jpg/goardex/analysis/plain"
	"github.com/jpg/goardex/analysis/spanish"
	"github.com/jpg/goardex/analysis/standard"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/rank"
)

// The files in testdata/1.0 are what 1.0 writes. Every later version has to read them and
// give the same answers, so they never change once 1.0 is out. If a later version writes
// something else, save its files in a folder of their own and keep these. Until 1.0,
// go test -run TestSaved -save . makes them again.
var save = flag.Bool("save", false, "write the files in testdata again")

const savedFolder = "testdata/1.0"

var (
	sID    = goardex.Key("id")
	sTitle = goardex.Text("title", english.Analyzer).WithPositions().WithParts()
	sNote  = goardex.Text("note", standard.Analyzer)
	sCode  = goardex.Text("code", plain.Analyzer)
	sPath  = goardex.Text("path", whitespace.Analyzer).WithParts()
	sFr    = goardex.Language{Name: "fr", Analyzer: french.Analyzer}
	sDe    = goardex.Language{Name: "de", Analyzer: german.Analyzer}
	sIt    = goardex.Language{Name: "it", Analyzer: italian.Analyzer}
	sEs    = goardex.Language{Name: "es", Analyzer: spanish.Analyzer}
	sBody  = goardex.Multilingual("body", sFr, sDe, sIt, sEs).WithPositions()
	sBrand = goardex.Keyword("brand")
	sTags  = goardex.Keyword("tags")
	sYear  = goardex.Int64("year")
	sSizes = goardex.Int64("sizes")
	sPrice = goardex.Float64("price")
	sAdded = goardex.Time("added")
	sSold  = goardex.Bool("sold")
	sLike  = goardex.Vector("like", 5)
	sSmall = goardex.Vector("small", 5).Compact()
	sPlace = goardex.Point("place")
	sPhoto = goardex.Stored("photo")

	savedFields = []goardex.Field{sID, sTitle, sNote, sCode, sPath, sBody, sBrand, sTags, sYear, sSizes, sPrice, sAdded,
		sSold, sLike, sSmall, sPlace, sPhoto}
	savedDay = time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC)
)

// savedValues is document i. Between them the documents have every type of field, with
// no value, one and several, and every width of number.
func savedValues(i int) []goardex.Value {
	pick := func(from ...string) string { return from[i%len(from)] }
	x := float32(i)
	values := []goardex.Value{
		sID.Value(fmt.Sprintf("w%03d", i*7%200)),
		sTitle.Value(pick("Diving watch in steel", "Gold watches for divers", "Racing chronograph", "A watchmaker's travelling clock", "Dress watch") +
			strings.Repeat(" with dates", i%4)),
		sNote.Value(pick("Révisée à Genève", "ΟΔΟΣ 12", "腕時計 です", "It's running.")),
		sCode.Value(pick("Ref 6239", "ref 5711 1A", "REF 1675")),
		sPath.Value(fmt.Sprintf("Photos/%d/IMG_%04d.jpg", 1950+i%50, i)),
		sBrand.Value(pick("Rolex", "Omega", "Heuer", "Patek Philippe", "Zenith", "")),
		sYear.Value(int64(1900 + i%120)),
	}
	if i%2 == 0 {
		values = append(values, sBody.Value(sFr, pick("Les montres de plongée anciennes", "Des chronographes réparés à l'atelier")),
			sBody.Value(sDe, pick("Alte Taucheruhren aus Häusern", "Größere Uhren")), sSold.Value(i%4 == 0))
	}
	if i%3 == 0 {
		values = append(values, sBody.Value(sIt, "Orologi e gioielli antichi"), sBody.Value(sEs, "Relojes antiguos y joyas", "Dos relojes"),
			sTags.Value(pick("steel", "gold"), pick("diver", "racing", "dress"), "vintage"),
			sSizes.Value(int64(i)<<30, -int64(i), 36), sPhoto.Value([]byte{0, byte(i), 255}))
	}
	if i%5 != 0 {
		values = append(values, sPrice.Value(float64(i*i)/8, -float64(i)), sAdded.Value(savedDay.AddDate(0, 0, -i)),
			sLike.Value([]float32{x / 3, 1, -x / 7, 0.1, x * x}), sSmall.Value([]float32{1, x, 0, -1, 2}),
			sPlace.Value(savedPlaces(i)...))
	}
	return values
}

func savedPlaces(i int) []goardex.LatLon {
	places := []goardex.LatLon{{Lat: 46.2 + float64(i)/100, Lon: 6.15 - float64(i)/50}}
	if i%4 == 1 {
		places = append(places, goardex.LatLon{Lat: -18.1, Lon: 178.4}, goardex.LatLon{Lat: 35.7, Lon: 139.7})
	}
	return places
}

// savedFiles builds the index whole, and in two files.
func savedFiles(t *testing.T) (whole, first, second []byte) {
	t.Helper()
	b, err := goardex.NewBuilder(savedFields...)
	for i := range 200 {
		err = errors.Join(err, b.Add(savedValues(i)...))
	}
	var files [3]bytes.Buffer
	_, e := b.WriteTo(&files[0])
	if err = errors.Join(err, e, b.WriteSplit(&files[1], &files[2], sPhoto, sNote, sLike)); err != nil {
		t.Fatal(err)
	}
	return files[0].Bytes(), files[1].Bytes(), files[2].Bytes()
}

var savedRequests = map[string]goardex.Request{
	"any word":       {Query: sTitle.Match("watches dates")},
	"every word":     {Query: sTitle.MatchAll("diving dates")},
	"phrase":         {Query: sTitle.Phrase("gold watch")},
	"beginning":      {Query: sTitle.MatchPrefix("chronog")},
	"inside":         {Query: sTitle.MatchInside("onograp")},
	"inside a path":  {Query: sPath.MatchInside("G_01")},
	"typing error":   {Query: sTitle.Match("chronogarph").Fuzzy(1)},
	"standard":       {Query: sNote.Match("οδος 時")},
	"plain":          {Query: sCode.Match("REF 1675")},
	"French":         {Query: sBody.In(sFr).Match("montre plongee")},
	"German":         {Query: sBody.In(sDe).Phrase("alte taucheruhr")},
	"Italian":        {Query: sBody.In(sIt).Match("gioiello")},
	"Spanish":        {Query: sBody.In(sEs).MatchAll("relojes joyas")},
	"first language": {Query: sBody.Match("chronographe relojes", sFr, sEs)},
	"keywords":       {Filter: goardex.And(sBrand.In("Rolex", "Heuer"), goardex.Not(sTags.In("gold")))},
	"empty keyword":  {Filter: sBrand.In("")},
	"beginnings":     {Filter: sTags.Prefix("d")},
	"years":          {Filter: sYear.Range(goardex.Including(int64(1910)), goardex.Excluding(int64(1915)))},
	"sizes":          {Filter: sSizes.After(100 << 30)},
	"prices":         {Filter: sPrice.Before(-150.5)},
	"times":          {Filter: sAdded.From(savedDay.AddDate(0, 0, -9))},
	"sold":           {Filter: sSold.Is(true), Sort: []goardex.Order{sAdded.Ascending()}},
	"missing":        {Filter: goardex.Not(goardex.Or(sLike.Has(), sPhoto.Has(), sBody.Has()))},
	"near":           {Filter: sPlace.Within(20_000, goardex.LatLon{Lat: 47, Lon: 4.5}), Sort: []goardex.Order{sPlace.Nearest(goardex.LatLon{Lat: 47, Lon: 4.5})}},
	"box":            {Filter: sPlace.Box(goardex.LatLon{Lat: -20, Lon: 170}, goardex.LatLon{Lat: -10, Lon: -170})},
	"sorted":         {Sort: []goardex.Order{sSizes.Largest().Descending(), sBrand.Ascending(), sPrice.Smallest().Ascending()}},
	"alike":          {Rank: rank.Sum(rank.Similar(sLike, []float32{1, 2, 3, 4, 5}), rank.Similar(sSmall, []float32{5, 4, 3, 2, 1}).Weight(0.5))},
	"ranked": {Query: sTitle.Match("watch"), Rank: rank.Sum(rank.TextOverBest(0), rank.Gauss(sAdded, savedDay, 30*24*time.Hour),
		rank.Lookup(sBrand, map[string]float64{"Zenith": 0.5}, 0))},
}

// savedAnswer is what a request gives. Scores are left out, because a later version may
// round them in another way.
type savedAnswer struct {
	Total int
	Docs  []goardex.Doc
}

func savedAnswers(t *testing.T, ix *goardex.Index) map[string]savedAnswer {
	t.Helper()
	out := map[string]savedAnswer{}
	for name, r := range savedRequests {
		r.Limit = 15
		got, err := ix.Search(t.Context(), r)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		a := savedAnswer{Total: got.Total}
		for _, h := range got.Hits {
			a.Docs = append(a.Docs, h.Doc)
		}
		out[name] = a
	}
	return out
}

// savedContents is every value of the fields that keep them.
func savedContents(t *testing.T, ix *goardex.Index) (out []string) {
	t.Helper()
	add := func(name string, at func(goardex.Doc) string, err error) {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for d := range ix.End() {
			out = append(out, fmt.Sprintf("%s of %d: %s", name, d, at(d)))
		}
	}
	addColumn(ix, add, sID)
	addColumn(ix, add, sBrand)
	addColumn(ix, add, sTags)
	addColumn(ix, add, sYear)
	addColumn(ix, add, sSizes)
	addColumn(ix, add, sPrice)
	addColumn(ix, add, sAdded)
	addColumn(ix, add, sSold)
	addColumn(ix, add, sLike)
	addColumn(ix, add, sSmall)
	addColumn(ix, add, sPlace)
	addColumn(ix, add, sPhoto)
	return out
}

func addColumn[T any](ix *goardex.Index, add func(string, func(goardex.Doc) string, error), f interface {
	goardex.Field
	Column(*goardex.Index) (goardex.Column[T], error)
}) {
	c, err := f.Column(ix)
	add(f.Name(), func(d goardex.Doc) string { return fmt.Sprint(slices.Collect(c.All(d))) }, err)
}

func TestSaved(t *testing.T) {
	whole, first, second := savedFiles(t)
	fresh := map[string][]byte{"whole": whole, "first": first, "second": second}
	name := func(file string) string { return filepath.Join(savedFolder, file) }
	if *save {
		if err := os.MkdirAll(savedFolder, 0o777); err != nil {
			t.Fatal(err)
		}
		answers, err := json.MarshalIndent(savedAnswers(t, open(t, whole)), "", "\t")
		if err != nil {
			t.Fatal(err)
		}
		fresh["answers"] = append(answers, '\n')
		for file, data := range fresh {
			if err := os.WriteFile(name(savedNames[file]), data, 0o666); err != nil {
				t.Fatal(err)
			}
		}
	}
	saved := map[string][]byte{}
	for file, on := range savedNames {
		data, err := os.ReadFile(name(on))
		if err != nil {
			t.Fatal(err)
		}
		saved[file] = data
		// Drop this once a version writes something else on purpose.
		if want := fresh[file]; want != nil && !bytes.Equal(data, want) {
			t.Errorf("%s: Goardex now writes another file for the same documents", on)
		}
	}
	var want map[string]savedAnswer
	if err := json.Unmarshal(saved["answers"], &want); err != nil {
		t.Fatal(err)
	}
	contents := savedContents(t, open(t, whole))

	check := func(which string, ix *goardex.Index) {
		if err := errors.Join(ix.Verify(), ix.Check(savedFields...)); err != nil {
			t.Errorf("%s: %v", which, err)
		}
		if got := savedAnswers(t, ix); !reflect.DeepEqual(got, want) {
			for name := range want {
				if !reflect.DeepEqual(got[name], want[name]) {
					t.Errorf("%s, %s: %v, want %v", which, name, got[name], want[name])
				}
			}
		}
		if !slices.Equal(savedContents(t, ix), contents) {
			t.Errorf("%s: other values", which)
		}
	}
	both, err := open(t, saved["first"]).Join(saved["second"])
	if err != nil {
		t.Fatal(err)
	}
	check("one file", open(t, saved["whole"]))
	check("two files", both)

	// Version 0 is the same but for its number.
	old := slices.Clone(saved["whole"])
	old[8] = 0
	goardex.Reseal(old)
	check("version 0", open(t, old))
}

var savedNames = map[string]string{
	"whole": "index.goardex", "first": "first.goardex", "second": "second.goardex", "answers": "answers.json",
}
