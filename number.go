// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// number is a value of a number, time, bool or point field. Floats use f, and the
// others i. A point is packed into one.
type number struct {
	i int64
	f float64
}

// limit is a [Bound] of any type.
type limit struct {
	value     number
	set, open bool
	err       error
}

var errNaN = errors.New("goardex: NaN is not a value")

func boolNumber(v bool) number {
	if v {
		return number{i: 1}
	}
	return number{}
}

// toNumber takes a value of an [OrderedField] or a [PointField].
func toNumber(v any) (number, error) {
	switch v := v.(type) {
	case int64:
		return number{i: v}, nil
	case float64:
		if v != v {
			return number{}, errNaN
		}
		return number{f: v + 0}, nil // -0 + 0 is 0
	case time.Time:
		if s := v.Unix(); s > math.MaxInt64/1000-1 || s < math.MinInt64/1000+1 {
			return number{}, fmt.Errorf("goardex: time %v is out of range", v)
		}
		return number{i: v.UnixMilli()}, nil
	case LatLon:
		p, err := v.place()
		return number{i: int64(p.Pack())}, err
	}
	return number{}, fmt.Errorf("goardex: value of type %T", v)
}

func fromNumber[T any](n number) T {
	var v T
	switch p := any(&v).(type) {
	case *int64:
		*p = n.i
	case *float64:
		*p = n.f
	case *time.Time:
		*p = time.UnixMilli(n.i).UTC()
	case *LatLon:
		p.Lat, p.Lon = n.place().Degrees()
	}
	return v
}

// toDistance takes a distance between two values of a [DecayField]. Times
// are counted in milliseconds.
func toDistance(v any) (float64, error) {
	switch v := v.(type) {
	case int64:
		return float64(v), nil
	case float64:
		return v, nil
	case time.Duration:
		return float64(v) / float64(time.Millisecond), nil
	}
	return 0, fmt.Errorf("goardex: distance of type %T", v)
}
