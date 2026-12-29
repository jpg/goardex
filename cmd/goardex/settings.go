// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/jpg/goardex/cmd/internal/command"
)

// A site that has Hugo's search has settings for it in hugo.toml: which pages to find, what to
// filter by, and what each part of a page weighs. A template can also add data to the results.
// Hugo writes what comes of them to a file for its search client, _search/meta.json, unless
// the settings give another folder. So goardex takes them from there, and nobody has to say
// them twice. The text comes from the finished pages all the same.
//
// Hugo may change that file at any time, and then its version changes too. goardex reads
// the pages of such a site as if the file were not there, and says so.

const hugoVersion = 1

// hugoStart is how the file begins. Other files can be called meta.json too.
const hugoStart = `{"v":`

// hugoFiles have the settings, and what does not fit in the first of them.
var hugoFiles = regexp.MustCompile(`(^|/)(meta|[fm]_[0-9a-f]+)\.json$`)

// hugoSearch is what goardex needs of Hugo's file.
type hugoSearch struct {
	V           int
	Fields      []string
	Weights     []float64
	Pages       []hugoPage
	Meta        []map[string]json.RawMessage
	MetaBuckets []string // files with more of Meta
	Facets      hugoFacets
	FacetsFile  string

	folder string                // where the file is, such as /shop/_search/
	home   string                // the address in the folder where the site begins
	base   string                // what the live site has before the addresses in the folder
	at     map[string]int        // the pages by their address in the folder
	facets []map[string][]string // of each page
}

type hugoPage struct {
	url    string
	crumbs []string // the titles of the pages above it, and its own
}

// UnmarshalJSON reads ["/watches/diver/", ["Watches", "Diver"]].
func (p *hugoPage) UnmarshalJSON(data []byte) error {
	return json.Unmarshal(data, &[]any{&p.url, &p.crumbs})
}

// hugoFacets has the pages with each value of each facet, by how far each is after the one before.
type hugoFacets map[string]map[string][]int

// readHugo reads the settings of the site whose file this is. It returns nil if Hugo did not
// make the file. If there is an error, only the folder and the home are known.
func readHugo(folder fs.FS, name string) (*hugoSearch, error) {
	data, err := fs.ReadFile(folder, name)
	if errors.Is(err, fs.ErrNotExist) { // it went just now
		return nil, nil
	}
	if err != nil || !bytes.HasPrefix(data, []byte(hugoStart)) {
		return nil, err
	}
	dir := path.Dir(name)
	unknown := &hugoSearch{folder: siteAt(dir), home: siteAt(path.Dir(dir))}
	s := &hugoSearch{folder: unknown.folder, home: unknown.home}
	var version struct{ V int }
	if err := json.Unmarshal(data, &version); err != nil {
		return unknown, err
	}
	if version.V != hugoVersion {
		return unknown, fmt.Errorf("it has version %d, and this goardex knows only %d", version.V, hugoVersion)
	}
	if err := json.Unmarshal(data, s); err != nil {
		return unknown, err
	}
	more := func(name string, into any) error {
		data, err := fs.ReadFile(folder, path.Join(dir, path.Base(name)))
		if err != nil {
			return err
		}
		return json.Unmarshal(data, into)
	}
	if s.FacetsFile != "" {
		if err := more(s.FacetsFile, &s.Facets); err != nil {
			return unknown, err
		}
	}
	for _, name := range s.MetaBuckets {
		var some []map[string]json.RawMessage
		if err := more(name, &some); err != nil {
			return unknown, err
		}
		s.Meta = append(s.Meta, some...)
	}
	if err := s.sortOut(); err != nil {
		return unknown, err
	}
	return s, nil
}

// sortOut checks that the parts fit together, and finds the facets of each page.
func (s *hugoSearch) sortOut() error {
	wrong := errors.New("its parts do not fit together")
	if len(s.Weights) != len(s.Fields) || len(s.Meta) != 0 && len(s.Meta) != len(s.Pages) {
		return wrong
	}
	s.facets = make([]map[string][]string, len(s.Pages))
	for facet, values := range s.Facets {
		for value, steps := range values {
			page, before := 0, -1
			for _, step := range steps {
				if page += step; page < 0 || page >= len(s.Pages) {
					return wrong
				}
				if page == before {
					continue // the page has the value twice
				}
				before = page
				if s.facets[page] == nil {
					s.facets[page] = map[string][]string{}
				}
				s.facets[page][facet] = append(s.facets[page][facet], value)
			}
		}
	}
	for _, facets := range s.facets {
		for _, values := range facets {
			slices.Sort(values)
		}
	}
	return nil
}

// place finds the site's pages in the folder. The file has the addresses that the live site
// will have, and those can begin with more than the folder does, as /shop/watches/ does. Or
// with less, if each language has a domain of its own and a folder here. So it takes
// what most pages agree on.
func (s *hugoSearch) place(there map[string]bool) error {
	var cuts []string
	for _, p := range s.Pages {
		// All the pages of a site begin alike, but the file may have one that is not here.
		for at := range pathOf(p.url) {
			if cut := pathOf(p.url)[:at]; pathOf(p.url)[at] == '/' && !slices.Contains(cuts, cut) {
				cuts = append(cuts, cut)
			}
		}
		if len(cuts) > 0 {
			break
		}
	}
	above := []string{"/"} // the folders that the file is in
	for at, c := range s.folder[1:] {
		if c == '/' {
			above = append(above, s.folder[:at+2])
		}
	}
	try := func(cut, add string) {
		found := map[string]int{}
		for i, p := range s.Pages {
			rest, ok := strings.CutPrefix(pathOf(p.url), cut)
			if address := add + rest; ok && there[address] {
				found[address] = i
			}
		}
		if len(found) > len(s.at) {
			s.at, s.base = found, cut
		}
	}
	for _, cut := range cuts {
		try(cut, "")
	}
	for _, a := range above[1:] {
		try("", strings.TrimSuffix(a, "/"))
	}
	if len(s.at) == 0 && (len(s.Pages) > 0 || s.Pages == nil) { // some sites have none to find, and say so
		return errors.New("its pages are not in this folder")
	}
	// The site begins at the closest folder above its file that has them all.
	for _, a := range above {
		inside := true
		for address := range s.at {
			inside = inside && strings.HasPrefix(address, a)
		}
		if inside && a != s.folder {
			s.home = a
		}
	}
	return nil
}

// weights are what the parts of a page weigh.
type weights struct {
	Title       float64 `json:"title"`
	Description float64 `json:"description"`
	Content     float64 `json:"content"`
}

// usual are the weights unless a site has others. Descriptions weigh little, because many
// repeat the title or the content.
var usual = weights{Title: 5, Description: .5, Content: 1}

// weights changes the usual ones as much as the site changed Hugo's. A part that the site left
// out is not searched. If it changed nothing, or left out all three, they are the usual.
func (s *hugoSearch) weights() weights {
	theirs := map[string]float64{}
	for i, name := range s.Fields {
		theirs[name] = max(0, s.Weights[i])
	}
	w := weights{
		Title:       usual.Title * theirs["title"] / 5, // these are Hugo's
		Description: usual.Description * theirs["description"] / 2,
		Content:     usual.Content * theirs["content"] / 1,
	}
	if w == (weights{}) {
		return usual
	}
	return w
}

// takeSettings gives the pages what Hugo's files say, and leaves out those that a site does
// not search. there has the addresses in the folder. homes are the sites that it is known to
// have, and takeSettings adds those of the files. notes are for the user.
func takeSettings(folder fs.FS, files []string, there map[string]bool, pages []page, homes []string) (kept []page, allHomes, notes []string, err error) {
	var sites []*hugoSearch // whose pages are known
	for _, name := range files {
		if path.Base(name) != "meta.json" {
			continue
		}
		s, wrong := readHugo(folder, name)
		if s == nil && wrong != nil {
			return nil, nil, nil, wrong
		}
		if s == nil {
			continue
		}
		if wrong == nil {
			wrong = s.place(there)
		}
		if wrong == nil {
			sites = append(sites, s)
		} else {
			notes = append(notes, fmt.Sprintf("%s: %v, so Hugo's search settings are not used", name, wrong))
		}
		if !slices.Contains(homes, s.home) {
			homes = append(homes, s.home)
		}
	}
	if len(sites) == 0 {
		return pages, homes, notes, nil
	}
	known := map[string]*hugoSearch{} // by home
	for _, s := range sites {
		known[s.home] = s
	}
	// What a page says itself comes first.
	own := map[string]bool{}
	for _, p := range pages {
		for name := range p.Facets {
			own[name] = true
		}
	}
	for _, p := range pages {
		of := known[closest(pathOf(p.URL), homes)]
		p.base = sites[0].base
		p.order[0] = len(sites) // after the others, unless a site lists it
		for n, s := range sites {
			i, ok := s.at[pathOf(p.URL)]
			if !ok || p.listed {
				continue
			}
			p.order, p.base = [2]int{n, i}, s.base
			p.listed, p.place, p.weights = true, s.Pages[i].crumbs, s.weights()
			for name, values := range s.facets[i] {
				if !own[name] {
					for _, v := range values {
						p.addFacet(name, v)
					}
				}
			}
			if p.Meta == nil && len(s.Meta) > 0 {
				p.Meta = s.Meta[i]
			}
		}
		if p.listed || of == nil {
			p.Site = below(p.base, p.Site)
			kept = append(kept, p)
		}
	}
	// A list of every page has them as Hugo does: by site, and then by the path of the content.
	slices.SortStableFunc(kept, func(a, b page) int { return slices.Compare(a.order[:], b.order[:]) })
	if out := len(pages) - len(kept); out > 0 {
		notes = append(notes, "left out "+command.Count(out, "page", "pages")+" that Hugo's search does not have")
	}
	return kept, homes, notes, nil
}

// below is the address of a site without the base of the live one, which a template gives too.
func below(base, site string) string {
	if rest, ok := strings.CutPrefix(site, base+"/"); ok {
		return "/" + rest
	}
	return site
}

// closest finds the home that is closest above an address, or nothing.
func closest(address string, homes []string) string {
	found := ""
	for _, h := range homes {
		if strings.HasPrefix(address, h) && len(h) > len(found) {
			found = h
		}
	}
	return found
}
