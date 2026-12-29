// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jpg/goardex/cmd/internal/command"
)

const (
	maxAsked = 4000     // bytes after the question mark
	maxPage  = 16 << 20 // bytes in a page
)

const serveHelp = `Says who wants a page, with JSON:

	goarbell serve wishes.goarbell
	curl --json @page.json http://localhost:8080/api/match

The request is one page, in the form that goarbell match reads. The address can have
these, both optional:

	limit     how many wishes to list (all unless you say)
	offset    how many of the first wishes to leave out

A new index can put its wishes in another order. So ask for all of them at once if
there may be one between two requests.

GET /health answers with status 200 while the server is up. The log leaves that out.

After you build a new index over the old one, send the server SIGHUP to read it.
Matching goes on meanwhile, and if the new index is no good, the old one stays:

	pkill -HUP goarbell

It runs until Ctrl-C or SIGTERM, and finishes the requests it has first. To keep
it running, leave that to the system. With systemd:

	[Service]
	ExecStart=/usr/local/bin/goarbell serve /srv/wishes.goarbell
	ExecReload=/bin/kill -HUP $MAINPID
	Restart=always
	DynamicUser=yes

	[Install]
	WantedBy=multi-user.target

Answers name people, so keep the server where only your own programs reach it. The
log has the address of each page and how many want it, and never says who.

With Docker, given a goarbell built with CGO_ENABLED=0:

	FROM scratch
	COPY goarbell wishes.goarbell /
	ENTRYPOINT ["/goarbell", "serve", "-listen", ":8080", "/wishes.goarbell"]
`

func serve(ctx context.Context, c *command.Command, args []string) error {
	return command.Service[book]{
		Open:    openBook,
		Summary: (*book).summary,
		One:     "match",
		Many:    "matches",
		Ask:     "Send pages to http://%s/api/match",
		Handler: handler,
	}.Serve(ctx, c, args)
}

func (b *book) summary() command.Summary {
	n := b.ix.Len()
	return command.Summary{Text: wishesText(n), Attributes: []slog.Attr{slog.Int("wishes", n)}, Bytes: b.size}
}

func wishesText(n int) string { return command.Count(n, "wish", "wishes") }

// handler asks the book that is live when a request comes.
func handler(live func() *book, log *command.Log) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		command.Reply(w, http.StatusOK, health{"ok", live().ix.Len()})
	})
	mux.HandleFunc("POST /api/match", matching(live, log))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		e := command.Event{Outcome: "refused", Status: http.StatusNotFound, Problem: "send a page to POST /api/match"}
		if use := map[string]string{"/health": "GET, HEAD", "/api/match": "POST"}[r.URL.Path]; use != "" {
			e.Status = http.StatusMethodNotAllowed
			w.Header().Set("Allow", use)
		}
		command.Reply(w, e.Status, command.Failure{Error: e.Problem})
		e.Problem += fmt.Sprintf(", not %s %s", command.Tame(r.Method), command.Tame(r.URL.Path))
		log.Request(e)
	})
	return mux
}

func matching(live func() *book, log *command.Log) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		e := command.Event{Outcome: "refused", Status: http.StatusBadRequest}
		refuse := func(err error) {
			e.Problem = err.Error()
			command.Reply(w, e.Status, command.Failure{Error: e.Problem})
			log.Request(e)
		}
		offset, limit, err := parsePart(r.URL.RawQuery)
		if err != nil {
			refuse(err)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPage))
		if tooLong := new(http.MaxBytesError); errors.As(err, &tooLong) {
			e.Status = http.StatusRequestEntityTooLarge
			refuse(fmt.Errorf("a page is at most %d bytes", maxPage))
			return
		} else if err != nil { // it was too slow, or has gone
			e.Status = http.StatusRequestTimeout
			refuse(errors.New("the page did not arrive"))
			return
		}
		var p page
		if err := command.ReadJSON(data, &p); err != nil {
			refuse(err)
			return
		}
		start := time.Now()
		a, err := live().match(p, nil, offset, limit)
		if err != nil {
			refuse(err)
			return
		}
		e = command.Event{Outcome: "found", Status: http.StatusOK, Found: a.Total, Took: time.Since(start)}
		if p.URL != "" {
			e.Text, e.Attributes = "  "+command.Tame(p.URL), []slog.Attr{slog.String("url", p.URL)}
		}
		w.Header().Set("Server-Timing", fmt.Sprintf("match;dur=%.2f", command.Milliseconds(e.Took)))
		if command.Reply(w, e.Status, a) != nil {
			e.Outcome, e.Status = "abandoned", 0
		}
		log.Request(e)
	}
}

type health struct {
	Status string `json:"status"`
	Wishes int    `json:"wishes"`
}

// parsePart reads which of the wishes to list.
func parsePart(raw string) (offset, limit int, err error) {
	if len(raw) > maxAsked {
		return 0, 0, fmt.Errorf("an address is at most %d bytes", maxAsked)
	}
	v, err := url.ParseQuery(raw)
	if err != nil {
		return 0, 0, errors.New("the address is not encoded as it should be")
	}
	limit = everyone
	for name, n := range map[string]*int{"limit": &limit, "offset": &offset} {
		if !v.Has(name) {
			continue
		}
		if *n, err = strconv.Atoi(v.Get(name)); err != nil || *n < 0 {
			return 0, 0, fmt.Errorf("%s must be a whole number, from 0", name)
		}
	}
	return offset, limit, nil
}
