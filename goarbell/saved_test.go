// SPDX-License-Identifier: Apache-2.0

package goarbell_test

import (
	"bytes"
	"errors"
	"flag"
	"hash/crc32"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/english"
	"github.com/jpg/goardex/goarbell"
)

// This file is what 1.0 writes. Every later version has to read it and find the same
// people, so it never changes once 1.0 is out. If a later version writes something else,
// save its file beside this one. Until 1.0, go test -run TestSaved -save makes it again.
const savedWishes = "testdata/1.0/wishes.goarbell"

var again = flag.Bool("save", false, "write the files in testdata again")

var (
	sTitle = goardex.Text("title", english.Analyzer)
	sBrand = goardex.Keyword("brand")
	sYear  = goardex.Int64("year")
	sPrice = goardex.Float64("price")
	sAdded = goardex.Time("added")
	sSold  = goardex.Bool("sold")
	sPlace = goardex.Point("place")

	savedFields = []goardex.Field{sTitle, sBrand, sYear, sPrice, sAdded, sSold, sPlace}
	savedDay    = time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC)
	geneva      = goardex.LatLon{Lat: 46.2, Lon: 6.15}
	suva        = goardex.LatLon{Lat: -18.1, Lon: 178.4}
)

// savedWish has every kind of question, both ways round.
var savedWish = []struct {
	key    string
	filter goardex.Filter
}{
	{"word", sTitle.Match("watches").Filter()},
	{"words", sTitle.MatchAll("gold watch").Filter()},
	{"removed", sBrand.In("Rolex")},
	{"phrase", sTitle.Phrase("diving watch").Near(1).Filter()},
	{"brand", sBrand.In("Rolex", "Omega")},
	{"other brand", goardex.And(sBrand.Has(), goardex.Not(sBrand.In("Rolex")))},
	{"no brand", goardex.Not(sBrand.Has())},
	{"years", sYear.Range(goardex.Including(int64(-5)), goardex.Including(int64(1960)))},
	{"other years", goardex.Not(sYear.UpTo(1960))},
	{"price", sPrice.Before(-0.5)},
	{"new", sAdded.After(savedDay)},
	{"sold", sSold.Is(true)},
	{"near", sPlace.Within(5000, geneva)},
	{"box", sPlace.Box(goardex.LatLon{Lat: -20, Lon: 170}, goardex.LatLon{Lat: -10, Lon: -170})},
	{"either", goardex.And(goardex.Or(sBrand.In("Heuer"), sYear.From(2000)), sTitle.Match("chronograph").Filter())},
}

var savedItems = []struct {
	want   string
	values []goardex.Value
}{
	{"word, words, brand, other brand, years, price",
		[]goardex.Value{sTitle.Value("A gold watch"), sBrand.Value("Omega"), sYear.Value(1960), sPrice.Value(-1)}},
	{"word, phrase, brand, other years, new, sold, near",
		[]goardex.Value{sTitle.Value("Diving steel watch"), sBrand.Value("Rolex"), sYear.Value(1961), sAdded.Value(savedDay.Add(time.Millisecond)), sSold.Value(true), sPlace.Value(geneva)}},
	{"other brand, other years, box, either",
		[]goardex.Value{sTitle.Value("Racing chronographs"), sBrand.Value("Heuer"), sAdded.Value(savedDay), sSold.Value(false), sPlace.Value(suva)}},
	{"no brand, other years", nil},
}

func TestSaved(t *testing.T) {
	b, err := goarbell.NewBuilder(savedFields...)
	for _, w := range savedWish {
		err = errors.Join(err, b.Set(w.key, w.filter))
	}
	b.Remove("removed")
	var fresh bytes.Buffer
	if _, e := b.WriteTo(&fresh); err != nil || e != nil {
		t.Fatal(err, e)
	}
	if *again {
		if err := errors.Join(os.MkdirAll("testdata/1.0", 0o777), os.WriteFile(savedWishes, fresh.Bytes(), 0o666)); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := os.ReadFile(savedWishes)
	if err != nil {
		t.Fatal(err)
	}
	// Drop this once a version writes something else on purpose.
	if !bytes.Equal(saved, fresh.Bytes()) {
		t.Error("Goarbell now writes another file for the same wishes")
	}

	// Version 0 is the same but for its number. The checksum is that of the header and
	// the three rows of the section table, with its own place as 0.
	old := slices.Clone(saved)
	old[8] = 0
	copy(old[20:], make([]byte, 4))
	sum := crc32.Checksum(old[:64+3*32], crc32.MakeTable(crc32.Castagnoli))
	copy(old[20:], []byte{byte(sum), byte(sum >> 8), byte(sum >> 16), byte(sum >> 24)})

	for name, data := range map[string][]byte{"version 1": saved, "version 0": old} {
		ix, err := goarbell.Open(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := ix.Check(savedFields...); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		for i, item := range savedItems {
			found, err := ix.Match(nil, item.values...)
			if err != nil {
				t.Fatalf("%s, item %d: %v", name, i, err)
			}
			var who []string
			for w := range found.All() {
				key, err := ix.Key(w)
				if err != nil {
					t.Fatal(err)
				}
				who = append(who, key)
			}
			if got := strings.Join(who, ", "); got != item.want {
				t.Errorf("%s, item %d: %s; want %s", name, i, got, item.want)
			}
		}
	}
}
