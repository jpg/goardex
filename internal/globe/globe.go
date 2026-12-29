// SPDX-License-Identifier: Apache-2.0

// Package globe has places on Earth, the distances between them, and areas.
package globe

import (
	"errors"
	"fmt"
	"math"
)

const (
	// Radius is that of a sphere with the mean radius of the Earth, in metres.
	Radius = 6_371_008.8

	unit    = 1e7 // to a degree
	quarter = 90 * unit
	half    = 180 * unit
	whole   = 360 * unit
	radians = math.Pi / half // in a unit
)

// Place is a latitude and a longitude, in ten-millionths of a degree. The longitude
// is from -180 degrees up to and without 180.
type Place struct{ Lat, Lon int32 }

// At returns the place nearest to these degrees.
func At(lat, lon float64) (Place, error) {
	if !(lat >= -90 && lat <= 90) || lon-lon != 0 {
		return Place{}, fmt.Errorf("goardex: no place has latitude %v and longitude %v", lat, lon)
	}
	return Place{int32(math.Round(lat * unit)), wrap(int64(math.Round(math.Mod(lon, 360) * unit)))}, nil
}

// wrap brings a longitude into range. It is no more than one turn outside.
func wrap(lon int64) int32 {
	if lon >= half {
		lon -= whole
	} else if lon < -half {
		lon += whole
	}
	return int32(lon)
}

// Degrees returns the latitude and longitude.
func (p Place) Degrees() (lat, lon float64) { return float64(p.Lat) / unit, float64(p.Lon) / unit }

// Valid reports whether both numbers are in range.
func (p Place) Valid() bool {
	return p.Lat >= -quarter && p.Lat <= quarter && p.Lon >= -half && p.Lon < half
}

// Pack returns p as one number, as files have it.
func (p Place) Pack() uint64 { return uint64(uint32(p.Lat)) | uint64(uint32(p.Lon))<<32 }

func Unpack(v uint64) Place { return Place{int32(uint32(v)), int32(uint32(v >> 32))} }

// Center is a place that distances are measured from.
type Center struct {
	Place
	cos float64 // of its latitude
}

func (p Place) Center() Center { return Center{p, p.cos()} }

// cos is the cosine of the latitude, and just 0 at a pole, where longitudes mean nothing.
func (p Place) cos() float64 {
	if p.Lat == quarter || p.Lat == -quarter {
		return 0
	}
	return math.Cos(float64(p.Lat) * radians)
}

// To returns the distance in metres, by the haversine formula.
func (c *Center) To(p Place) float64 {
	a := math.Sin(float64(int64(p.Lat)-int64(c.Lat)) * (radians / 2))
	b := math.Sin(float64(int64(p.Lon)-int64(c.Lon)) * (radians / 2))
	// The conversions keep every machine to the same roundings.
	h := float64(a*a) + float64(float64(c.cos*p.cos())*float64(b*b))
	return 2 * Radius * math.Asin(min(1, math.Sqrt(h)))
}

// Area is a box or a circle. A box whose West is above its East goes across the
// 180th meridian. A circle has the box around it, to pass over most places quickly.
type Area struct {
	South, North, West, East int32

	Circle bool
	Center Center
	Within float64 // metres
}

// Box returns the area between two corners, given in degrees.
func Box(south, west, north, east float64) (Area, error) {
	low, err := At(south, west)
	high, err2 := At(north, east)
	if err = errors.Join(err, err2); err != nil {
		return Area{}, err
	}
	if low.Lat > high.Lat {
		return Area{}, fmt.Errorf("goardex: a box with its south at %v and its north at %v", south, north)
	}
	a := Area{South: low.Lat, North: high.Lat, West: low.Lon, East: high.Lon}
	if math.Round(east*unit)-math.Round(west*unit) >= whole {
		a.West, a.East = -half, half-1
	}
	return a, nil
}

// Circle returns the area up to a distance in metres from a place.
func Circle(p Place, within float64) (Area, error) {
	if !(within >= 0) || math.IsInf(within, 0) {
		return Area{}, fmt.Errorf("goardex: a distance of %v metres", within)
	}
	a := Area{West: -half, East: half - 1, Circle: true, Center: p.Center(), Within: within}
	// The box is a metre too large, so that no rounding makes it too small.
	const more = 100
	angle := within / Radius
	reach := int64(min(math.Ceil(angle/radians), half)) + more
	south, north := int64(p.Lat)-reach, int64(p.Lat)+reach
	a.South, a.North = int32(max(south, -quarter)), int32(min(north, quarter))
	if south <= -quarter || north >= quarter {
		return a, nil // it has a pole, and so every longitude
	}
	wide := int64(math.Ceil(math.Asin(min(1, math.Sin(angle)/a.Center.cos))/radians)) + more
	if wide < half {
		a.West, a.East = wrap(int64(p.Lon)-wide), wrap(int64(p.Lon)+wide)
	}
	return a, nil
}

// Has reports whether a place is in the area or on its edge.
func (a *Area) Has(p Place) bool {
	if p.Lat < a.South || p.Lat > a.North {
		return false
	}
	east, west := p.Lon >= a.West, p.Lon <= a.East
	if a.West <= a.East && !(east && west) || !east && !west {
		return false
	}
	return !a.Circle || a.Center.To(p) <= a.Within
}
