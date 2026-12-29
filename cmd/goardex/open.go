// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/cmd/internal/command"
)

const openHelp = `Searches a folder in your browser, as you type. "goardex public/" is short for it.

	hugo && goardex public/

The folder can have a finished site, from Hugo or anything else that writes HTML,
or notes in Markdown. Save a page, and the search has it at once. Nothing is
written to the folder, and only this machine can reach the search.

Of an HTML page, it takes what is in the main element, or in all of the page if
there is none. It leaves out menus, footers and hidden parts. It also leaves out pages that
tell search engines not to list them, unless all of them do.

If the site has Hugo's own search, there is nothing to set up. The pages to find, the
filters, the breadcrumbs, your own data and the weights are those of [search] in your
hugo.toml. They come from _search/meta.json, which Hugo writes for its search.

Otherwise, tags, categories and other taxonomies of a Hugo site become filters. They come from
the feeds that Hugo writes, such as tags/steel/index.xml. If yours are turned off or
cut short, put this in the head of your pages instead:

	{{ if in (slice "taxonomy" "term") .Kind }}<meta name="goardex" content="none">{{ end }}
	{{ range $name, $_ := site.Taxonomies }}{{ with index $.Params (lower $name) }}
	{{ range cond (reflect.IsSlice .) . (slice .) }}<meta name="goardex:{{ $name }}" content="{{ . }}">
	{{ end }}{{ end }}{{ end }}

Do so too if the addresses of your taxonomies are translated. The feeds give the names
in the address, and these lines give those in your front matter. The first line leaves
out the pages that only list others.

Your own search box can use it too, if it is made for the search client of Hugo
0.173: load /api/search.js instead of that.

A site can have several versions or roles, or regions that share a language. Hugo makes
each a site of its own, and a visitor of one wants no results from the others. Put this
in the head too, and give your search box /api/search.js?site={{ site.Home.RelPermalink }}:

	<meta name="goardex-site" content="{{ site.Home.RelPermalink }}">

If the site has Hugo's own search, it needs only the address.

To put the same search on a live site, see "goardex help build" and "goardex help
serve".
`

//go:embed page.html
var searchPage []byte

// Tests change these.
var (
	usualPort   uint = 8080
	lookEvery        = 500 * time.Millisecond // for changes
	lookRest         = time.Duration(10)      // times as long as it took to look, so that a big folder leaves the machine alone
	openBrowser      = func(address string) {
		run := browserCommand(runtime.GOOS, address)
		_ = exec.Command(run[0], run[1:]...).Start()
	}
)

func browserCommand(system, address string) []string {
	switch system {
	case "darwin":
		return []string{"open", address}
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler", address}
	}
	return []string{"xdg-open", address}
}

func open(ctx context.Context, c *command.Command, args []string) error {
	port := c.Uint("port", usualPort, "answer at this `number`; without this, at any that is free if 8080 is not")
	stay := c.Bool("no-browser", false, "only say where the search is, and do not open it")
	args, err := c.Take(args, 1, 1)
	if err != nil {
		return err
	}
	start := time.Now()
	w := &watched{folder: diskFolder(args[0])}
	if err := w.look(); err != nil {
		return fmt.Errorf("%s: %w", args[0], err)
	}
	took := time.Since(start)
	l, err := net.Listen("tcp", fmt.Sprintf("localhost:%d", *port))
	if err != nil && !c.Given("port") {
		l, err = net.Listen("tcp", "localhost:0")
	}
	if err != nil {
		return err
	}
	address := "http://" + command.FromHere(l.Addr()) + "/"
	for _, note := range w.notes {
		fmt.Fprintln(c.Stderr, note)
	}
	fmt.Fprintf(c.Stdout, "%s, ready in %s\n%s\nCtrl-C stops it.\n",
		command.Count(w.live.Load().ix.Len(), "page", "pages"), command.DurationText(took), address)
	if !*stay && command.IsTerminal(c.Stdout) {
		openBrowser(address) // if it cannot, the address is there to click
	}

	ctx, stop := context.WithCancel(ctx)
	var looking sync.WaitGroup
	defer looking.Wait()
	defer stop()
	looking.Go(func() { w.keepLooking(ctx, newLog(c.Stderr, false, true, true)) })
	name, _ := filepath.Abs(args[0]) // only to show
	return command.ServeOn(ctx, l, w.handler(filepath.Base(name), newLog(c.Stderr, false, true, true)))
}

// watched is a folder and the index of it.
type watched struct {
	folder  fs.FS
	state   string // of its files
	notes   []string
	live    atomic.Pointer[site]
	version atomic.Int64  // goes up with each change
	took    time.Duration // to look for changes the last time
}

// look makes the index again if a page has changed, or if it could not the last time.
func (w *watched) look() error {
	start := time.Now()
	_, _, _, state, err := pageFiles(w.folder)
	w.took = time.Since(start)
	if err != nil || state == w.state && w.live.Load() != nil {
		return err
	}
	defer func() {
		if w.live.Load() == nil || w.state != state {
			w.took = time.Since(start) // it does all this again
		}
	}()
	pages, notes, err := readFolder(w.folder)
	if err != nil {
		return err
	}
	withoutBase(pages) // it is searched here
	s, err := indexOf(pages)
	if err != nil {
		return err
	}
	w.notes, w.state = notes, state
	w.live.Store(s)
	w.version.Add(1)
	return nil
}

func (w *watched) keepLooking(ctx context.Context, log *searchLog) {
	problem := "" // the last, which is not worth repeating
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(max(lookEvery, lookRest*w.took)):
		}
		start, before := time.Now(), w.version.Load()
		err := w.look()
		if err == nil {
			if problem = ""; w.version.Load() == before {
				continue
			}
		} else if err.Error() == problem {
			continue
		} else {
			problem = err.Error()
		}
		log.Read("", w.live.Load().summary(), time.Since(start), err)
	}
}

// indexOf makes an index in memory.
func indexOf(pages []page) (*site, error) {
	b, err := newBuilder(context.Background(), pages, "")
	if err != nil {
		return nil, err
	}
	var file bytes.Buffer
	var ix *goardex.Index
	var s *site
	if _, err = b.WriteTo(&file); err == nil {
		ix, err = goardex.Open(file.Bytes())
	}
	if err == nil {
		s, err = newSite(ix)
	}
	if err == nil {
		s.id, s.size, s.pages = buildOf(file.Bytes()), file.Len(), pages
	}
	return s, err
}

// handler has the search page at /, and the folder's own files where they would
// be on a site. The home page of that is at /index.html.
func (w *watched) handler(name string, log *searchLog) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Write(searchPage)
	})
	mux.HandleFunc("GET /api/search", searching(w.live.Load, "", log, true))
	mux.HandleFunc("GET /api/search.js", client(""))
	mux.HandleFunc("GET /api/folder", func(rw http.ResponseWriter, r *http.Request) {
		reply(rw, "", http.StatusOK, folderNow{name, w.live.Load().ix.Len(), w.version.Load()})
	})
	mux.HandleFunc("GET /", w.file)
	return onlyHere(mux)
}

type folderNow struct {
	Name    string `json:"name"`
	Pages   int    `json:"pages"`
	Version int64  `json:"version"`
}

func (w *watched) file(rw http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	info, err := fs.Stat(w.folder, name)
	if err == nil && info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(rw, r, "/"+name+"/", http.StatusFound) // or its links lead nowhere
			return
		}
		name = path.Join(name, "index.html")
	}
	hidden := strings.HasPrefix(name, ".") || strings.Contains(name, "/.")
	data, err := fs.ReadFile(w.folder, name)
	if hidden || err != nil {
		http.NotFound(rw, r)
		return
	}
	if isMarkdown(name) {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	http.ServeContent(rw, r, name, time.Time{}, bytes.NewReader(data))
}

// onlyHere refuses requests to any name but this machine's own. Otherwise a
// site could give its name this machine's address, and read the folder.
func onlyHere(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "only localhost", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}
