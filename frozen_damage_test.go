// SPDX-License-Identifier: Apache-2.0
//go:build goardex_frozen

package goardex

import (
	"errors"
	"testing"
)

func TestFilterRecords(t *testing.T) {
	// Each tag has 50 values, stored as an array. Damage the cookie,
	// dictionary order, declared count, or last document number.
	const start = wordsHeader + 2*wordsRow
	for _, change := range []func(*parts){
		func(p *parts) { p.put(matchesSection, atTag, 0, 0, 1) },
		func(p *parts) { p.put(wordsSection, atTag, start+2, 'z', 1) },
		func(p *parts) { p.put(wordsSection, atTag, start+3, 49, 1) },
		func(p *parts) { p.put(matchesSection, atTag, 16+49*2, 100, 2) },
	} {
		ix, err := Open(rewrite(t, sound(t), change))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ix.PrepareFilters(FrozenPostings); !errors.Is(err, ErrDamaged) {
			t.Fatalf("invalid list accepted: %v", err)
		}
	}
	for _, plan := range []FilterPlan{CachedBitmaps, BitsetResults, FrozenPostings, FrozenBitsets, FrozenMasks} {
		// Key lists always have a single document and stay in the file.
		ix, err := Open(rewrite(t, sound(t), func(p *parts) {
			p.put(wordsSection, atID, wordsHeader+(1+(100+wordsPerBlock-1)/wordsPerBlock)*wordsRow, 1, 1)
		}))
		if err != nil {
			t.Fatal(err)
		}
		p, err := ix.PrepareFilters(plan)
		if err != nil {
			t.Fatal(err)
		}
		s := p.NewSearcher()
		for _, f := range []Filter{dID.In("d1"), And(dTag.In("a"), dID.In("d1")), And(dTag.In("a"), dID.In("d0"))} {
			if _, err := s.Search(t.Context(), Request{Filter: f}); !errors.Is(err, ErrDamaged) {
				t.Errorf("plan %d: %v", plan, err)
			}
		}
	}
	ix, err := Open(rewrite(t, sound(t), func(p *parts) { p.put(matchesSection, atTag, 0, 0, 1) }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ix.PrepareFilters(CachedBitmaps); !errors.Is(err, ErrDamaged) {
		t.Fatal(err)
	}
	p, err := ix.PrepareFilters(BitsetResults)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.NewSearcher().Search(t.Context(), Request{Filter: dTag.In("a")}); !errors.Is(err, ErrDamaged) {
		t.Fatal(err)
	}
}

func TestFilterSingleKey(t *testing.T) {
	ix, err := Open(sound(t))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ix.PrepareFilters(FrozenMasks)
	if err != nil {
		t.Fatal(err)
	}
	s := p.NewSearcher()
	for _, key := range []string{"d0", "d98"} {
		r, err := s.Search(t.Context(), Request{Filter: And(dTag.In("a"), dID.In(key))})
		if err != nil || r.Total != 1 {
			t.Fatalf("got %v, %v", r, err)
		}
	}
}
