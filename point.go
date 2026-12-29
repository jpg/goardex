// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"math"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/globe"
)

// LatLon is a place on Earth, in degrees. North and east are positive.
type LatLon struct{ Lat, Lon float64 }

func (p LatLon) place() (globe.Place, error) { return globe.At(p.Lat, p.Lon) }

// Distance returns how far q is from p in metres, on a sphere with the mean radius
// of the Earth. That is within 0.6 percent of the real distance. It is NaN if either
// is not a place. Searches measure in the same way.
func (p LatLon) Distance(q LatLon) float64 {
	from, err := p.place()
	to, err2 := q.place()
	if err != nil || err2 != nil {
		return math.NaN()
	}
	center := from.Center()
	return center.To(to)
}

// PointField holds places. It keeps them to ten-millionths of a degree, which is
// about a centimetre.
type PointField struct{ name string }

// Point declares a field of places.
func Point(name string) PointField { return PointField{name} }

// Name returns the name that the field was declared with.
func (f PointField) Name() string { return f.name }

// A search uses the nearest of several places, so nobody has to choose one.
func (f PointField) spec() spec { return spec{name: f.name, kind: pointKind, pick: pickSmallest} }

func (PointField) apart(LatLon, float64) {}

// Value holds one place or several. A latitude is from -90 to 90. A longitude can be
// any number of degrees, and 190 is the same as -170.
func (f PointField) Value(places ...LatLon) Value {
	v := Value{spec: f.spec(), set: len(places) > 0}
	for _, p := range places {
		n, err := toNumber(p)
		if err != nil {
			v.err = err
		}
		v.numbers = append(v.numbers, n)
	}
	return v
}

// Within admits the documents with a place up to this many metres from p.
func (f PointField) Within(metres float64, p LatLon) Filter {
	center, err := p.place()
	var a globe.Area
	if err == nil {
		a, err = globe.Circle(center, metres)
	}
	return f.in(a, err)
}

// Box admits the documents with a place between two corners. If the west is a
// greater longitude than the east, the box goes across the 180th meridian.
func (f PointField) Box(southWest, northEast LatLon) Filter {
	return f.in(globe.Box(southWest.Lat, southWest.Lon, northEast.Lat, northEast.Lon))
}

func (f PointField) in(a globe.Area, err error) Filter {
	return Filter{&filterNode{op: areaOp, field: f, area: &a, low: limit{err: err}}}
}

// Has admits the documents with a place.
func (f PointField) Has() Filter { return hasFilter(f) }

// Nearest puts the documents nearest to p first.
func (f PointField) Nearest(p LatLon) Order { return Order{field: f, near: &p} }

// Column reads documents' places. Those of one document are in order of latitude,
// then longitude.
func (f PointField) Column(ix *Index) (Column[LatLon], error) {
	return numberColumn(ix, f, fromNumber[LatLon])
}

func (n number) place() globe.Place { return globe.Unpack(uint64(n.i)) }

// distance returns how far a document's nearest place is, or +Inf if it has none.
func (c *column) distance(from *globe.Center, doc uint32) float64 {
	nearest := math.Inf(1)
	for lo, hi := c.find(doc); lo < hi; lo++ {
		nearest = min(nearest, from.To(globe.Unpack(c.values.at(lo))))
	}
	return nearest
}

// inside finds the documents in among with a place in an area.
func (m *matcher) inside(n *filterNode, among *goaring.Bitmap) (*goaring.Bitmap, error) {
	fd, err := m.ix.use(n.field.spec())
	if err != nil {
		return nil, err
	}
	if n.low.err != nil {
		return nil, fieldError(fd, n.low.err)
	}
	m.clearBits()
	c, a := fd.column, n.area
	if among == m.ix.all && c.offsets.w == 0 {
		// Most places are too far north or south, so that is worth a quick look.
		south, high := uint32(a.South), uint32(a.North)-uint32(a.South)
		for d := range int(m.ix.n) {
			if v := c.values.at(d); uint32(v)-south <= high && a.Has(globe.Unpack(v)) {
				m.bits[d>>6] |= 1 << (d & 63)
			}
		}
	} else {
		m.mark(c, among, func(v uint64) bool { return a.Has(globe.Unpack(v)) })
	}
	set := m.fromBits()
	if fd.present != nil {
		set = m.and(set, fd.present)
	}
	return set, nil
}
