// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

// Elements that are not what a page is about, wherever they are.
var skipped = set("button canvas dialog footer iframe math nav noscript object select svg template video audio")

// Elements in the middle of a line, which do not part the words around them.
var inline = set(`a abbr b bdi bdo cite code data del dfn em font i ins kbd label mark q s samp small span strong
	sub sup time tt u var wbr`)

// Elements without an end, and those that tags takes whole.
var endless = set("area base br col embed hr img input link meta param source track wbr script style title")

func set(names string) map[string]bool {
	out := map[string]bool{}
	for name := range strings.FieldsSeq(names) {
		out[name] = true
	}
	return out
}

// readHTML finds the text of a finished page: what is in its main element, or in
// all of it if there is none, without menus, footers and the like. The title is
// the first heading there, because the title element often names the site too. A heading
// before the main element often names only the site, so it is the last choice. It
// returns false for a page that only sends its visitors elsewhere, or that asks to
// be left out.
func readHTML(data string) (page, bool) {
	var (
		p                 page
		before            string // the heading before the main element
		titled, og        string
		heading           strings.Builder
		all, inMain, text strings.Builder
		main              int  // how many main elements it is in
		mains, headed     bool // whether there was one, and whether the heading is in one
		inHeading         bool // in the first h1
		in                = nesting{hidden: -1}
	)
	flush := func() {
		s := text.String()
		text.Reset()
		switch {
		case inHeading:
			heading.WriteString(s)
			headed = headed || main > 0 && strings.TrimSpace(s) != ""
		default:
			all.WriteString(s)
			if main > 0 {
				inMain.WriteString(s)
			}
		}
	}
	for t := range tags(data) {
		hiding := in.hiding()
		in.next(t)
		if in.hiding() != "" || t.end && t.name == hiding {
			continue
		}
		if t.name == "" {
			text.WriteString(html.UnescapeString(t.text))
			continue
		}
		if t.name == "script" {
			if t.get("id") == "goardex-meta" {
				_ = json.Unmarshal([]byte(t.text), &p.Meta) // the page is still worth finding
			}
			continue
		}
		if !inline[t.name] {
			text.WriteByte(' ')
		}
		if t.opens() && hides(t, main > 0) {
			in.hidden = len(in.names) - 1
			continue
		}
		isMain := t.name == "main"
		switch {
		case t.name == "title" && titled == "":
			titled = html.UnescapeString(t.text)
		case t.name == "h1" && (inHeading || !t.end && strings.TrimSpace(heading.String()) == ""):
			flush()
			inHeading = !t.end
		case isMain && !t.end:
			flush()
			main++
			if !mains {
				mains, before = true, heading.String()
				heading.Reset()
			}
		case isMain && main > 0:
			flush()
			main--
		case t.end:
		case t.name == "html":
			p.Language = t.get("lang")
		case t.name == "meta":
			value := strings.TrimSpace(t.get("content"))
			switch {
			case strings.EqualFold(t.get("http-equiv"), "refresh"):
				if strings.TrimLeft(value, "0123456789.,; \t\r\n") != "" { // more than how often to load it again
					return page{}, false
				}
			case strings.EqualFold(t.get("name"), "goardex") && value == "none":
				return page{}, false
			case strings.EqualFold(t.get("name"), "robots"):
				p.unlisted = p.unlisted || noindex.MatchString(value)
			case strings.EqualFold(t.get("name"), "goardex-site"):
				p.Site = siteAt(value)
			case strings.EqualFold(t.get("name"), "description"):
				p.Description = value
			case strings.EqualFold(t.get("property"), "og:title"):
				og = value
			default:
				if name, ok := strings.CutPrefix(strings.ToLower(t.get("name")), "goardex:"); ok && name != "" {
					p.addFacet(name, value)
				}
			}
		}
	}
	flush()
	p.Content = tidy(inMain.String())
	titles := []string{heading.String(), og, titled, before}
	if p.Content == "" && !headed { // a script fills the main element, or there is none
		p.Content = tidy(all.String())
		titles = []string{before, heading.String(), og, titled}
	}
	for _, s := range titles {
		if p.Title == "" {
			p.Title = tidy(s)
		}
	}
	p.Description = tidy(p.Description)
	return p, true
}

// hides reports whether an element is not part of the text, with all that is in it.
func hides(t tag, inMain bool) bool {
	switch {
	case skipped[t.name], !inMain && (t.name == "header" || t.name == "aside"):
		return true
	case t.name == "html", t.name == "head", t.name == "body", // some scripts show a page only once it is ready
		!strings.Contains(strings.ToLower(t.attributes), "hidden"):
		return false
	}
	return t.has("hidden") && !strings.EqualFold(t.get("hidden"), "until-found") || t.get("aria-hidden") == "true"
}

// nesting is the elements that a page is in, from the outside in. Without it nothing says
// where an element ends whose end is left out, as most people do for p and li.
type nesting struct {
	names  []string
	hidden int // the place of the one that is hidden, or -1
}

// hiding is the name of the hidden element that the page is in, if any.
func (n *nesting) hiding() string {
	if n.hidden < 0 {
		return ""
	}
	return n.names[n.hidden]
}

// next goes on to what follows a tag.
func (n *nesting) next(t tag) {
	switch {
	case t.name == "":
		return
	case t.end:
		n.end(t.name, t.name, func(name string) bool { return name == "table" || inTable[name] && !inTable[t.name] })
		return
	case startsBlock[t.name]:
		n.end("p", "p", func(name string) bool { return !inline[name] })
	}
	if e, ok := endedBy[t.name]; ok {
		n.end(e.name, e.other, func(name string) bool { return e.within[name] })
	}
	if t.opens() {
		n.names = append(n.names, t.name)
	}
}

// deepest is how far browsers nest elements. A page with more is broken.
const deepest = 512

// end ends the closest element with one of two names, and all in it. An element in between
// can keep it from that.
func (n *nesting) end(name, other string, keeps func(string) bool) {
	for i := len(n.names) - 1; i >= max(0, len(n.names)-deepest); i-- {
		switch open := n.names[i]; {
		case open == name || open == other:
			if n.names = n.names[:i]; i <= n.hidden {
				n.hidden = -1
			}
			return
		case keeps(open):
			return
		}
	}
}

// inTable has a table and its parts. The end of anything else does not end those.
var inTable = set("caption colgroup table tbody td tfoot th thead tr")

// startsBlock has the elements that cannot be in a p, so they end it.
var startsBlock = set(`address article aside blockquote center details dialog dir div dl fieldset figcaption figure footer
	form h1 h2 h3 h4 h5 h6 header hgroup hr li main menu nav ol p pre search section summary table ul dd dt`)

// endedBy has the elements that the start of another one ends, if both are within the same.
var endedBy = map[string]struct {
	name, other string
	within      map[string]bool
}{
	"li": {"li", "li", set("ul ol menu")},
	"dt": {"dt", "dd", set("dl")}, "dd": {"dt", "dd", set("dl")},
	"td": {"td", "th", set("table")}, "th": {"td", "th", set("table")}, "tr": {"tr", "tr", set("table")},
	"tbody": {"thead", "tbody", set("table")}, "tfoot": {"thead", "tbody", set("table")},
}

// noindex is how a page asks search engines to leave it out.
var noindex = regexp.MustCompile(`(?i)\b(noindex|none)\b`)

// tidy leaves one space between words.
func tidy(s string) string {
	return strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
}

// tag is a tag, or the text between two, or a whole script or title.
type tag struct {
	name       string // in lower case; empty for text
	end        bool
	empty      bool   // <br/>
	attributes string // as they are
	text       string
}

var attribute = regexp.MustCompile(`([^\s"'>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?`)

// opens reports whether something can be in the element that begins here.
func (t *tag) opens() bool { return !t.end && !t.empty && !endless[t.name] }

func (t *tag) find(name string) []string {
	for _, m := range attribute.FindAllStringSubmatch(t.attributes, -1) {
		if strings.EqualFold(m[1], name) {
			return m
		}
	}
	return nil
}

func (t *tag) has(name string) bool {
	return t.attributes != "" && t.find(name) != nil
}

func (t *tag) get(name string) string {
	if m := t.find(name); m != nil {
		// A copy, because a part of the page would keep all of it in memory.
		return strings.Clone(html.UnescapeString(m[2] + m[3] + m[4]))
	}
	return ""
}

// tags goes through a page. It leaves out comments and styles.
func tags(s string) func(yield func(tag) bool) {
	return func(yield func(tag) bool) {
		for s != "" {
			at := strings.IndexByte(s, '<')
			if at < 0 {
				yield(tag{text: s})
				return
			}
			if at > 0 {
				if !yield(tag{text: s[:at]}) {
					return
				}
				s = s[at:]
			}
			if rest, ok := strings.CutPrefix(s, "<!--"); ok {
				_, s, _ = strings.Cut(rest, "-->")
				continue
			}
			t := tag{}
			rest := s[1:]
			if t.end = strings.HasPrefix(rest, "/"); t.end {
				rest = rest[1:]
			}
			if rest == "" || !letter(rest[0]) {
				if rest != "" && (t.end || rest[0] == '!' || rest[0] == '?') { // <!doctype html>
					_, s, _ = strings.Cut(rest, ">")
					continue
				}
				if !yield(tag{text: "<"}) {
					return
				}
				s = s[1:]
				continue
			}
			n := strings.IndexAny(rest, " \t\r\n\f/>")
			if n < 0 {
				return // cut short
			}
			t.name = strings.ToLower(rest[:n])
			rest = rest[n:]
			end := tagEnd(rest)
			if end < 0 {
				return
			}
			t.attributes, s = rest[:end], rest[end+1:]
			t.empty = strings.HasSuffix(t.attributes, "/")
			if !t.end && (t.name == "script" || t.name == "style" || t.name == "title" && !t.empty) {
				t.text, s = cutElement(s, t.name)
				if t.name == "style" {
					continue
				}
			}
			if !yield(t) {
				return
			}
		}
	}
}

func letter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

// tagEnd finds the > of a tag, which is not in quotes.
func tagEnd(s string) int {
	quote := byte(0)
	for i := range len(s) {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i
		}
	}
	return -1
}

// cutElement cuts after a script, style or title, in which nothing but its end is a tag.
func cutElement(s, name string) (text, after string) {
	for from := 0; ; {
		at := strings.Index(s[from:], "</")
		if at < 0 {
			return s, ""
		}
		at += from
		from = at + 2
		if len(s) >= from+len(name) && strings.EqualFold(s[from:from+len(name)], name) {
			_, after, _ = strings.Cut(s[from:], ">")
			return s[:at], after
		}
	}
}
