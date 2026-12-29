// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jpg/goardex/cmd/internal/command"
	"github.com/jpg/goardex/cmd/internal/lang"
)

const (
	defaultLimit = 20 // as in Hugo
	maxLimit     = 100
	maxAsked     = 4000 // bytes after the question mark
)

const serveHelp = `Answers searches with JSON:

	goardex serve site.goardex
	curl 'http://localhost:8080/api/search?query=diving+watch&limit=5'

A request can have these, all optional:

	query     what someone typed: words that must all be in the page, the last of which
	          can be unfinished, and what "goardex help search" lists besides words;
	          leave it out to list every page
	limit     how many results, from 0 to 100 (20 unless you say)
	offset    how many of the best results to leave out
	filter    a facet and a value, such as brand:Rolex; can be repeated
	filters   the same as JSON, as Hugo's search client takes them
	language  search only the pages in this language; "en" has those in "en-GB" too
	site      search only the pages of the site that begins at this address, such as
	          /v1/; "goardex help open" says how pages tell

If hardly any page has the words, it looks for similar ones. Then "misspelt" in the
answer lists the words that it takes for typing errors.

/api/search.js is a stand-in for the search client of Hugo 0.173, so a search box
made for that works with this server too. Where a template has the address of
site.SearchClient, put this instead:

	/api/search.js?language={{ site.Language.Lang }}

If the site has versions or roles, "goardex help open" has more.

GET /health answers with status 200 while the server is up. The log leaves that out.
"index" there and in the answers is a name for the index, which another one does not
have.

After you build a new index over the old one, send the server SIGHUP to read it.
Searches go on meanwhile, and if the new index is no good, the old one stays:

	pkill -HUP goardex

It runs until Ctrl-C or SIGTERM, and finishes the requests it has first, for up to
10 seconds. To keep it running, leave that to the system. With systemd:

	[Service]
	ExecStart=/usr/local/bin/goardex serve /srv/site.goardex
	ExecReload=/bin/kill -HUP $MAINPID
	Restart=always
	DynamicUser=yes

	[Install]
	WantedBy=multi-user.target

On a terminal, the log has a short line for each search. Elsewhere each line is
JSON, and leaves out what people searched for, which can be personal. It never
says who searched.

With Docker, given a goardex built with CGO_ENABLED=0:

	FROM scratch
	COPY goardex site.goardex /
	ENTRYPOINT ["/goardex", "serve", "-listen", ":8080", "/site.goardex"]
`

func serve(ctx context.Context, c *command.Command, args []string) error {
	origin := c.String("allow-origin", "", "let the pages of another `site` search, such as https://example.com, or * for all")
	words := c.Bool("log-queries", false, "write what people search for in the log, also when it is not on a terminal")
	return command.Service[site]{
		Open:    openWhole,
		Summary: (*site).summary,
		One:     "search",
		Many:    "searches",
		Ask:     "Search at http://%s/api/search?query=",
		Handler: func(live func() *site, log *command.Log) http.Handler {
			return handler(live, *origin, &searchLog{log, log.Terminal || *words})
		},
	}.Serve(ctx, c, args)
}

func (s *site) summary() command.Summary {
	names := languageNames(s.languages)
	return command.Summary{
		Text:       command.Count(s.ix.Len(), "page", "pages") + " in " + strings.Join(names, ", "),
		Attributes: []slog.Attr{slog.Int("pages", s.ix.Len()), slog.Any("languages", names)},
		Bytes:      s.size,
	}
}

// handler searches the site that is live when a request comes.
func handler(live func() *site, origin string, log *searchLog) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		s := live()
		reply(w, origin, http.StatusOK, health{"ok", s.ix.Len(), s.id})
	})
	mux.HandleFunc("GET /api/search", searching(live, origin, log, false))
	mux.HandleFunc("GET /api/search.js", client(origin))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		e := command.Event{Outcome: "refused", Status: http.StatusNotFound, Problem: "searches are GET /api/search"}
		if slices.Contains([]string{"/health", "/api/search", "/api/search.js"}, r.URL.Path) {
			e.Status = http.StatusMethodNotAllowed
			w.Header().Set("Allow", "GET, HEAD")
		}
		reply(w, origin, e.Status, command.Failure{Error: e.Problem})
		e.Problem += fmt.Sprintf(", not %s %s", command.Tame(r.Method), command.Tame(r.URL.Path))
		log.Request(e)
	})
	return mux
}

// searching answers searches, with extracts if the site has its pages.
func searching(live func() *site, origin string, log *searchLog, extract bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		q, err := parseQuestion(r.URL.RawQuery)
		q.extract = extract
		var a *answer
		if err == nil {
			a, err = live().answer(r.Context(), q)
		}
		e := command.Event{Outcome: "found", Status: http.StatusOK, Took: time.Since(start)}
		switch {
		case err == nil:
			e.Found = a.Total
			w.Header().Set("Server-Timing", fmt.Sprintf("search;dur=%.2f", command.Milliseconds(e.Took)))
			if reply(w, origin, e.Status, a) != nil {
				e.Outcome, e.Status = "abandoned", 0
			}
		case errors.Is(err, errAsked):
			e.Outcome, e.Status, e.Problem = "refused", http.StatusBadRequest, err.Error()
			reply(w, origin, e.Status, command.Failure{Error: e.Problem})
		case r.Context().Err() != nil: // the visitor has gone
			e.Outcome, e.Status = "abandoned", 0
		default:
			e.Outcome, e.Status, e.Problem = "failed", http.StatusInternalServerError, err.Error()
			reply(w, origin, e.Status, command.Failure{Error: "the search failed"})
		}
		log.search(q, e)
	}
}

type health struct {
	Status string `json:"status"`
	Pages  int    `json:"pages"`
	Index  string `json:"index"`
}

func reply(w http.ResponseWriter, origin string, status int, v any) error {
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
	}
	return command.Reply(w, status, v)
}

// answer is search, except that an empty search box finds nothing. A request
// with no query at all, or with only filters, is for browsing.
func (s *site) answer(ctx context.Context, q question) (*answer, error) {
	if !q.everything && strings.TrimSpace(q.words) == "" {
		if len(q.filters)+len(q.needs) == 0 {
			q.limit = 0
		} else {
			q.everything = true
		}
	}
	return s.search(ctx, q)
}

func parseQuestion(raw string) (question, error) {
	if len(raw) > maxAsked {
		return question{}, asked("a request is at most %d bytes", maxAsked)
	}
	v, err := url.ParseQuery(raw)
	if err != nil {
		return question{}, asked("the request is not encoded as it should be")
	}
	for _, name := range []string{"query", "filters", "language", "site", "limit", "offset"} {
		if len(v[name]) > 1 {
			return question{}, asked("%s is there more than once", name)
		}
	}
	needs, err := parseNeeds(v.Get("filters"))
	if err != nil {
		return question{}, err
	}
	q := question{
		needs:      needs,
		words:      v.Get("query"),
		everything: !v.Has("query"),
		filters:    v["filter"],
		language:   lang.Tag(v.Get("language")),
		site:       v.Get("site"),
		limit:      defaultLimit,
	}
	for name, n := range map[string]*int{"limit": &q.limit, "offset": &q.offset} {
		if !v.Has(name) {
			continue
		}
		if *n, err = strconv.Atoi(v.Get(name)); err != nil || *n < 0 {
			return q, asked("%s must be a whole number, from 0", name)
		}
	}
	if q.limit > maxLimit {
		return q, asked("limit is at most %d", maxLimit)
	}
	return q, nil
}
