// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jpg/goardex"
)

// In finds the same as an Or of single values does, for numbers near each other and far
// apart, with one value for each document or several, and among few documents or all.
func TestNumbersIn(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	near, far, several, real, when := goardex.Int64("near"), goardex.Int64("far"), goardex.Int64("several"), goardex.Float64("real"), goardex.Time("when")
	few := goardex.Bool("few")
	b, err := goardex.NewBuilder(near, far, several, real, when, few)
	if err != nil {
		t.Fatal(err)
	}
	fars := []int64{math.MinInt64, math.MaxInt64, 0, -1, 1 << 40}
	for len(fars) < 300 {
		fars = append(fars, int64(r.Uint64()))
	}
	pick := func() int64 { return fars[r.IntN(len(fars))] }
	epoch := time.UnixMilli(1_700_000_000_000)
	for i := range 1000 {
		values := []goardex.Value{few.Value(i%50 == 0)}
		if i%7 != 0 {
			values = append(values, near.Value(int64(r.IntN(3000))-1000), far.Value(pick()), several.Value(pick(), pick(), pick()),
				real.Value(float64(r.IntN(40))/4-5), when.Value(epoch.Add(time.Duration(r.IntN(500))*time.Hour)))
		}
		if err := b.Add(values...); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	if _, err := b.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	ix, err := goardex.Open([]byte(out.String()))
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	check := func(name string, in goardex.Filter, each []goardex.Filter) {
		t.Helper()
		for _, also := range []goardex.Filter{{}, few.Is(true)} {
			got, err := ix.NewSearcher().Matches(t.Context(), nil, goardex.Query{}, goardex.And(in, also))
			if err != nil {
				t.Fatal(err)
			}
			want, err := ix.NewSearcher().Matches(t.Context(), nil, goardex.Query{}, goardex.And(goardex.Or(each...), also))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(slices.Collect(got.All()), slices.Collect(want.All())) {
				t.Fatalf("%s: %d documents, not %d", name, got.Count(), want.Count())
			}
			found += int(got.Count())
		}
	}
	for _, n := range []int{0, 1, 2, 3, 20, 200} {
		for range 10 {
			var a, c []int64
			var x []float64
			var w []time.Time
			for range n {
				a, c = append(a, int64(r.IntN(3400))-1200), append(c, pick())
				x = append(x, float64(r.IntN(40))/4-5)
				w = append(w, epoch.Add(time.Duration(r.IntN(500))*time.Hour+time.Microsecond)) // the index has milliseconds
			}
			check(fmt.Sprint("near ", a), near.In(a...), single(near, a))
			check(fmt.Sprint("far ", c), far.In(c...), single(far, c))
			check(fmt.Sprint("several ", c), several.In(c...), single(several, c))
			check(fmt.Sprint("real ", x), real.In(x...), single(real, x))
			check(fmt.Sprint("when ", w), when.In(w...), single(when, w))
		}
	}
	check("side by side", near.In(3, 5, 4, 4), single(near, []int64{3, 4, 5}))
	check("minus zero", real.In(math.Copysign(0, -1), 90), single(real, []float64{0}))
	if found < 1000 {
		t.Errorf("only %d documents found", found)
	}

	for name, f := range map[string]goardex.Filter{"one": real.In(math.NaN()), "among others": real.In(1, math.NaN(), 2)} {
		if _, err := ix.NewSearcher().Count(t.Context(), goardex.Query{}, f); err == nil || !strings.Contains(err.Error(), `field "real"`) {
			t.Errorf("NaN, %s: %v", name, err)
		}
	}
	for _, f := range []goardex.Filter{goardex.Int64("other").In(), goardex.Int64("other").In(1, 2)} {
		if _, err := ix.NewSearcher().Count(t.Context(), goardex.Query{}, f); !errors.Is(err, goardex.ErrField) {
			t.Error(err)
		}
	}
}

func single[T comparable, S any](f goardex.OrderedField[T, S], values []T) []goardex.Filter {
	var each []goardex.Filter
	for _, v := range values {
		each = append(each, f.Range(goardex.Including(v), goardex.Including(v)))
	}
	return each
}
