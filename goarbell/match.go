// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
	"github.com/jpg/goardex/internal/phrase"
)

// matcher is the memory that one match needs.
type matcher struct {
	values []inside.Value
	item   []answer // by field
	left   goaring.Bitmap
	met    goaring.Bitmap
	union  goaring.Bitmap
	failed []uint32
	sets   []*goaring.Bitmap
	tokens []analysis.Token
	spots  []spot
	lists  [][]uint32
	finder phrase.Finder
}

// spot is a word of the item, and its position.
type spot struct {
	word string
	at   uint32
}

// answer is what the item says about a field.
type answer struct {
	set     bool
	strings []string
	numbers []inside.Number
	places  [][]uint32 // the positions of each of strings, if a wish has a phrase here
}

var matchers = sync.Pool{New: func() any { return new(matcher) }}

// release gives m back for another match, without what it points to.
func (m *matcher) release() {
	for i := range m.item {
		m.item[i].set = false
		clear(m.item[i].strings)
		m.item[i].strings, m.item[i].numbers = m.item[i].strings[:0], m.item[i].numbers[:0]
	}
	m.values, m.spots, m.tokens, m.sets = emptied(m.values), emptied(m.spots), emptied(m.tokens), emptied(m.sets)
	matchers.Put(m)
}

// emptied returns s without what is in it. It has to be called each time that s is used
// again. To clear all that s ever had room for would make every match slow after one with a
// very long text.
func emptied[T any](s []T) []T {
	clear(s)
	return s[:0]
}

// read takes in the item.
func (m *matcher) read(x *Index, values []goardex.Value) error {
	for len(m.item) < len(x.fields) {
		m.item = append(m.item, answer{})
	}
	m.values = inside.Values(m.values, values)
	for i, v := range m.values {
		if skipped(v.Field.Kind) {
			continue
		}
		n, err := x.number(specOf(v.Field))
		if err == nil {
			err = v.Err
		}
		if err == nil && slices.ContainsFunc(m.values[:i], func(w inside.Value) bool { return w.Field.Name == v.Field.Name }) {
			err = errors.New("given twice")
		}
		if err != nil {
			return fmt.Errorf("goarbell: field %q: %w", v.Field.Name, err)
		}
		a := &m.item[n]
		a.set = v.Set
		a.numbers = append(a.numbers, v.Numbers...)
		if v.Field.Kind != inside.Text {
			a.strings = append(a.strings, v.Strings...)
			for _, s := range v.Strings {
				if len(s) > maxWord {
					err = fmt.Errorf("a value of %d bytes; at most %d", len(s), maxWord)
				}
			}
		} else if err = m.analyze(a, v, x.phrased[n]); err == nil && x.phrased[n] {
			err = a.place(m.spots)
		}
		if err != nil {
			return fmt.Errorf("goarbell: field %q: %w", v.Field.Name, err)
		}
	}
	return nil
}

// analyze puts the different words of a text field in a.strings, in order. If a wish has a
// phrase here, it puts every word in m.spots too.
func (m *matcher) analyze(a *answer, v inside.Value, phrased bool) error {
	m.spots = emptied(m.spots)
	start, end := uint64(0), uint64(0) // of the positions of a text
	for _, text := range v.Strings {
		m.tokens = v.Field.Analyzer.Analyze(emptied(m.tokens), []byte(text))
		for _, t := range m.tokens {
			if len(t.Word) == 0 {
				return errors.New("the analyser gave an empty word")
			}
			if len(t.Word) > maxWord {
				continue // as in goardex
			}
			word := string(t.Word)
			a.strings = append(a.strings, word)
			if !phrased {
				continue
			}
			at := start + uint64(t.Position)
			if t.Position < 0 || at > math.MaxUint32 {
				return fmt.Errorf("the analyser gave a word the position %d", t.Position)
			}
			m.spots = append(m.spots, spot{word, uint32(at)})
			end = max(end, at)
		}
		if len(m.spots) > 0 {
			start = end + phrase.Between
		}
	}
	slices.Sort(a.strings)
	a.strings = slices.Compact(a.strings) // which clears what it leaves over
	return nil
}

// place records where each word is.
func (a *answer) place(spots []spot) error {
	for len(a.places) < len(a.strings) {
		a.places = append(a.places, nil)
	}
	for i := range a.strings {
		a.places[i] = a.places[i][:0]
	}
	for _, s := range spots {
		i, _ := slices.BinarySearch(a.strings, s.word)
		if n := len(a.places[i]); n > 0 && a.places[i][n-1] >= s.at {
			return errors.New("the analyser gave a word the same position twice, or went back")
		}
		a.places[i] = append(a.places[i], s.at)
	}
	return nil
}

// Match returns the numbers of the wishes that an item meets. The item is its
// values, no more than one for each field. A field that is left out, or has no
// values, is missing from the item. Keys, vectors and stored values are passed over.
//
// It writes the numbers to dst, reusing its memory, or to a new Bitmap if dst is
// nil. The Bitmap belongs to the caller, who can change it. If Match returns an
// error, dst is as it was.
func (x *Index) Match(dst *goaring.Bitmap, values ...goardex.Value) (*goaring.Bitmap, error) {
	m := matchers.Get().(*matcher)
	defer m.release()
	if err := m.read(x, values); err != nil {
		return nil, err
	}
	dst = goaring.Or(dst, x.ids, empty)
	for _, l := range x.layers {
		m.narrow(dst, l)
	}
	return dst, nil
}

// narrow takes the wishes out of dst whose clause in l the item does not meet.
func (m *matcher) narrow(dst *goaring.Bitmap, l *layer) {
	slots := l.slots()
	if len(slots) == 1 && slots[0].op == inside.In && slots[0].not {
		if named := m.named(slots[0], l.parts[0]); named != nil {
			goaring.AndNot(dst, dst, named)
		}
		return
	}

	var left *goaring.Bitmap // those with a clause here
	if l.free == nil {
		if left = goaring.And(&m.left, dst, l.asks); left.IsEmpty() {
			return
		}
	}
	apart := false
	met := goaring.Or(&m.met, cmp.Or(l.free, empty), empty)
	for i, s := range slots {
		switch s.op {
		case inside.In:
			named := cmp.Or(m.named(s, l.parts[i]), empty)
			if s.not {
				named = goaring.AndNot(&m.union, l.asks, named)
			}
			goaring.Or(met, met, named)
		case inside.Has:
			if m.item[s.field].set != s.not {
				return // all of them are met
			}
		default:
			apart = true
		}
	}
	switch {
	case l.free == nil:
		goaring.AndNot(left, left, met)
	case apart:
		left = goaring.AndNot(&m.left, dst, met)
	default:
		goaring.And(dst, dst, met)
		return
	}
	if apart {
		left = m.refused(l, slots, left)
	}
	goaring.AndNot(dst, dst, left)
}

// refused looks at each of some wishes of a layer, and returns those whose range, area or
// phrase the item does not meet.
func (m *matcher) refused(l *layer, slots []slot, wishes *goaring.Bitmap) *goaring.Bitmap {
	m.failed = m.failed[:0]
	at := l.asks.Cursor()
next:
	for wish := range wishes.All() {
		at.Seek(wish)
		n := at.Pos()
		for i, s := range slots {
			if s.apart() && m.admits(s, l.parts[i], int(n)) != s.not {
				continue next
			}
		}
		m.failed = append(m.failed, wish)
	}
	return goaring.Of(m.failed...)
}

// admits reports whether the item is in the range or area, or has the phrase, of
// the wish at place n in a layer.
func (m *matcher) admits(s slot, p part, n int) bool {
	a := &m.item[s.field]
	switch s.op {
	case inside.Range:
		return p.bounds[n].admit(a.numbers)
	case inside.Box, inside.Circle:
		return slices.ContainsFunc(a.numbers, func(at inside.Number) bool { return p.areas[n].Has(at.Place()) })
	}
	w := p.phrases[n]
	m.lists = m.lists[:0]
	for _, text := range w.texts {
		i, ok := slices.BinarySearch(a.strings, text)
		if !ok {
			return false
		}
		m.lists = append(m.lists, a.places[i])
	}
	return m.finder.Any(w.order, m.lists, w.near)
}

// named returns the wishes that name a value of the item, or nil if none does. It is not to
// be changed, and lasts until the next call.
func (m *matcher) named(s slot, p part) *goaring.Bitmap {
	m.sets = emptied(m.sets)
	for _, v := range m.item[s.field].strings {
		if set := p.values[v]; set != nil {
			m.sets = append(m.sets, set)
		}
	}
	switch len(m.sets) {
	case 0:
		return nil
	case 1:
		return m.sets[0]
	}
	return goaring.OrAll(&m.union, m.sets...)
}

// Explanation says whether an item meets a wish, or a part of one.
type Explanation struct {
	Match bool
	Name  string
	Parts []Explanation
}

// Explain says whether an item meets the wish with this number, and which parts
// of the wish it meets. The parts are not always as they were written: "not (a or
// b)" comes back as "not a" and "not b".
func (x *Index) Explain(wish uint32, values ...goardex.Value) (*Explanation, error) {
	if !x.ids.Contains(wish) {
		return nil, ErrNoWish
	}
	m := matchers.Get().(*matcher)
	defer m.release()
	if err := m.read(x, values); err != nil {
		return nil, err
	}
	e := &Explanation{Match: true, Name: "all of"}
	for _, l := range x.layers {
		if !l.asks.Contains(wish) {
			continue
		}
		c := Explanation{Name: "any of"}
		for i, s := range l.slots() {
			t := m.explain(x.fields[s.field], s, l, i, wish)
			c.Parts = append(c.Parts, t)
			c.Match = c.Match || t.Match
		}
		if len(c.Parts) == 1 {
			c = c.Parts[0]
		}
		e.Parts = append(e.Parts, c)
		e.Match = e.Match && c.Match
	}
	if len(e.Parts) == 1 {
		return &e.Parts[0], nil
	}
	return e, nil
}

func (m *matcher) explain(f spec, s slot, l *layer, i int, wish uint32) Explanation {
	e := Explanation{Name: f.name}
	a := m.item[s.field]
	switch s.op {
	case inside.In:
		var names []string
		for v, set := range l.parts[i].values {
			if set.Contains(wish) {
				names = append(names, strconv.Quote(v))
				e.Match = e.Match || slices.Contains(a.strings, v)
			}
		}
		slices.Sort(names)
		e.Name += " is " + strings.Join(names, " or ")
		if f.kind == inside.Text {
			e.Name = f.name + " has the word " + strings.Join(names, " or ")
		}
	case inside.Has:
		e.Match = a.set
		e.Name += " has a value"
	case inside.Range:
		n := int(l.asks.Rank(wish))
		e.Match = m.admits(s, l.parts[i], n)
		e.Name += " is " + l.parts[i].bounds[n].text(f.kind)
	case inside.Phrase:
		n := int(l.asks.Rank(wish))
		e.Match = m.admits(s, l.parts[i], n)
		e.Name += " has the phrase " + l.parts[i].phrases[n].text()
	case inside.Box, inside.Circle:
		n := int(l.asks.Rank(wish))
		e.Match = m.admits(s, l.parts[i], n)
		e.Name += " is " + areaText(&l.parts[i].areas[n])
	}
	if s.not {
		e.Match, e.Name = !e.Match, "not: "+e.Name
	}
	return e
}

func (w words) text() string {
	var b strings.Builder
	for i, text := range w.texts {
		if w.order[i].Gap > 1 {
			b.WriteString(" …")
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(text)
	}
	if w.near == 0 {
		return strconv.Quote(b.String())
	}
	return fmt.Sprintf("%q, with up to %d more words", b.String(), w.near)
}

func areaText(a *globe.Area) string {
	place := func(lat, lon int32) string {
		x, y := globe.Place{Lat: lat, Lon: lon}.Degrees()
		return fmt.Sprintf("%v, %v", x, y)
	}
	if a.Circle {
		return fmt.Sprintf("within %v metres of %s", a.Within, place(a.Center.Lat, a.Center.Lon))
	}
	return fmt.Sprintf("in the box from %s to %s", place(a.South, a.West), place(a.North, a.East))
}

func (b bounds) text(k inside.Kind) string {
	least, most := inside.Number(0), ^inside.Number(0)
	if k == inside.Float64 {
		least, most = inside.OfFloat(math.Inf(-1)), inside.OfFloat(math.Inf(1))
	}
	from, to := "", ""
	if b.low > 0 {
		from = endText("from ", "above ", b.low, b.low-1, k)
	}
	if b.high < ^inside.Number(0) {
		to = endText("up to ", "below ", b.high, b.high+1, k)
	}
	switch {
	case b.low > b.high || b.low > most || b.high < least:
		return "in an empty range"
	case b.low == b.high:
		return numberText(b.low, k)
	case from == "" && to == "":
		return "any number"
	case from != "" && strings.HasPrefix(to, "up to "):
		return from + strings.TrimPrefix(to, "up") // "from 1 to 2"
	case from != "" && to != "":
		return from + " and " + to
	}
	return from + to
}

// endText describes the end of a range, or the number beside it that is just out of the
// range. For a float64 that has the fewest digits: "below 10" is the same as "up to
// 9.999999999999998".
func endText(end, beside string, n, out inside.Number, k inside.Kind) string {
	in, shorter := numberText(n, k), numberText(out, k)
	if k == inside.Float64 && len(shorter) < len(in) {
		return beside + shorter
	}
	return end + in
}

func numberText(n inside.Number, k inside.Kind) string {
	switch k {
	case inside.Int64:
		return strconv.FormatInt(n.Int(), 10)
	case inside.Time:
		return time.UnixMilli(n.Int()).UTC().Format(time.RFC3339Nano)
	}
	return strconv.FormatFloat(n.Float(), 'g', -1, 64)
}
