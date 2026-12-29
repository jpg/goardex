// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"iter"
	"os"
	"strconv"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/goarbell"
	"github.com/jpg/goardex/goarbell/internal/compare/race/data"
)

var (
	city       = goardex.Keyword("city")
	brand      = goardex.Keyword("brand")
	contract   = goardex.Keyword("contract")
	seniority  = goardex.Keyword("seniority")
	department = goardex.Keyword("department")
	category   = goardex.Keyword("category")
	pay        = goardex.Int64("pay")
	text       = goardex.Text("text", whitespace.Analyzer)
)

func buildGoarbell(wishes, index string) error {
	b, err := goarbell.NewBuilder(city, brand, contract, seniority, department, category, pay, text)
	if err != nil {
		return err
	}
	err = data.Each(wishes, func(n int, w data.Wish) error {
		var all []goardex.Filter
		in := func(f goardex.KeywordField, values []string) {
			if len(values) > 0 {
				all = append(all, f.In(values...))
			}
		}
		in(city, w.City)
		in(brand, w.Brand)
		in(contract, w.Contract)
		in(seniority, w.Seniority)
		in(department, w.Department)
		in(category, w.Category)
		if len(w.NotBrand) > 0 {
			all = append(all, goardex.Not(brand.In(w.NotBrand...)))
		}
		if w.Pay > 0 {
			all = append(all, goardex.Or(pay.From(w.Pay), goardex.Not(pay.Has())))
		}
		for _, word := range w.Words {
			all = append(all, text.Match(word).Filter())
		}
		return b.Set(strconv.Itoa(n), goardex.And(all...))
	})
	if err != nil {
		return err
	}
	f, err := os.Create(index)
	if err != nil {
		return err
	}
	_, err = b.WriteTo(f)
	return errors.Join(err, f.Close())
}

func openGoarbell(index string) (func(data.Item) (iter.Seq[uint32], error), error) {
	file, err := os.ReadFile(index)
	if err != nil {
		return nil, err
	}
	ix, err := goarbell.Open(file)
	if err != nil {
		return nil, err
	}
	var dst goaring.Bitmap
	var item []goardex.Value
	return func(v data.Item) (iter.Seq[uint32], error) {
		item = item[:0]
		if v.Text != "" {
			item = append(item, category.Value(v.Category...), text.Value(v.Text))
		} else {
			item = append(item, city.Value(v.City), brand.Value(v.Brand), contract.Value(v.Contract),
				seniority.Value(v.Seniority), department.Value(v.Department))
		}
		if v.Pay > 0 {
			item = append(item, pay.Value(v.Pay))
		}
		found, err := ix.Match(&dst, item...)
		if err != nil {
			return nil, err
		}
		return found.All(), nil
	}, nil
}
