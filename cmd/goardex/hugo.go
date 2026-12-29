// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jpg/goardex/cmd/internal/lang"
)

// What Hugo's search has, so that a search box made for it can use goardex.

//go:embed client.js
var searchClient []byte

// clientTag changes with it.
var clientTag = fmt.Sprintf(`"%08x"`, crc32.ChecksumIEEE(searchClient))

func client(origin string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache") // ask whether it is still the same
		w.Header().Set("ETag", clientTag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(searchClient))
	}
}

// need is a facet of which a page must have one of the values.
type need struct {
	facet  string
	values []string
}

// allFilters is for the log.
func (q *question) allFilters() []string {
	all := slices.Clone(q.filters)
	for _, n := range q.needs {
		all = append(all, n.facet+":"+strings.Join(n.values, " or "))
	}
	return all
}

// parseNeeds reads filters as Hugo's client takes them. A page needs one of the
// values of each facet. If a facet has lists of values, it needs one from each list.
//
//	{"brand": "Rolex", "tags": ["blog", "dark"]}
//	{"tags": [["blog", "portfolio"], ["dark"]]}
func parseNeeds(raw string) ([]need, error) {
	var facets map[string]any
	if raw == "" {
		return nil, nil
	}
	wrong := asked(`filters are like {"brand": "Rolex", "tags": ["blog", "dark"]}`)
	if json.Unmarshal([]byte(raw), &facets) != nil {
		return nil, wrong
	}
	var needs []need
	for _, facet := range slices.Sorted(maps.Keys(facets)) {
		v := facets[facet]
		if v == nil {
			continue
		}
		groups, ok := v.([]any)
		if !ok {
			groups = []any{v}
		}
		if len(groups) == 0 {
			continue
		}
		if !slices.ContainsFunc(groups, isList) {
			groups = []any{groups}
		}
		for _, group := range groups {
			values, ok := group.([]any)
			if !ok {
				values = []any{group}
			}
			n := need{facet: facet}
			for _, v := range values {
				value, ok := v.(string)
				if !ok {
					return nil, wrong
				}
				n.values = append(n.values, value)
			}
			needs = append(needs, n)
		}
	}
	return needs, nil
}

func isList(v any) bool { _, ok := v.([]any); return ok }

// placeAll gives each page its place in the site: the titles of the pages above
// it, without the home page, and then its own.
func placeAll(pages []page) {
	at, homes := map[string]*page{}, map[string]bool{}
	for i := range pages {
		at[pathOf(pages[i].URL)] = &pages[i]
		homes[pages[i].Site] = true
	}
	for i := range pages {
		p := &pages[i]
		if len(p.place) > 0 {
			continue // Hugo said it
		}
		p.place = []string{p.Title}
		for above := path.Dir(strings.TrimSuffix(pathOf(p.URL), "/")); len(above) > 1; above = path.Dir(above) {
			parent := at[above+"/"]
			if homes[above+"/"] {
				break // what is above it is another site
			}
			if parent != nil && !(path.Dir(above) == "/" && lang.Base(above[1:]) == p.Language) { // the home page of a language
				p.place = append(p.place, parent.Title)
			}
		}
		slices.Reverse(p.place)
	}
}

// Hugo makes a site for each language, version and role, and gives each an index of its own
// for searching. They can be in one folder, one below the other: the newest version at /
// and the one before at /v1/.

// inSites says for each page which site it is in, unless the page says that itself. homes are
// the addresses of the sites that have Hugo's index, and other pages can say more. A page is in the one closest above it.
func inSites(pages []page, homes []string) {
	for _, p := range pages {
		if p.Site != "" && !slices.Contains(homes, p.Site) {
			homes = append(homes, p.Site)
		}
	}
	for i := range pages {
		p := &pages[i]
		if p.Site != "" {
			continue
		}
		p.Site = closest(pathOf(p.URL), homes)
	}
}

// siteAt is "/v1/" for "v1" and "https://example.com/v1/", and empty if nothing is given.
func siteAt(address string) string {
	if strings.TrimSpace(address) == "" {
		return ""
	}
	return strings.TrimSuffix(path.Join("/", pathOf(address)), "/") + "/"
}

// homeOf finds the address of a site as the index has it. A folder that is searched on this
// machine does not know where the live site will be. So there "/shop/v1/" can be "/v1/".
func (s *site) homeOf(address string) (string, error) {
	wanted, found := siteAt(address), ""
	for _, h := range s.homes {
		if siteAt(h) == wanted {
			return h, nil
		}
		if s.pages != nil && strings.HasSuffix(wanted, h) && len(h) > len(found) {
			found = h
		}
	}
	if found == "" {
		return "", asked("no page says that it is in a site at %s; \"goardex help open\" has the line that does", wanted)
	}
	return found, nil
}
