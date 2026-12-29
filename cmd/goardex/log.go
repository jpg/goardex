// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"log/slog"

	"github.com/jpg/goardex/cmd/internal/command"
)

// searchLog never writes who searched, and only writes what for if words is set.
type searchLog struct {
	*command.Log
	words bool
}

func newLog(to io.Writer, asJSON, words, quiet bool) *searchLog {
	return &searchLog{command.NewLog(to, asJSON, quiet, "search", "searches"), words}
}

func (l *searchLog) search(q question, e command.Event) {
	filters := q.allFilters()
	if q.words != "" && l.words {
		e.Text += "  \"" + command.Tame(q.words) + "\""
		e.Attributes = append(e.Attributes, slog.String("query", q.words))
	}
	if q.everything && len(filters) == 0 {
		e.Text += "  every page"
	}
	if len(filters) > 0 {
		e.Attributes = append(e.Attributes, slog.Any("filters", filters))
	}
	for _, f := range filters {
		e.Text += "  " + command.Tame(f)
	}
	if q.language != "" {
		e.Text += "  in " + command.Tame(q.language)
		e.Attributes = append(e.Attributes, slog.String("language", q.language))
	}
	if q.site != "" {
		e.Text += "  at " + command.Tame(q.site)
		e.Attributes = append(e.Attributes, slog.String("site", q.site))
	}
	if q.offset > 0 {
		e.Text += "  from " + command.Number(q.offset+1)
		e.Attributes = append(e.Attributes, slog.Int("offset", q.offset))
	}
	l.Request(e)
}
