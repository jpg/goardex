// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/globe"
	"github.com/jpg/goardex/internal/inside"
)

// assemble makes a file of three sections, with the right checksums.
func assemble(end uint32, sections ...[]byte) []byte {
	x := &Index{ids: empty, end: end}
	data := x.encode()[:headerSize+len(sectionTypes)*rowSize]
	for i, s := range sections {
		data = append(data, make([]byte, alignUp(len(data), sectionAlign)-len(data))...)
		row := data[headerSize+i*rowSize:]
		le.PutUint64(row[8:], uint64(len(data)))
		le.PutUint64(row[16:], uint64(len(s)))
		le.PutUint32(row[24:], crc32.Checksum(s, castagnoli))
		data = append(data, s...)
	}
	return sign(data)
}

func sign(data []byte) []byte {
	le.PutUint64(data[24:], uint64(len(data)))
	if table := headerSize + int(le.Uint32(data[12:]))*rowSize; table <= len(data) {
		le.PutUint32(data[20:], headerSum(data[:table]))
	}
	return data
}

// withSection adds a section after the others. There is room for its row in the zeros that
// follow the table.
func withSection(t *testing.T, data []byte, kind sectionType, field uint16, flags uint32) []byte {
	t.Helper()
	const news = "news"
	table := headerSize + len(sectionTypes)*rowSize
	if table%sectionAlign == 0 {
		t.Fatal("no room for another row")
	}
	data = append(data, make([]byte, alignUp(len(data), sectionAlign)-len(data))...)
	row := data[table:]
	le.PutUint32(data[12:], uint32(len(sectionTypes)+1))
	le.PutUint16(row, uint16(kind))
	le.PutUint16(row[2:], field)
	le.PutUint32(row[4:], flags)
	le.PutUint64(row[8:], uint64(len(data)))
	le.PutUint64(row[16:], uint64(len(news)))
	le.PutUint32(row[24:], crc32.Checksum([]byte(news), castagnoli))
	return sign(append(data, news...))
}

// A later version can add what a search does without, and this one still reads the file.
func TestUnknownSection(t *testing.T) {
	x, err := Open(withSection(t, sample(t), layersSection+1, 7, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(save(t, x.NewBuilder()), sample(t)) {
		t.Error("the file does not have the same wishes")
	}
	for _, c := range []struct {
		kind  sectionType
		field uint16
		flags uint32
		want  error
		text  string
	}{
		{layersSection + 1, 7, required, ErrVersion, "section type 4"},
		{layersSection + 1, 7, 2, ErrDamaged, "the spare bytes of section type 4"},
		{layersSection, noField, required, ErrDamaged, "section type 3 is out of order"},
		{wishesSection, noField, required, ErrDamaged, "section type 2 is out of order"},
		{0, noField, 0, ErrDamaged, "section type 0 is out of order"},
	} {
		if _, err := Open(withSection(t, sample(t), c.kind, c.field, c.flags)); !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.text) {
			t.Errorf("type %d: %v, want %s", c.kind, err, c.text)
		}
	}
}

func sample(t testing.TB) []byte {
	b := newBuilder(t)
	set(t, b, "ann", goardex.And(brand.In("Rolex", "Omega"), goardex.Or(city.In("Paris"), goardex.Not(city.Has())), year.From(1960), title.Match("montre", inFrench, inEnglish).Filter(), title.In(inFrench).Phrase("montre de plongée").Near(3).Filter(),
		shop.Within(1000, places[0]), shop.Box(places[0], places[1])))
	set(t, b, "ben", goardex.Not(brand.In("Acme")))
	return save(t, b)
}

func TestDamaged(t *testing.T) {
	good := sample(t)
	for i := range good {
		bad := bytes.Clone(good)
		bad[i] ^= 0x10
		if x, err := Open(bad); x != nil || !errors.Is(err, ErrDamaged) && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrVersion) {
			t.Fatalf("byte %d of %d changed: %v", i, len(good), err)
		}
		if x, err := Open(good[:i]); x != nil || !errors.Is(err, ErrDamaged) && !errors.Is(err, ErrFormat) {
			t.Fatalf("cut at %d of %d: %v", i, len(good), err)
		}
	}
}

func TestOpenRules(t *testing.T) {
	refuses := func(want error, text string, data []byte) {
		t.Helper()
		if x, err := Open(data); x != nil || !errors.Is(err, want) || !strings.Contains(fmt.Sprint(err), text) {
			t.Errorf("Open gave %v, %v; want %q", x, err, text)
		}
	}
	change := func(f func(data []byte) []byte) []byte { return sign(f(sample(t))) }

	refuses(ErrFormat, "", []byte("goardex\x00"))
	refuses(ErrDamaged, "too soon", []byte(magic))
	refuses(ErrVersion, "", change(func(d []byte) []byte { d[8] = formatVersion + 1; return d }))
	refuses(ErrDamaged, "4 sections", change(func(d []byte) []byte { d = d[:headerSize+3*rowSize]; d[12] = 4; return d }))
	refuses(ErrDamaged, "section type 0 is out of order", change(func(d []byte) []byte { d[12] = 4; return d }))
	refuses(ErrDamaged, "0 of its 3 sections", change(func(d []byte) []byte { d[12] = 0; return d }))
	refuses(ErrDamaged, "section type 2 is not as it should be", change(func(d []byte) []byte { d[headerSize] = 2; return d }))
	refuses(ErrDamaged, "section type 1 is not as it should be", change(func(d []byte) []byte { d[headerSize+4] = 0; return d }))
	refuses(ErrDamaged, "section type 1 is not as it should be", change(func(d []byte) []byte { d[headerSize+2] = 0; return d }))
	refuses(ErrDamaged, "the header's spare bytes", change(func(d []byte) []byte { d[headerSize-1] = 1; return d }))
	refuses(ErrDamaged, "the spare bytes of section type 1", change(func(d []byte) []byte { d[headerSize+28] = 1; return d }))
	refuses(ErrDamaged, "the spare bytes of section type 1", change(func(d []byte) []byte { d[headerSize+3*rowSize] = 1; return d }))
	refuses(ErrDamaged, "section type 2 is out of place", change(func(d []byte) []byte { d[headerSize+rowSize+8]++; return d }))
	refuses(ErrDamaged, "section type 3 does not agree", change(func(d []byte) []byte { d[len(d)-1]++; return d }))
	refuses(ErrDamaged, "follows the last section", change(func(d []byte) []byte { return append(d, 0) }))

	num := func(ns ...uint64) (b []byte) {
		for _, n := range ns {
			b = binary.AppendUvarint(b, n)
		}
		return b
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	str := func(s string) []byte { return appendString(nil, s) }
	ids := func(vs ...uint32) []byte { return appendSet(nil, goaring.Of(vs...)) }

	fields := join(num(5), str("brand"), []byte{byte(inside.Keyword)}, str("year"), []byte{byte(inside.Int64)}, str("title"), []byte{byte(inside.Text)}, str("plain"), num(1), str("shop"), []byte{byte(inside.Point)}, str("sold"), []byte{byte(inside.Bool)})
	wishes := join(ids(0, 1), str("ann"), str("ben"))
	in, inRange, hasIt := []byte{byte(inside.In)}, []byte{byte(inside.Range)}, []byte{byte(inside.Has)}
	hasPhrase, notHas := []byte{byte(inside.Phrase)}, []byte{byte(inside.Has) | notBit}
	watch := func(near, first, gap uint64) []byte {
		return join(num(near, 2, first), str("diving"), num(gap), str("watch"))
	}
	inBox, inCircle := []byte{byte(inside.Box)}, []byte{byte(inside.Circle)}
	place := func(lat, lon int32) uint64 { return globe.Place{Lat: lat, Lon: lon}.Pack() }
	two := func(a, b uint64) []byte { return le.AppendUint64(le.AppendUint64(nil, a), b) }
	rolex := join(num(1), str("Rolex"), ids(0))
	layer := func(parts ...[]byte) []byte { return join(append([][]byte{num(1, 0)}, parts...)...) }
	if _, err := Open(assemble(2, fields, wishes, layer(num(1, 0), in, ids(0), rolex))); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(assemble(2, fields, wishes, layer(num(2, 2), notHas, num(2), hasPhrase, ids(0), watch(1000, 0, 23)))); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		text                   string
		fields, wishes, layers []byte
	}{
		{"follows the fields", join(fields, num(0)), wishes, num(0)},
		{"two fields are called", join(num(2), str("a"), []byte{byte(inside.Bool)}, str("a"), []byte{byte(inside.Bool)}), wishes, num(0)},
		{"not declared", join(num(1), str("a"), []byte{byte(inside.Stored)}), wishes, num(0)},
		{"wrong number", []byte{0x80, 0}, wishes, num(0)}, // not the shortest form
		{"wrong number", num(200), wishes, num(0)},
		{"65536 fields", join(num(1<<16), make([]byte, 1<<16)), wishes, num(0)},
		{"too soon", join(num(1), num(5), []byte("abc")), wishes, num(0)},
		{"too soon", join(num(1), str("")), wishes, num(0)},
		{"wrong number", join(num(1), str("a"), []byte{byte(inside.Text)}, str("english"), num(1<<32)), wishes, num(0)},
		{"follows the wishes", fields, join(wishes, num(0)), num(0)},
		{"should not", fields, ids(5), num(0)},
		{"too few keys", fields, ids(0, 1), num(0)},
		{"wishes 0 and 1 have the same key", fields, join(ids(0, 1), str("ann"), str("ann")), num(0)},
		{"a set: ", fields, []byte("nonsense"), num(0)},
		{"follows the layers", fields, wishes, num(0, 0)},
		{"cannot be", fields, wishes, layer(num(1, 3), in, ids(0), rolex)},
		{"the value \"True\" of a bool", fields, wishes, layer(num(1, 4), in, ids(0), num(1), str("True"), ids(0))},
		{"cannot be", fields, wishes, layer(num(1, 0), []byte{byte(inside.Phrase)}, ids(0))},
		{"cannot be", fields, wishes, layer(num(1, 0), []byte{byte(inside.AtLeast)}, ids(0))},
		{"cannot be", fields, wishes, layer(num(1, 0), inRange, ids(0), make([]byte, 16))},
		{"cannot be", fields, wishes, layer(num(1, 1), in, ids(0), rolex)},
		{"cannot be", fields, wishes, layer(num(1, 2), inRange, ids(0), make([]byte, 16))},
		{"a phrase that cannot be", fields, wishes, layer(num(1, 2), hasPhrase, ids(0), num(0, 1, 0), str("watch"))},
		{"a phrase that cannot be", fields, wishes, layer(num(1, 2), hasPhrase, ids(0), watch(0, 1, 1))},
		{"a phrase that cannot be", fields, wishes, layer(num(1, 2), hasPhrase, ids(0), watch(1000, 0, 24))},
		{"a phrase that cannot be", fields, wishes, layer(num(1, 2), hasPhrase, ids(0), watch(0, 0, 1024))},
		{"wrong number", fields, wishes, layer(num(1, 2), hasPhrase, ids(0), watch(1001, 0, 1))},
		{"wrong number", fields, wishes, layer(num(1, 2), hasPhrase, ids(0, 1), watch(0, 0, 1))},
		{"cannot be", fields, wishes, layer(num(1, 1), inCircle, ids(0), two(place(0, 0), 0))},
		{"cannot be", fields, wishes, layer(num(1, 3), inRange, ids(0), make([]byte, 16))},
		{"an area that cannot be", fields, wishes, layer(num(1, 3), inCircle, ids(0), two(place(900_000_001, 0), 0))},
		{"an area that cannot be", fields, wishes, layer(num(1, 3), inCircle, ids(0), two(place(0, 0), math.Float64bits(math.Inf(1))))},
		{"an area that cannot be", fields, wishes, layer(num(1, 3), inBox, ids(0), two(place(5, 0), place(4, 0)))},
		{"an area that cannot be", fields, wishes, layer(num(1, 3), inBox, ids(0), two(place(5, 1_800_000_000), place(5, 0)))},
		{"an area that cannot be", fields, wishes, layer(num(1, 3), inBox, ids(0), two(place(5, 0), place(5, -1_800_000_001)))},
		{"too soon", fields, wishes, layer(num(1, 3), inBox, ids(0), make([]byte, 15))},
		{"conditions out of order", fields, wishes, layer(num(2, 1), hasIt, num(0), hasIt, ids(0))},
		{"layers out of order", fields, wishes, join(num(2, 0, 1, 0), hasIt, ids(0), num(0, 1, 0), hasIt, ids(0))},
		{"without the one before it", fields, wishes, join(num(1, 1, 1, 0), hasIt, ids(0))},
		{"without the one before it", fields, wishes, join(num(2, 0, 1, 0), hasIt, ids(0), num(1, 1, 1), hasIt, ids(0))},
		{"without the one before it", fields, wishes, join(num(2, 0, 1, 0), hasIt, ids(0), num(2, 1, 0), hasIt, ids(0))},
		{"should not", fields, wishes, join(num(2, 0, 1, 0), hasIt, ids(0), num(1, 1, 0), hasIt, ids(0, 1))}, // a second condition, and no first
		{"without wishes", fields, wishes, layer(num(1, 0), hasIt, ids())},
		{"should not", fields, wishes, layer(num(1, 0), hasIt, ids(2))},
		{"values out of order", fields, wishes, layer(num(1, 0), in, ids(0), num(2), str("b"), ids(0), str("a"), ids(0))},
		{"values out of order", fields, wishes, layer(num(1, 0), in, ids(0, 1), num(2), str("a"), ids(0), str("a"), ids(1))},
		{"no wish names", fields, wishes, layer(num(1, 0), in, ids(0), num(1), str("b"), ids())},
		{"should not", fields, wishes, layer(num(1, 0), in, ids(0), num(1), str("b"), ids(1))},
		{"too soon", fields, wishes, layer(num(1, 1), inRange, ids(0), make([]byte, 15))},
	} {
		refuses(ErrDamaged, c.text, assemble(2, c.fields, c.wishes, c.layers))
	}

	// After something wrong there is nothing left to read, and no memory is taken for it.
	const many = 60_000
	for text, data := range map[string][]byte{
		"fields":     assemble(2, join(num(many), str("a"), []byte{byte(inside.Bool)}, str("a"), []byte{200}, make([]byte, many)), wishes, num(0)),
		"conditions": assemble(2, fields, wishes, join(num(1, 0, many), num(1), hasIt, num(0), hasIt, make([]byte, many))),
		"words":      assemble(2, fields, wishes, join(layer(num(1, 2), hasPhrase, ids(0), num(0, many, 0), str("watch"), num(5000)), make([]byte, many))),
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		refuses(ErrDamaged, "", data)
		runtime.ReadMemStats(&after)
		if took := after.TotalAlloc - before.TotalAlloc; took > 1e6 {
			t.Errorf("%d wrong %s take %d bytes of memory", many, text, took)
		}
	}

	// Numbers can run far ahead of the wishes, and take no memory.
	x, err := Open(assemble(1<<32-1, fields, wishes, num(0)))
	if err != nil || x.End() != 1<<32-1 || x.Len() != 2 {
		t.Errorf("%v", err)
	}
	if err := x.NewBuilder().Set("cleo", goardex.Filter{}); err == nil {
		t.Error("a number too many")
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 3, errors.New("full") }

func TestWriteFails(t *testing.T) {
	if n, err := newBuilder(t).WriteTo(fullDisk{}); n != 3 || err == nil {
		t.Error(n, err)
	}
}

// Whatever Open accepts must give an Index that works.
func FuzzDamaged(f *testing.F) {
	cut := func(data []byte) (sections [3][]byte) {
		all, _, err := openSections(data)
		if err != nil {
			f.Fatal(err)
		}
		return [3][]byte(all)
	}
	r := rand.New(rand.NewPCG(5, 6))
	for n := range 6 {
		b := newBuilder(f)
		for i := range n * n {
			set(f, b, fmt.Sprint(i), randomFilter(r, 1))
		}
		s := cut(save(f, b))
		f.Add(uint32(n*n), s[0], s[1], s[2])
	}
	f.Fuzz(func(t *testing.T, end uint32, fields, wishes, layers []byte) {
		x, err := Open(assemble(end, fields, wishes, layers))
		if err != nil {
			if !errors.Is(err, ErrDamaged) {
				t.Fatal(err)
			}
			return
		}
		r := rand.New(rand.NewPCG(7, 8))
		b := x.NewBuilder()
		if x.Has(brand) && x.End() < 1<<32-1 {
			set(t, b, "new", brand.In("u"))
		}
		y := b.Index()
		z := open(t, save(t, b))
		x.Fields()
		for range 10 {
			var item []goardex.Value
			for _, v := range randomItem(r) {
				if _, err := x.number(specOf(inside.Values(nil, []goardex.Value{v})[0].Field)); err == nil {
					item = append(item, v)
				}
			}
			got, err := y.Match(nil, item...)
			if err != nil {
				t.Fatal(err)
			}
			again, err := z.Match(nil, item...)
			if err != nil || !goaring.Equal(got, again) {
				t.Fatal("saving and opening changed the matches")
			}
			for wish := range got.All() {
				if e, err := y.Explain(wish, item...); err != nil || !e.Match {
					t.Fatal("Match and Explain disagree")
				}
			}
		}
	})
}
