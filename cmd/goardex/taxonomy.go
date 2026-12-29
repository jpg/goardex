// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/xml"
	"net/url"
	"path"
	"slices"
	"strings"
)

// Hugo writes a feed for each value of a taxonomy, such as tags/steel/index.xml,
// which lists all its pages, and one for the taxonomy, tags/index.xml, which
// lists its values. So a finished site says what its pages are tagged with, though
// the pages may not.

// feed is an RSS feed of Hugo's.
type feed struct {
	Links []string   `xml:"channel>link"` // the page, and then an empty one that is atom:link
	Items []feedItem `xml:"channel>item"`

	folder string // where it is, such as /tags/steel/
}

type feedItem struct {
	Title string `xml:"title"`
	Link  string `xml:"link"`
}

// readFeed returns nil if a file is not a feed of the folder it is in. The feed
// has the addresses that the live site will have, which can begin with more than
// the folder does, as https://example.com/shop/tags/steel/ does. It takes that off.
func readFeed(name string, data []byte) *feed {
	f := feed{folder: "/" + strings.TrimSuffix(name, "index.xml")}
	if xml.Unmarshal(data, &f) != nil {
		return nil
	}
	base, ok := strings.CutSuffix(pathOf(strings.Join(f.Links, "")), f.folder)
	if !ok {
		return nil
	}
	for i := range f.Items {
		f.Items[i].Link = strings.TrimPrefix(pathOf(f.Items[i].Link), base)
	}
	return &f
}

func pathOf(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	return u.Path
}

// addTaxonomies gives the pages their facets from the feeds, unless pages say
// their own: they know the names in the front matter, and the feeds only those in
// the addresses, which can be translated. It leaves out the pages of the
// taxonomies themselves, which only list others, unless Hugo's search has them.
func addTaxonomies(pages []page, feeds []*feed) []page {
	own := slices.ContainsFunc(pages, func(p page) bool { return p.Facets != nil })
	at := map[string]int{}
	for i, p := range pages {
		at[pathOf(p.URL)] = i
	}
	byFolder := map[string]*feed{}
	for _, f := range feeds {
		byFolder[f.folder] = f
	}
	lists := map[string]bool{}
	add := func(taxonomy, value string, its *feed) {
		for _, item := range its.Items {
			i, ok := at[item.Link]
			if !ok || strings.HasPrefix(item.Link, taxonomy) { // a part of a section, not a taxonomy
				continue
			}
			lists[taxonomy], lists[its.folder] = true, true
			if !own {
				pages[i].addFacet(path.Base(taxonomy), value)
			}
		}
	}
	for _, taxonomy := range feeds {
		for _, value := range taxonomy.Items {
			its := byFolder[value.Link]
			if its == nil || its == taxonomy || taxonomy.folder == "/" || !strings.HasPrefix(value.Link, taxonomy.folder) {
				continue
			}
			add(taxonomy.folder, value.Title, its)
		}
	}
	// Some sites have feeds for the values and none that lists them. Then a value has the
	// title of its page.
	for _, its := range feeds {
		above := path.Dir(strings.TrimSuffix(its.folder, "/")) + "/"
		i, ok := at[its.folder]
		if ok && its.folder != "/" && above != "//" && byFolder[above] == nil && !slices.ContainsFunc(its.Items, func(item feedItem) bool { return strings.HasPrefix(item.Link, above) }) {
			add(above, pages[i].Title, its)
		}
	}
	return slices.DeleteFunc(pages, func(p page) bool { return lists[pathOf(p.URL)] && !p.listed })
}

// addFacet gives a page one more value of a facet, unless it has that.
func (p *page) addFacet(name, value string) {
	name, value = strings.ToLower(name), tidy(value)
	if value == "" || slices.Contains(p.Facets[name], value) {
		return
	}
	if p.Facets == nil {
		p.Facets = map[string][]string{}
	}
	p.Facets[name] = append(p.Facets[name], value)
}
