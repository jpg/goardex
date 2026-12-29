// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/rank"
)

var (
	fAt    = goardex.Point("at")
	fShops = goardex.Point("shops")

	geneva = goardex.LatLon{Lat: 46.2044, Lon: 6.1432}
	suva   = goardex.LatLon{Lat: -18.1416, Lon: 178.4419} // near the 180th meridian
)

func kept(degrees float64) float64 { return math.Round(degrees*1e7) / 1e7 }

func randomPlace(r *rand.Rand) goardex.LatLon {
	center := []goardex.LatLon{geneva, geneva, suva, {Lat: 89.9, Lon: 10}, {Lat: -89.9}, {}}[r.IntN(6)]
	spread := []float64{0.05, 1, 20}[r.IntN(3)]
	p := goardex.LatLon{Lat: center.Lat + r.NormFloat64()*spread, Lon: center.Lon + r.NormFloat64()*spread*3}
	switch r.IntN(12) {
	case 0:
		p = goardex.LatLon{Lat: 180*r.Float64() - 90, Lon: 360*r.Float64() - 180}
	case 1:
		p = center
	case 2:
		p.Lat = 90
	}
	for p.Lon >= 180 {
		p.Lon -= 360
	}
	for p.Lon < -180 {
		p.Lon += 360
	}
	return goardex.LatLon{Lat: kept(max(-90, min(90, p.Lat))), Lon: kept(p.Lon)}
}

// apart is a distance worked out in another way: from the straight line through the
// Earth between two places.
func apart(a, b goardex.LatLon) float64 {
	at := func(p goardex.LatLon) [3]float64 {
		lat, lon := p.Lat*math.Pi/180, p.Lon*math.Pi/180
		return [3]float64{math.Cos(lat) * math.Cos(lon), math.Cos(lat) * math.Sin(lon), math.Sin(lat)}
	}
	u, v := at(a), at(b)
	line := math.Hypot(math.Hypot(u[0]-v[0], u[1]-v[1]), u[2]-v[2])
	return 2 * 6371008.8 * math.Asin(min(1, line/2))
}

// away is how far the nearest of the places is, or +Inf if there are none.
func away(places []goardex.LatLon, from goardex.LatLon) float64 {
	nearest := math.Inf(1)
	for _, p := range places {
		nearest = min(nearest, apart(p, from))
	}
	return nearest
}

// pointField chooses a field, and how the scanner reads it.
func (g *generator) pointField() (goardex.PointField, func(*record) []goardex.LatLon) {
	if g.IntN(2) == 0 {
		return fAt, func(d *record) []goardex.LatLon { return d.at }
	}
	return fShops, func(d *record) []goardex.LatLon { return d.shops }
}

func (g *generator) area() scanFilter {
	f, get := g.pointField()
	p := randomPlace(g.Rand)
	switch g.IntN(5) {
	case 0:
		return scanFilter{f.Has(), func(d *record) bool { return get(d) != nil }, "has " + f.Name()}
	case 1, 2:
		q := randomPlace(g.Rand)
		if p.Lat > q.Lat {
			p.Lat, q.Lat = q.Lat, p.Lat
		}
		return scanFilter{f.Box(p, q), func(d *record) bool {
			return anyOf(get(d), func(x goardex.LatLon) bool {
				across := x.Lon >= p.Lon && x.Lon <= q.Lon
				if p.Lon > q.Lon {
					across = x.Lon >= p.Lon || x.Lon <= q.Lon
				}
				return x.Lat >= p.Lat && x.Lat <= q.Lat && across
			})
		}, fmt.Sprintf("%s from %v to %v", f.Name(), p, q)}
	}
	metres := math.Exp(g.Float64() * math.Log(2.1e7)) // up to everywhere
	return scanFilter{f.Within(metres, p), func(d *record) bool { return away(get(d), p) <= metres },
		fmt.Sprintf("%s within %v of %v", f.Name(), metres, p)}
}

func (g *generator) awaySignal() scanSignal {
	f, get := g.pointField()
	p, scale, to, offset, missing := randomPlace(g.Rand), 1+g.Float64()*1e6, 0.1+0.8*g.Float64(), g.Float64()*1e5, g.Float64()
	shape := g.IntN(3)
	s := []func(goardex.DecayField[goardex.LatLon, float64], goardex.LatLon, float64) rank.Decay[float64]{
		rank.Gauss[goardex.LatLon, float64], rank.Exp[goardex.LatLon, float64], rank.Linear[goardex.LatLon, float64],
	}[shape](f, p, scale)
	return scanSignal{s.To(to).Offset(offset).Missing(missing), func(d *record, _, _ float64) float64 {
		if get(d) == nil {
			return missing
		}
		x := max(0, away(get(d), p)-offset) / scale
		return []float64{math.Exp(math.Log(to) * x * x), math.Exp(math.Log(to) * x), max(0, 1-(1-to)*x)}[shape]
	}, fmt.Sprintf("%s decay %d from %v", f.Name(), shape, p), true}
}

// nearestOf measures as goardex does, because many places are equally far from a pole
// but for the last digit.
func nearestOf(places []goardex.LatLon, from goardex.LatLon) float64 {
	nearest := math.Inf(1)
	for _, p := range places {
		nearest = min(nearest, from.Distance(p))
	}
	return nearest
}

func (g *generator) nearest() scanOrder {
	f, get := g.pointField()
	p := randomPlace(g.Rand)
	return scanOrder{f.Nearest(p), func(a, b *record) int {
		return cmp.Compare(nearestOf(get(a), p), nearestOf(get(b), p))
	}, fmt.Sprintf("nearest %s to %v", f.Name(), p)}
}

func places(t *testing.T, all ...[]goardex.LatLon) *goardex.Index {
	t.Helper()
	b, err := goardex.NewBuilder(fAt)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all {
		if err := b.Add(fAt.Value(p...)); err != nil {
			t.Fatal(err)
		}
	}
	var file bytes.Buffer
	if _, err := b.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	ix := open(t, file.Bytes())
	if err := ix.Verify(); err != nil {
		t.Fatal(err)
	}
	return ix
}

func one(lat, lon float64) []goardex.LatLon { return []goardex.LatLon{{Lat: lat, Lon: lon}} }

func TestAreas(t *testing.T) {
	at := func(lat, lon float64) goardex.LatLon { return goardex.LatLon{Lat: lat, Lon: lon} }
	ix := places(t,
		one(46.2044, 6.1432),    // 0 Geneva
		one(46.5197, 6.6323),    // 1 Lausanne, 51 km from Geneva
		one(0, 180), one(0, -1), // 2, 3
		one(90, 45), one(-90, 0), // 4, 5
		nil,       // 6
		one(0, 0), // 7, as a missing value is stored
		[]goardex.LatLon{at(10, 10), at(-10, 20)}, // 8
	)
	for _, c := range []struct {
		name string
		f    goardex.Filter
		want []uint32
	}{
		{"a circle", fAt.Within(60_000, geneva), []uint32{0, 1}},
		{"a smaller one", fAt.Within(50_000, geneva), []uint32{0}},
		{"no distance at all", fAt.Within(0, geneva), []uint32{0}},
		{"exactly as far as", fAt.Within(geneva.Distance(at(46.5197, 6.6323)), geneva), []uint32{0, 1}},
		{"not quite so far", fAt.Within(math.Nextafter(geneva.Distance(at(46.5197, 6.6323)), 0), geneva), []uint32{0}},
		{"everywhere", fAt.Within(20_015_115, geneva), []uint32{0, 1, 2, 3, 4, 5, 7, 8}},
		{"farther than everywhere", fAt.Within(1e300, geneva), []uint32{0, 1, 2, 3, 4, 5, 7, 8}},
		{"around a pole", fAt.Within(1000, at(90, -100)), []uint32{4}},
		{"with a pole in it", fAt.Within(200_000, at(89, -100)), []uint32{4}},
		{"across the 180th meridian", fAt.Within(200_000, at(0, 179)), []uint32{2}},
		{"half the way round", fAt.Within(10_007_558+111_196, at(0, 90)), []uint32{0, 1, 2, 3, 4, 5, 7, 8}},
		{"a box", fAt.Box(at(46, 6), at(47, 7)), []uint32{0, 1}},
		{"its edges", fAt.Box(at(46.2044, 6.1432), at(46.2044, 6.1432)), []uint32{0}},
		{"a box across the 180th meridian", fAt.Box(at(-1, 179), at(1, -1)), []uint32{2, 3}},
		{"up to 180", fAt.Box(at(-1, 170), at(1, 180)), []uint32{2}},
		{"every longitude", fAt.Box(at(-1, -180), at(1, 180)), []uint32{2, 3, 7}},
		{"every longitude, from elsewhere", fAt.Box(at(-1, 10), at(1, 370)), []uint32{2, 3, 7}},
		{"another way to say it", fAt.Box(at(-1, 358), at(1, 361)), []uint32{3, 7}},
		{"two places, each half right", fAt.Box(at(5, 15), at(15, 25)), nil},
		{"the second of two places", fAt.Box(at(-15, 15), at(-5, 25)), []uint32{8}},
		{"not in a circle", goardex.Not(fAt.Within(60_000, geneva)), []uint32{2, 3, 4, 5, 6, 7, 8}},
	} {
		got, err := ix.NewSearcher().Matches(t.Context(), nil, goardex.Query{}, c.f)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !slices.Equal(slices.Collect(got.All()), c.want) {
			t.Errorf("%s: %v, want %v", c.name, slices.Collect(got.All()), c.want)
		}
	}
}

func TestPlaces(t *testing.T) {
	ix := places(t, []goardex.LatLon{{Lat: 1, Lon: 5}, {Lat: 1, Lon: -5}, {Lat: -1, Lon: 9}, {Lat: 1, Lon: 365}}, nil, one(12.34567894, -190), one(-0.00000005, 179.99999999))
	column, err := fAt.Column(ix)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(slices.Collect(column.All(0))); got != "[{-1 9} {1 -5} {1 5}]" {
		t.Error(got)
	}
	if p, ok := column.At(1); ok {
		t.Error("a place", p)
	}
	if p, _ := column.At(2); p != (goardex.LatLon{Lat: 12.3456789, Lon: 170}) {
		t.Error(p)
	}
	if p, _ := column.At(3); p != (goardex.LatLon{Lat: -0.0000001, Lon: -180}) {
		t.Error(p)
	}
	if got := ix.Fields()[0]; got.Type != "point" || got.Docs != 3 {
		t.Errorf("%+v", got)
	}
}

func TestDistance(t *testing.T) {
	paris := goardex.LatLon{Lat: 48.8566, Lon: 2.3522}
	if d := geneva.Distance(paris); math.Abs(d-410_000) > 1000 || d != paris.Distance(geneva) {
		t.Error(d)
	}
	r := rand.New(rand.NewPCG(4, 4))
	for range 10000 {
		a, b := randomPlace(r), randomPlace(r)
		// Both ways are less exact for places nearly opposite each other.
		if d, want := a.Distance(b), apart(a, b); math.Abs(d-want) > 1e-6 && (want < 1.99e7 || math.Abs(d-want) > 1) {
			t.Fatalf("from %v to %v is %v, want %v", a, b, d, want)
		}
	}
	if d := geneva.Distance(goardex.LatLon{Lat: 91}); d == d {
		t.Error(d)
	}
	if d := (goardex.LatLon{Lon: math.Inf(1)}).Distance(geneva); d == d {
		t.Error(d)
	}
}

func TestPointErrors(t *testing.T) {
	b, err := goardex.NewBuilder(fAt)
	if err != nil {
		t.Fatal(err)
	}
	nan := math.NaN()
	for _, p := range []goardex.LatLon{{Lat: 90.1}, {Lat: -91}, {Lat: nan}, {Lon: nan}, {Lon: math.Inf(-1)}} {
		if err := b.Add(fAt.Value(geneva, p, geneva)); err == nil || !strings.Contains(err.Error(), "no place has") {
			t.Errorf("%v: %v", p, err)
		}
	}
	ix := places(t, one(1, 2))
	bad := goardex.LatLon{Lat: 91}
	for want, r := range map[string]goardex.Request{
		"no place has latitude 91":      {Filter: fAt.Within(1, bad)},
		"no place has latitude 91 ":     {Filter: fAt.Box(bad, geneva)},
		"no place has latitude 91 and":  {Filter: fAt.Box(geneva, bad)},
		"no place has latitude 91 and ": {Rank: rank.Gauss(fAt, bad, 1)},
		"no place has":                  {Sort: []goardex.Order{fAt.Nearest(bad)}},
		"a distance of -1 metres":       {Filter: fAt.Within(-1, geneva)},
		"a distance of NaN metres":      {Filter: fAt.Within(nan, geneva)},
		"a distance of +Inf metres":     {Filter: fAt.Within(math.Inf(1), geneva)},
		"its south at 46.2044":          {Filter: fAt.Box(geneva, suva)},
		"has no sides":                  {Rank: rank.Exp(fAt, geneva, 1).OneSided()},
		"the scale of a decay":          {Rank: rank.Linear(fAt, geneva, 0)},
		"no such field":                 {Filter: fShops.Within(1, geneva)},
	} {
		if _, err := ix.Search(t.Context(), r); err == nil || !strings.Contains(err.Error(), strings.TrimSpace(want)) {
			t.Errorf("%v, want %s", err, want)
		}
	}
}

func TestNearest(t *testing.T) {
	ix := places(t, one(0, 3), nil, one(0, -1), []goardex.LatLon{{Lat: 50, Lon: 50}, {Lat: 0, Lon: 2}}, one(0, 0), nil)
	res, err := ix.Search(t.Context(), goardex.Request{Sort: []goardex.Order{fAt.Nearest(goardex.LatLon{Lat: 0, Lon: 0.1})}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []goardex.Doc
	for _, h := range res.Hits {
		got = append(got, h.Doc)
	}
	if !slices.Equal(got, []goardex.Doc{4, 2, 3, 0, 1, 5}) {
		t.Error(got)
	}
}
