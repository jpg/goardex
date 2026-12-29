// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/jpg/goardex"
)

// Joining files gives the file that one build of the same documents would.
func TestMerge(t *testing.T) {
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(seed, 3))
		c := newSegments(t, r, []int{1, 5, 60, 400}[r.IntN(4)])
		var live [][]goardex.Value
		for i := range c.docs {
			if !c.docs[i].gone {
				live = append(live, c.docs[i].values())
			}
		}
		var got bytes.Buffer
		if err := goardex.Merge(&got, c.ix); err != nil {
			t.Fatal(err)
		}
		if err := open(t, got.Bytes()).Verify(); err != nil {
			t.Fatal(err)
		}
		if want := build(t, allFields, live...); !bytes.Equal(got.Bytes(), want) {
			t.Errorf("seed %d: joining %d documents of %d gives other bytes", seed, len(live), len(c.docs))
		}
	}
}
