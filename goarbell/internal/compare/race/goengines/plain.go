// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"iter"
	"os"
	"slices"
	"strings"

	"github.com/jpg/goardex/goarbell/internal/compare/race/data"
)

// buildPlain keeps the wishes as they are.
func buildPlain(wishes, index string) error {
	in, err := os.Open(wishes)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(index)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

// openPlain checks every wish, as a program without an index would.
func openPlain(index string) (func(data.Item) (iter.Seq[uint32], error), error) {
	var wishes []data.Wish
	err := data.Each(index, func(_ int, w data.Wish) error {
		wishes = append(wishes, w)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var found []uint32
	return func(v data.Item) (iter.Seq[uint32], error) {
		words := map[string]bool{}
		for w := range strings.FieldsSeq(v.Text) {
			words[w] = true
		}
		has := func(w string) bool { return words[w] }
		one := func(wanted []string, value string) bool { return len(wanted) == 0 || slices.Contains(wanted, value) }
		found = found[:0]
		for n := range wishes {
			w := &wishes[n]
			if one(w.City, v.City) && one(w.Brand, v.Brand) && one(w.Contract, v.Contract) &&
				one(w.Seniority, v.Seniority) && one(w.Department, v.Department) &&
				(len(w.NotBrand) == 0 || !slices.Contains(w.NotBrand, v.Brand)) &&
				(w.Pay == 0 || v.Pay == 0 || v.Pay >= w.Pay) &&
				!slices.ContainsFunc(w.Words, func(w string) bool { return !has(w) }) &&
				(len(w.Category) == 0 || slices.ContainsFunc(w.Category, func(c string) bool { return slices.Contains(v.Category, c) })) {
				found = append(found, uint32(n))
			}
		}
		return slices.Values(found), nil
	}, nil
}
