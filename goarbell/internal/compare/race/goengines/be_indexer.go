// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"iter"
	"os"

	be "github.com/echoface/be_indexer/v2"

	"github.com/jpg/goardex/goarbell/internal/compare/race/data"
)

// An item without pay says so in unpaid, as be_indexer's guide advises: a rule that needs
// a field never matches an item without it, and "missing" is a rule of its own.
var beFields = be.Schema{
	"city": {}, "brand": {}, "contract": {}, "seniority": {}, "department": {}, "unpaid": {},
	"pay": {IndexType: be.IndexNameExtendRange, Encoder: be.IndexNameExtendRange},
}

func buildBE(wishes, index string) error {
	var docs []*be.Document
	err := data.Each(wishes, func(n int, w data.Wish) error {
		if len(w.Words) > 0 {
			return errors.New("be_indexer cannot ask for two words")
		}
		rule := func() *be.Conjunction {
			c := be.NewConjunction()
			for name, values := range map[be.FieldName][]string{
				"city": w.City, "brand": w.Brand, "contract": w.Contract, "seniority": w.Seniority, "department": w.Department,
			} {
				if len(values) > 0 {
					c.In(name, values)
				}
			}
			if len(w.NotBrand) > 0 {
				c.NotIn("brand", w.NotBrand)
			}
			return c
		}
		d := be.NewDocument(be.DocID(n))
		if w.Pay > 0 {
			d.AddConjunction(rule().GreaterThan("pay", w.Pay-1), rule().In("unpaid", "yes"))
		} else {
			d.AddConjunction(rule())
		}
		docs = append(docs, d)
		return nil
	})
	if err != nil {
		return err
	}
	f, err := os.Create(index)
	if err != nil {
		return err
	}
	return errors.Join(be.BuildSegment(f, beFields, docs, be.BuildSegmentOptions{}), f.Close())
}

func openBE(index string) (func(data.Item) (iter.Seq[uint32], error), error) {
	reader, err := be.OpenSegmentFile(index, be.OpenSegmentFileOptions{})
	if err != nil {
		return nil, err
	}
	engine, err := be.NewEngine(beFields, []*be.SegmentReader{reader})
	if err != nil {
		return nil, err
	}
	collector := be.NewDocIDCollector()
	return func(v data.Item) (iter.Seq[uint32], error) {
		item := be.Assignments{
			"city": v.City, "brand": v.Brand, "contract": v.Contract, "seniority": v.Seniority, "department": v.Department,
		}
		if v.Pay > 0 {
			item["pay"] = v.Pay
		} else {
			item["unpaid"] = "yes"
		}
		collector.Reset()
		if err := engine.RetrieveWithCollector(item, collector); err != nil {
			return nil, err
		}
		return func(yield func(uint32) bool) {
			collector.Bitmap().ForEach(func(id be.DocID) { yield(uint32(id)) })
		}, nil
	}, nil
}
