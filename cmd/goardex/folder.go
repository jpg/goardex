// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"os"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/jpg/goardex/cmd/internal/lang"
)

// A folder of pages, such as the one that Hugo writes a finished site to, or one
// of notes in Markdown.

// diskFolder is a folder on disk. No link leads out of it. It looks for the folder
// each time, because some people delete it before they build the site again.
type diskFolder string

func (d diskFolder) Open(name string) (fs.File, error) {
	root, err := os.OpenRoot(string(d))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.FS().Open(name)
}

// pageFiles lists the pages and the feeds in a folder, and says something that changes when
// any of them does. homes are the folders of the sites in it, see inSites. It leaves out
// hidden files, and pages that repeat others: the error pages and what Hugo makes for the
// second and later parts of a list. settings can be files of Hugo's search, see settings.go.
func pageFiles(folder fs.FS) (names, homes, settings []string, state string, err error) {
	var s strings.Builder
	err = fs.WalkDir(folder, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if at, ok := strings.CutSuffix("/"+name, "/_search/client.js"); ok {
			homes = append(homes, at+"/")
		}
		isSetting := hugoFiles.MatchString(name)
		if d.IsDir() || !isSetting && !isHTML(name) && !isMarkdown(name) && !isFeed(name) || d.Name() == "404.html" || laterPart.MatchString(name) {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) { // it went just now
			return nil
		}
		if err != nil {
			return err
		}
		if isSetting {
			settings = append(settings, name)
		} else {
			names = append(names, name)
		}
		fmt.Fprintln(&s, name, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return withoutTwins(names), homes, settings, s.String(), err
}

// withoutTwins leaves out the Markdown of pages that are there in HTML too, which
// some sites have for language models.
func withoutTwins(names []string) []string {
	there := map[string]bool{} // with and without the extension
	for _, name := range names {
		if isHTML(name) {
			there[name], there[strings.TrimSuffix(name, path.Ext(name))] = true, true
		}
	}
	return slices.DeleteFunc(names, func(name string) bool {
		stem := strings.TrimSuffix(name, path.Ext(name))
		return isMarkdown(name) && (there[stem] || there[stem+"/index"])
	})
}

var laterPart = regexp.MustCompile(`(^|/)page/\d+/index\.html$`)

func isHTML(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".html" || ext == ".htm"
}

// isFeed says whether a file has the name of a feed that Hugo makes for a list.
func isFeed(name string) bool { return path.Base(name) == "index.xml" }

func isMarkdown(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

// readFolder reads the pages in a folder. Their addresses begin at the folder. notes are for
// the user.
func readFolder(folder fs.FS) (pages []page, notes []string, err error) {
	names, homes, settings, _, err := pageFiles(folder)
	if err != nil {
		return nil, nil, err
	}
	// Several at a time, because opening files is most of the work.
	found, feeds, errs := make([]*page, len(names)), make([]*feed, len(names)), make([]error, len(names))
	var next atomic.Int64
	var readers sync.WaitGroup
	for range 2 * runtime.GOMAXPROCS(0) {
		readers.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(names)); i = next.Add(1) - 1 {
				found[i], feeds[i], errs[i] = readFile(folder, names[i])
			}
		})
	}
	readers.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, nil, err
	}
	for _, p := range found {
		if p != nil {
			pages = append(pages, *p)
		}
	}
	// Themes often say noindex on every page of a site that is not in production.
	if listed := slices.DeleteFunc(slices.Clone(pages), func(p page) bool { return p.unlisted }); len(listed) > 0 {
		pages = listed
	}
	there := map[string]bool{} // also the pages that ask to be left out, which Hugo may list
	for _, name := range names {
		there[pathOf(addressOf(name))] = !isFeed(name)
	}
	if pages, homes, notes, err = takeSettings(folder, settings, there, pages, homes); err != nil {
		return nil, nil, err
	}
	pages = addTaxonomies(pages, slices.DeleteFunc(feeds, func(f *feed) bool { return f == nil }))
	inSites(pages, homes)
	if len(pages) == 0 {
		return nil, nil, errors.New("there are no HTML or Markdown pages to find in this folder")
	}
	return pages, notes, nil
}

// readFile reads a page or a feed. Both are nil if there is nothing to find in it.
func readFile(folder fs.FS, name string) (*page, *feed, error) {
	data, err := fs.ReadFile(folder, name)
	switch {
	case errors.Is(err, fs.ErrNotExist): // it went just now
		return nil, nil, nil
	case err != nil:
		return nil, nil, err
	case isFeed(name):
		return nil, readFeed(name, data), nil
	}
	return readPage(name, string(data)), nil, nil
}

func readPage(name, data string) *page {
	read := readHTML
	if isMarkdown(name) {
		read = readMarkdown
	}
	p, ok := read(strings.TrimPrefix(data, "\ufeff"))
	if !ok || p.Title == "" && p.Content == "" {
		return nil
	}
	if p.Title == "" {
		p.Title = strings.TrimSuffix(path.Base(name), path.Ext(name))
		if above := path.Base(path.Dir(name)); strings.TrimPrefix(p.Title, "_") == "index" && above != "." {
			p.Title = above
		}
	}
	if p.Language = lang.Tag(p.Language); p.Language == "" {
		p.Language = "en"
	}
	p.URL = addressOf(name)
	return &p
}

// addressOf is where a site has a file of its folder.
func addressOf(name string) string {
	if path.Base(name) == "index.html" {
		name = strings.TrimSuffix(name, "index.html")
	}
	return (&url.URL{Path: "/" + name}).EscapedPath()
}

var (
	setting   = regexp.MustCompile(`^(\w+)\s*[:=]\s*(.*?)\s*$`)
	quoted    = regexp.MustCompile(`^(?:"((?:[^"\\]|\\.)*)"|'((?:[^']|'')*)')\s*(?:#.*)?$`)
	remark    = regexp.MustCompile(`(?:^|\s)#.*$`)
	folded    = regexp.MustCompile(`^[|>][-+0-9]*$`) // the value is on the lines below
	shortcode = regexp.MustCompile(`(?s)\{\{[<%].*?[%>]\}\}`)
	link      = regexp.MustCompile(`!?\[([^\]]*)\]\([^)\s]*(?:\s+"[^"]*")?\)`)
	inserted  = regexp.MustCompile(`</?[a-zA-Z][^<>]*>|(?s)<!--.*?-->`) // Markdown can have HTML in it
	starts    = regexp.MustCompile(`(?m)^[ \t>|:=*_+-]+$|^\s*(?:#{1,6}\s|>|[-+*]\s)|\|+`)
	times     = regexp.MustCompile(`([\pL\pN])\*+([\pL\pN])`)
	emphasis  = regexp.MustCompile("[*`]+|\\b_+|_+\\b")
	heading   = regexp.MustCompile(`(?m)^#\s+(.+?)\s*#*\s*$`)
	codeFence = regexp.MustCompile("^[\\s>]*(?:[-+*]\\s+)?(```+|~~~+)(.*)$")
	codeSpan  = regexp.MustCompile("``(?:[^`\n]|[`\n][^`\n])+``|`(?:[^`\n]|\n[^`\n])+`")
)

// valueOf reads what a setting in YAML or TOML has, with or without quotes and a comment.
func valueOf(text string) string {
	if m := quoted.FindStringSubmatch(text); m != nil {
		if text[0] == '\'' {
			return strings.ReplaceAll(m[2], "''", "'")
		}
		if value, err := strconv.Unquote(`"` + m[1] + `"`); err == nil {
			return value
		}
		return m[1]
	}
	return remark.ReplaceAllString(text, "")
}

// literal spells code so that nothing in it is a mark of Markdown. plain undoes it.
func literal(code string) string {
	var b strings.Builder
	for _, r := range code {
		if r < utf8.RuneSelf && !letter(byte(r)) && r > ' ' && (r < '0' || r > '9') {
			fmt.Fprintf(&b, "&#%d;", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// withLiterals spells all code in a text so.
func withLiterals(text string) string {
	var b, prose strings.Builder
	flush := func() {
		b.WriteString(codeSpan.ReplaceAllStringFunc(prose.String(), func(s string) string { return literal(strings.Trim(s, "`")) }))
		prose.Reset()
	}
	open := "" // the fence that began the code
	for line := range strings.Lines(text) {
		m := codeFence.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		switch {
		case open == "" && m != nil && !strings.Contains(m[2], "`"):
			flush()
			open = m[1]
			b.WriteByte('\n')
		case open == "":
			prose.WriteString(line)
		case m != nil && strings.HasPrefix(m[1], open) && strings.TrimSpace(m[2]) == "":
			open = ""
		default:
			b.WriteString(literal(line))
		}
	}
	flush()
	return b.String()
}

// plain is Markdown without its marks.
func plain(text string) string {
	text = shortcode.ReplaceAllString(text, " ")
	text = link.ReplaceAllString(text, "$1")
	text = inserted.ReplaceAllString(text, " ")
	text = starts.ReplaceAllString(text, " ")
	text = times.ReplaceAllString(text, "$1 $2")
	return tidy(html.UnescapeString(emphasis.ReplaceAllString(text, "")))
}

// readMarkdown finds the text of a page in Markdown. The title is in the
// settings at its top, or else the first heading. It returns false for a draft.
func readMarkdown(text string) (page, bool) {
	var p page
	var draft string
	settings := map[string]*string{"title": &p.Title, "description": &p.Description, "lang": &p.Language, "language": &p.Language, "draft": &draft}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, fence := range []string{"---\n", "+++\n"} {
		rest, ok := strings.CutPrefix(text, fence)
		if !ok {
			continue
		}
		top, body, ok := strings.Cut("\n"+rest, "\n"+strings.TrimSpace(fence))
		if !ok {
			continue
		}
		text = body
		var below *string // the setting whose value has more lines
		for line := range strings.Lines(top) {
			if fence == "+++\n" && line[0] == '[' {
				break // what follows is about something in the page
			}
			if below != nil && (line[0] == ' ' || line[0] == '\n') {
				*below += line
				continue
			}
			below = nil
			m := setting.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
			if m == nil || settings[m[1]] == nil {
				continue
			}
			value := settings[m[1]]
			if *value = valueOf(m[2]); folded.MatchString(*value) {
				*value, below = "", value
			}
		}
	}
	if strings.EqualFold(draft, "true") {
		return page{}, false
	}
	p.Title, p.Description = tidy(p.Title), tidy(p.Description)
	text = withLiterals(text)
	if m := heading.FindStringSubmatchIndex(text); p.Title == "" && m != nil {
		p.Title = plain(text[m[2]:m[3]])
		text = text[:m[0]] + text[m[1]:]
	}
	p.Content = plain(text)
	return p, true
}
