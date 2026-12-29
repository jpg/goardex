// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"

	"github.com/jpg/goardex/cmd/internal/lang"
	"github.com/jpg/goardex/highlight"
)

// extract shows where a page has the words.
func (s *site) extract(r *result, p page, h *highlight.Highlighter) {
	l := lang.Of(p.Language)
	r.Heading = h.Mark(title(l).In(l), p.Title)
	r.Extract = h.Extract(content(l).In(l), p.Content)
	has := func(p highlight.Piece) bool { return p.Match }
	if slices.ContainsFunc(r.Extract, has) {
		return
	}
	about := description(l).In(l)
	if r.Extract = h.Extract(about, p.Description); !slices.ContainsFunc(r.Extract, has) {
		r.Extract = h.Mark(about, r.Snippet)
	}
}
