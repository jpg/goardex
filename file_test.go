// SPDX-License-Identifier: Apache-2.0

package goardex_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/plain"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/rank"
)

func build(t testing.TB, fields []goardex.Field, docs ...[]goardex.Value) []byte {
	t.Helper()
	b, err := goardex.NewBuilder(fields...)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if err := b.Add(d...); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	n, err := b.WriteTo(&buf)
	if err != nil || n != int64(buf.Len()) {
		t.Fatalf("WriteTo = %d, %v; wrote %d", n, err, buf.Len())
	}
	return buf.Bytes()
}

func open(t testing.TB, data []byte) *goardex.Index {
	t.Helper()
	ix, err := goardex.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Verify(); err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestSameBytes(t *testing.T) {
	a := newCorpus(t, rand.New(rand.NewPCG(3, 3)), 200)
	b := newCorpus(t, rand.New(rand.NewPCG(3, 3)), 200)
	if !bytes.Equal(a.data, b.data) {
		t.Error("the same documents gave different bytes")
	}
}

// Data need not start at a suitable address.
func TestUnaligned(t *testing.T) {
	c := newCorpus(t, rand.New(rand.NewPCG(4, 4)), 100)
	for shift := range 8 {
		ix := open(t, append(make([]byte, shift), c.data...)[shift:])
		vec, err := fVec.Column(ix)
		if err != nil {
			t.Fatal(err)
		}
		for i, d := range c.docs {
			if v, _ := vec.At(goardex.Doc(i)); !slices.Equal(v, d.vec) {
				t.Fatalf("shift %d: vector %d is %v, want %v", shift, i, v, d.vec)
			}
		}
	}
}

func TestSplit(t *testing.T) {
	ctx := context.Background()
	write := func(seed uint64) (one, two []byte) {
		b, err := goardex.NewBuilder(allFields...)
		if err != nil {
			t.Fatal(err)
		}
		r := rand.New(rand.NewPCG(seed, 5))
		for i := range 50 {
			d := randomDocument(r, i, vocabulary(20))
			if err := b.Add(d.values()...); err != nil {
				t.Fatal(err)
			}
		}
		var first, second bytes.Buffer
		if err := b.WriteSplit(&first, &second, fCard, fBody); err != nil {
			t.Fatal(err)
		}
		if err := b.WriteSplit(&first, &second, goardex.Stored("other")); !errors.Is(err, goardex.ErrField) {
			t.Errorf("splitting off a field that is not there: %v", err)
		}
		if err := b.WriteSplit(&first, &second, goardex.Keyword("card")); !errors.Is(err, goardex.ErrFieldType) {
			t.Errorf("splitting off a field of another type: %v", err)
		}
		if err := b.WriteSplit(&first, &second, goardex.Multilingual("body")); err == nil {
			t.Error("splitting off a field without languages")
		}
		return first.Bytes(), second.Bytes()
	}
	one, two := write(1)
	_, stranger := write(2)
	ix := open(t, one)
	if err := ix.Check(fTitle, fVec); err != nil {
		t.Error(err)
	}
	if ix.Has(fCard) || !errors.Is(ix.Check(fCard), goardex.ErrOtherFile) {
		t.Errorf("a field in the other file: %v", ix.Check(fCard))
	}
	if _, err := ix.Search(ctx, goardex.Request{Query: fBody.Match("w1")}); !errors.Is(err, goardex.ErrOtherFile) {
		t.Errorf("searching the other file: %v", err)
	}
	both, err := ix.Join(two)
	if err != nil {
		t.Fatal(err)
	}
	if err := both.Verify(); err != nil {
		t.Error(err)
	}
	if err := both.Check(allFields...); err != nil {
		t.Error(err)
	}
	if _, err := both.Search(ctx, goardex.Request{Query: fBody.Match("w1")}); err != nil {
		t.Error(err)
	}
	if _, err := ix.Join(stranger); err == nil {
		t.Error("joined a file from another build")
	}
	if _, err := both.Join(two); err == nil {
		t.Error("joined the same file twice")
	}
	if ix.Has(fCard) {
		t.Error("Join changed the index")
	}
}

// A search needs the keys, to put equal matches in order.
func TestSplitKey(t *testing.T) {
	b, err := goardex.NewBuilder(fID, fTier)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Add(fID.Value("a"), fTier.Value(1)); err != nil {
		t.Fatal(err)
	}
	var first, second bytes.Buffer
	if err := b.WriteSplit(&first, &second, fID); err != nil {
		t.Fatal(err)
	}
	ix := open(t, first.Bytes())
	if _, err := ix.Search(t.Context(), goardex.Request{}); !errors.Is(err, goardex.ErrOtherFile) {
		t.Errorf("Search: %v", err)
	}
	if _, err := ix.Lookup("a"); !errors.Is(err, goardex.ErrOtherFile) {
		t.Errorf("Lookup: %v", err)
	}
	if ix, err = ix.Join(second.Bytes()); err != nil {
		t.Fatal(err)
	}
	if doc, err := ix.Lookup("a"); doc != 0 || err != nil {
		t.Errorf("Lookup in both: %d, %v", doc, err)
	}
	if res, err := ix.Search(t.Context(), goardex.Request{}); err != nil || res.Total != 1 {
		t.Errorf("Search of both: %+v, %v", res, err)
	}
}

// What an index lacks cannot be read from it.
func TestAbsentFields(t *testing.T) {
	ix := open(t, build(t, []goardex.Field{fTier}))
	if _, err := ix.Lookup("a"); !errors.Is(err, goardex.ErrField) {
		t.Errorf("Lookup without a key: %v", err)
	}
	if err := ix.Check(goardex.Multilingual("title")); err == nil {
		t.Error("Check of a field without languages")
	}
	_, counts := fTags.Counts(ix)
	_, id := fID.Column(ix)
	_, tags := fTags.Column(ix)
	_, price := fPrice.Column(ix)
	_, open := fOpen.Column(ix)
	_, vec := fVec.Column(ix)
	_, card := fCard.Column(ix)
	for i, err := range []error{counts, id, tags, price, open, vec, card} {
		if !errors.Is(err, goardex.ErrField) {
			t.Errorf("read %d: %v", i, err)
		}
	}
}

func TestFieldNames(t *testing.T) {
	for i, f := range allFields {
		want := strings.Fields("id title body brand tags tier sizes price when open vec half card at shops")[i]
		if f.Name() != want {
			t.Errorf("%s is called %s", want, f.Name())
		}
	}
	if f := goardex.Multilingual("title"); f.Name() != "title" {
		t.Error(f.Name())
	}
}

type otherVersion struct{ analysis.Analyzer }

func (otherVersion) Version() uint32 { return 99 }

func TestDeclarations(t *testing.T) {
	ix := open(t, build(t, []goardex.Field{fID, fTitle, fVec}))
	for _, test := range []struct {
		field goardex.Field
		want  error
	}{
		{fTitle, nil},
		{goardex.Text("missing", plain.Analyzer), goardex.ErrField},
		{goardex.Keyword("title"), goardex.ErrFieldType},
		{goardex.Text("title", plain.Analyzer), goardex.ErrAnalyzer},
		{goardex.Text("title", otherVersion{whitespace.Analyzer}), goardex.ErrAnalyzer},
		{goardex.Text("title", nil), goardex.ErrAnalyzer},
		{goardex.Vector("vec", 12), goardex.ErrFieldType},
		{fVec.Compact(), nil},
	} {
		if err := ix.Check(test.field); !errors.Is(err, test.want) || ix.Has(test.field) != (test.want == nil) {
			t.Errorf("Check(%#v) = %v, want %v", test.field, err, test.want)
		}
	}

	many := make([]goardex.Field, 65536)
	for i := range many {
		many[i] = goardex.Bool(fmt.Sprint(i))
	}
	if _, err := goardex.NewBuilder(many[1:]...); err != nil {
		t.Error(err)
	}
	for name, fields := range map[string][]goardex.Field{
		"two keys":     {fID, goardex.Key("other")},
		"same name":    {fTitle, goardex.Keyword("title")},
		"no name":      {goardex.Keyword("")},
		"bad name":     {goardex.Keyword("\xff")},
		"long name":    {goardex.Keyword(strings.Repeat("x", 256))},
		"no analyser":  {goardex.Text("a", nil)},
		"no numbers":   {goardex.Vector("a", 0)},
		"many numbers": {goardex.Vector("a", 65536)},
		"zero field":   {goardex.Int64Field{}},
		"bad analyser": {goardex.Text("a", without{whitespace.Analyzer, "\xff"})},
		"many fields":  many,
	} {
		if _, err := goardex.NewBuilder(fields...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestAddErrors(t *testing.T) {
	b, err := goardex.NewBuilder(fID, fTitle, fPrice, fVec, fWhen, fTags)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Add(fID.Value("a"), fTitle.Value("one two")); err != nil {
		t.Fatal(err)
	}
	inf := float32(math.Inf(1))
	vec := func(x float32) []float32 { return append(make([]float32, 10), x) }
	for name, values := range map[string][]goardex.Value{
		"no key":          {fTitle.Value("x")},
		"same key":        {fID.Value("a")},
		"unknown field":   {fID.Value("b"), fBody.Value("x")},
		"other type":      {fID.Value("b"), goardex.Keyword("title").Value("x")},
		"other analyser":  {fID.Value("b"), goardex.Text("title", plain.Analyzer).Value("x")},
		"twice":           {fID.Value("b"), fTitle.Value("three"), fTitle.Value("four")},
		"NaN":             {fID.Value("b"), fTitle.Value("three"), fPrice.Value(1, math.NaN())},
		"dimensions":      {fID.Value("b"), fVec.Value([]float32{1})},
		"infinite vector": {fID.Value("b"), fVec.Value(vec(inf))},
		"NaN vector":      {fID.Value("b"), fVec.Value(vec(float32(math.NaN())))},
		"far time":        {fID.Value("b"), fWhen.Value(time.Unix(math.MaxInt64/10, 0))},
		"long keyword":    {fID.Value("b"), fTags.Value(strings.Repeat("x", 65536))},
		"zero value":      {fID.Value("b"), {}},
	} {
		if err := b.Add(values...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if err := b.Add(fID.Value("b"), fTags.Value(strings.Repeat("x", 65535), "")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := b.WriteTo(&buf); err != nil {
		t.Fatal(err)
	}
	want := build(t, []goardex.Field{fID, fTitle, fPrice, fVec, fWhen, fTags},
		[]goardex.Value{fID.Value("a"), fTitle.Value("one two")},
		[]goardex.Value{fID.Value("b"), fTags.Value("", strings.Repeat("x", 65535))})
	if !bytes.Equal(buf.Bytes(), want) {
		t.Error("a refused document left something behind")
	}
	open(t, want)
}

func TestEdgeNumbers(t *testing.T) {
	ctx := context.Background()
	n, f, w := goardex.Int64("n"), goardex.Float64("f"), goardex.Time("w")
	ix := open(t, build(t, []goardex.Field{n, f, w},
		[]goardex.Value{n.Value(math.MinInt64), f.Value(math.Inf(-1)), w.Value(time.Time{})},
		[]goardex.Value{n.Value(math.MaxInt64), f.Value(math.Inf(1)), w.Value(time.UnixMicro(-1))},
		[]goardex.Value{n.Value(0), f.Value(math.Copysign(0, -1)), w.Value(time.UnixMilli(5))},
	))
	for name, test := range map[string]struct {
		f    goardex.Filter
		want []uint32
	}{
		"from least":    {n.From(math.MinInt64), []uint32{0, 1, 2}},
		"after most":    {n.After(math.MaxInt64), nil},
		"before least":  {n.Before(math.MinInt64), nil},
		"up to least":   {n.UpTo(math.MinInt64), []uint32{0}},
		"after least":   {n.After(math.MinInt64), []uint32{1, 2}},
		"upside down":   {n.Range(goardex.Including[int64](5), goardex.Including[int64](-5)), nil},
		"zero":          {f.Range(goardex.Including(0.0), goardex.Including(0.0)), []uint32{2}},
		"minus zero":    {f.From(math.Copysign(0, -1)), []uint32{1, 2}},
		"below inf":     {f.Before(math.Inf(1)), []uint32{0, 2}},
		"rounded down":  {w.Before(time.UnixMilli(0)), []uint32{0, 1}},
		"finer than ms": {w.From(time.UnixMicro(5400)), []uint32{2}},
	} {
		got, err := ix.NewSearcher().Matches(ctx, nil, goardex.Query{}, test.f)
		if err != nil || !goaring.Equal(got, goaring.Of(test.want...)) {
			t.Errorf("%s: %v, %v; want %v", name, slices.Collect(got.All()), err, test.want)
		}
	}
	if _, err := ix.Search(ctx, goardex.Request{Filter: f.From(math.NaN())}); err == nil {
		t.Error("a range from NaN")
	}
	several := open(t, build(t, []goardex.Field{f}, []goardex.Value{f.Value(2, math.Inf(1), -1.5, 2)}))
	if col, err := f.Column(several); err != nil || !slices.Equal(slices.Collect(col.All(0)), []float64{-1.5, 2, math.Inf(1)}) {
		t.Errorf("several numbers came back as %v, %v", slices.Collect(col.All(0)), err)
	}
	zeros, err := f.Column(ix)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := zeros.At(2); math.Signbit(v) {
		t.Error("-0 was kept")
	}
	// The distance between the ends of int64 does not fit an int64.
	res, err := ix.Search(ctx, goardex.Request{Limit: 3, Rank: rank.Linear(n, math.MinInt64, math.MaxInt64)})
	if err != nil || res.Hits[0].Doc != 0 || res.Hits[0].Score != 1 || res.Hits[2].Score != 0 {
		t.Errorf("%+v, %v", res, err)
	}
}

func TestVectorForms(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const dims = 32
	vectors := make([][]float32, 40)
	for i := range vectors {
		vectors[i] = make([]float32, dims)
		for j := range vectors[i] {
			vectors[i][j] = float32(r.NormFloat64())
		}
	}
	vectors[3] = make([]float32, dims)
	write := func(f goardex.VectorField, change func(float32) float32) (int, *goardex.Index) {
		var docs [][]goardex.Value
		for _, v := range vectors {
			v = slices.Clone(v)
			for j := range v {
				v[j] = change(v[j])
			}
			docs = append(docs, []goardex.Value{f.Value(v)})
		}
		data := build(t, []goardex.Field{f}, docs...)
		return len(data), open(t, data)
	}
	same := func(x float32) float32 { return x }
	short := func(x float32) float32 { return math.Float32frombits(math.Float32bits(x)&^0xffff) * 0.3 }
	f := goardex.Vector("v", dims)
	full, _ := write(f, same)
	compact, ix := write(f.Compact(), same)
	fits, _ := write(f, short)
	if compact != fits || full-compact != len(vectors)*(2*dims-4) {
		t.Errorf("sizes %d in full, %d compact, %d where it fits", full, compact, fits)
	}
	col, err := f.Column(ix)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range vectors {
		got, _ := col.At(goardex.Doc(i))
		for j := range v {
			if math.Abs(float64(got[j]-v[j])) > math.Abs(float64(v[j]))/256 {
				t.Fatalf("vector %d: %v, want %v", i, got[j], v[j])
			}
		}
	}
	// Numbers near the ends of float32 have squares outside it.
	for _, scale := range []float32{1e-25, 1e25} {
		_, ix := write(f, func(x float32) float32 { return x * scale })
		q := slices.Clone(vectors[0])
		res, err := ix.Search(context.Background(), goardex.Request{Rank: rank.Similar(f, q), Limit: len(vectors)})
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range res.Hits {
			if want := cosine(q, vectors[h.Doc]); math.Abs(h.Score-want) > 1e-6 {
				t.Errorf("scale %v: similarity of %d is %v, want %v", scale, h.Doc, h.Score, want)
			}
		}
	}
}

func TestSearchErrors(t *testing.T) {
	c := newCorpus(t, rand.New(rand.NewPCG(9, 9)), 60)
	var without goardex.Doc
	for c.docs[without].vec != nil {
		without++
	}
	goardex.SkipFrom(c.ix, 0)
	nan, absent := math.NaN(), goardex.Keyword("x")
	for name, test := range map[string]struct {
		r    goardex.Request
		want error
	}{
		"negative limit":  {goardex.Request{Limit: -1}, nil},
		"k1":              {goardex.Request{BM25: &goardex.BM25{K1: nan}}, nil},
		"b":               {goardex.Request{BM25: &goardex.BM25{B: 2}}, nil},
		"weight":          {goardex.Request{Query: fTitle.Match("w1").Weight(-1)}, nil},
		"score":           {goardex.Request{Query: goardex.Everything(nan)}, nil},
		"field":           {goardex.Request{Query: goardex.Text("x", plain.Analyzer).Match("x")}, goardex.ErrField},
		"type":            {goardex.Request{Filter: goardex.Keyword("tier").In("x")}, goardex.ErrFieldType},
		"document":        {goardex.Request{Filter: goardex.Docs(60)}, goardex.ErrNoDocument},
		"bitmap":          {goardex.Request{Filter: goardex.Bitmap(goaring.Of(60))}, goardex.ErrNoDocument},
		"nil bitmap":      {goardex.Request{Filter: goardex.Bitmap(nil)}, nil},
		"several, sorted": {goardex.Request{Sort: []goardex.Order{fSizes.Ascending()}}, nil},
		"several, ranked": {goardex.Request{Rank: rank.Gauss(fSizes, 0, 1)}, nil},
		"empty order":     {goardex.Request{Sort: []goardex.Order{{}}}, nil},
		"no vector":       {goardex.Request{Rank: rank.Like(fVec, without)}, goardex.ErrNoVector},
		"like nobody":     {goardex.Request{Rank: rank.Like(fVec, 60)}, goardex.ErrNoDocument},
		"closest nobody":  {goardex.Request{Rank: rank.Closest(60)}, goardex.ErrNoDocument},
		"dimensions":      {goardex.Request{Rank: rank.Similar(fVec, make([]float32, 3))}, goardex.ErrFieldType},
		"scale":           {goardex.Request{Rank: rank.Gauss(fPrice, 0, 0)}, nil},
		"decay":           {goardex.Request{Rank: rank.Exp(fPrice, 0, 1).To(1)}, nil},
		"offset":          {goardex.Request{Rank: rank.Exp(fPrice, 0, 1).Offset(-1)}, nil},
		"signal weight":   {goardex.Request{Rank: rank.Text().Weight(nan)}, nil},
		"NaN from a Func": {goardex.Request{Rank: rank.Func(func(rank.Match) float64 { return nan })}, nil},
		"nil Func":        {goardex.Request{Rank: rank.Func(nil)}, nil},
		"has":             {goardex.Request{Filter: absent.Has()}, goardex.ErrField},
		"and":             {goardex.Request{Filter: goardex.And(fSizes.From(1), absent.Has())}, goardex.ErrField},
		"words and has":   {goardex.Request{Query: fBody.Match("w0"), Filter: absent.Has(), Limit: 1}, goardex.ErrField},
		"words and range": {goardex.Request{Query: fBody.Match("w0"), Filter: goardex.And(fSizes.From(1), absent.Has()), Limit: 1}, goardex.ErrField},
		"range":           {goardex.Request{Filter: goardex.Int64("x").From(1)}, goardex.ErrField},
		"or":              {goardex.Request{Filter: goardex.Or(fSizes.From(1), absent.Has())}, goardex.ErrField},
		"not":             {goardex.Request{Filter: goardex.Not(absent.Has())}, goardex.ErrField},
		"all":             {goardex.Request{Query: goardex.All(fTitle.Match("w1"), absent.In("x").Score(1))}, goardex.ErrField},
		"any":             {goardex.Request{Query: goardex.Any(fTitle.MatchAll("w1"), absent.In("x").Score(1))}, goardex.ErrField},
		"must":            {goardex.Request{Query: absent.In("x").Score(1).Optional(fTitle.Match("w1"))}, goardex.ErrField},
		"optional":        {goardex.Request{Query: fTitle.Match("w1").Optional(absent.In("x").Score(1))}, goardex.ErrField},
		"weight of any":   {goardex.Request{Query: goardex.Any(fTitle.Match("w1")).Weight(-1)}, nil},
		"huge text score": {goardex.Request{Query: fTitle.Match("w1").Weight(math.MaxFloat64)}, nil},
		"sort":            {goardex.Request{Sort: []goardex.Order{absent.Ascending()}}, goardex.ErrField},
		"floor":           {goardex.Request{Rank: rank.TextOverBest(-1)}, nil},
		"signal's field":  {goardex.Request{Rank: rank.Sum(rank.Gauss(goardex.Float64("x"), 0, 1))}, goardex.ErrField},
		"origin":          {goardex.Request{Rank: rank.Gauss(fPrice, nan, 1)}, nil},
		"infinite origin": {goardex.Request{Rank: rank.Gauss(fPrice, math.Inf(1), 1)}, nil},
		"missing value":   {goardex.Request{Rank: rank.Gauss(fPrice, 0, 1).Missing(nan)}, nil},
		"other value":     {goardex.Request{Rank: rank.Lookup(fTier, nil, nan)}, nil},
		"far time":        {goardex.Request{Rank: rank.Lookup(fWhen, map[time.Time]float64{time.Unix(math.MaxInt64/10, 0): 1}, 0)}, nil},
		"level":           {goardex.Request{Rank: rank.Closest(0, rank.Level(nan, fBrand))}, nil},
		"level's field":   {goardex.Request{Rank: rank.Closest(0, rank.Level(1, absent))}, goardex.ErrField},
	} {
		s := c.ix.NewSearcher()
		_, err := s.Search(context.Background(), test.r)
		if err == nil || test.want != nil && !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", name, err, test.want)
		}
		if _, other := s.Explain(context.Background(), test.r, 0); (err == nil) != (other == nil) && !strings.HasPrefix(name, "several") {
			t.Errorf("%s: %v, but Explain gives %v", name, err, other)
		}
	}
	s := c.ix.NewSearcher()
	for name, q := range map[string]goardex.Query{
		"flat": goardex.Text("x", plain.Analyzer).Match("x"), "all": goardex.All(absent.In("x").Score(1)),
	} {
		if _, err := s.Count(context.Background(), q, goardex.Filter{}); !errors.Is(err, goardex.ErrField) {
			t.Errorf("Count of %s: %v", name, err)
		}
		if _, err := s.Matches(context.Background(), nil, q, goardex.Filter{}); !errors.Is(err, goardex.ErrField) {
			t.Errorf("Matches of %s: %v", name, err)
		}
	}
	if _, err := s.Explain(context.Background(), goardex.Request{}, 60); !errors.Is(err, goardex.ErrNoDocument) {
		t.Errorf("Explain of nobody: %v", err)
	}
	// A weight of 0 keeps a signal from being worked out at all.
	bad := rank.Func(func(rank.Match) float64 { return nan }).Weight(0)
	if res, err := c.ix.Search(context.Background(), goardex.Request{Rank: bad, Limit: 1}); err != nil || res.Hits[0].Score != 0 {
		t.Errorf("a signal of weight 0: %+v, %v", res, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.ix.Search(ctx, goardex.Request{}); !errors.Is(err, context.Canceled) {
		t.Errorf("after the context ended: %v", err)
	}
	if _, err := c.ix.Lookup("nobody"); !errors.Is(err, goardex.ErrNoDocument) {
		t.Errorf("Lookup of nobody: %v", err)
	}
}

func TestOpenErrors(t *testing.T) {
	data := newCorpus(t, rand.New(rand.NewPCG(6, 6)), 5).data
	for _, b := range [][]byte{nil, data[:63], []byte(strings.Repeat("not an index", 20))} {
		if _, err := goardex.Open(b); !errors.Is(err, goardex.ErrFormat) {
			t.Errorf("Open of %d bytes: %v", len(b), err)
		}
	}
	newer := slices.Clone(data)
	newer[8] = 200
	if _, err := goardex.Open(newer); !errors.Is(err, goardex.ErrVersion) {
		t.Errorf("Open of a newer file: %v", err)
	}
	for size := 64; size < len(data); size += 1 + len(data)/500 {
		if _, err := goardex.Open(data[:size]); !errors.Is(err, goardex.ErrDamaged) {
			t.Errorf("Open of %d bytes of %d: %v", size, len(data), err)
		}
	}
}

// useAll reads everything it can from an index that may be damaged. It must
// not panic, and every error must say what is wrong. That takes longer with several files.
func useAll(t testing.TB, data []byte, several bool) {
	ok := func(err error) {
		t.Helper()
		for _, want := range []error{goardex.ErrDamaged, goardex.ErrVersion, goardex.ErrFormat, goardex.ErrField,
			goardex.ErrFieldType, goardex.ErrAnalyzer, goardex.ErrNoPositions, goardex.ErrNoDocument, goardex.ErrNoVector, goardex.ErrOtherFile} {
			if errors.Is(err, want) {
				return
			}
		}
		if err != nil && !strings.Contains(err.Error(), "score of") && !strings.Contains(err.Error(), "several values") &&
			!strings.Contains(err.Error(), "different fields") &&
			!strings.Contains(err.Error(), "vector") {
			t.Fatalf("a damaged file gave %v", err)
		}
	}
	ix, err := goardex.Open(data)
	if err != nil {
		ok(err)
		return
	}
	if ix.Len() > 10000 {
		return
	}
	readAll(ix, ok)
	if !several {
		return
	}
	// The same in several files, some of whose documents are deleted.
	whole := soundIndex(t)
	for _, files := range [][]*goardex.Index{{ix, whole}, {whole, ix}} {
		joined, err := goardex.Compose(files, []*goaring.Bitmap{goaring.Of(1, 2), nil})
		ok(err)
		if err != nil {
			continue
		}
		readAll(joined, ok)
		var out bytes.Buffer
		if err := goardex.Merge(&out, joined); err != nil {
			ok(err)
			continue
		}
		merged, err := goardex.Open(out.Bytes())
		ok(err)
		if err == nil {
			ok(merged.Verify())
		}
	}
}

var soundIndex = func() func(testing.TB) *goardex.Index {
	var once sync.Once
	var ix *goardex.Index
	return func(t testing.TB) *goardex.Index {
		once.Do(func() { ix = newCorpus(t, rand.New(rand.NewPCG(5, 8)), 20).ix })
		return ix
	}
}()

func readAll(ix *goardex.Index, ok func(error)) {
	ok(ix.Verify())
	ix.Fields()
	ctx := context.Background()
	goardex.SkipFrom(ix, 0)
	requests := []goardex.Request{
		{Query: goardex.Any(fTitle.Match("w1 w4 w9"), fBody.Match("w0 w1 w4").Weight(2)), Limit: 3},
		{Query: fBody.Phrase("w0 w1").Near(9), Limit: 3},
		{Query: goardex.Any(fBody.MatchInside("w1 1"), fBody.MatchInside("ord"), fBody.MatchInside("w10"), fTitle.MatchInside("w1")), Limit: 3},
		{Filter: goardex.Or(fAt.Within(1e6, geneva), fShops.Box(goardex.LatLon{Lat: -20, Lon: 170}, goardex.LatLon{Lon: -170})),
			Rank: rank.Gauss(fShops, suva, 1e5), Sort: []goardex.Order{fAt.Nearest(geneva), fShops.Nearest(suva)}, Limit: 5},
		{Query: fBody.Match("w0 w1 w4 w9"), Limit: 3, Filter: fSizes.From(3), Rank: rank.Product(rank.TextOverBest(0), rank.Gauss(fWhen, epoch, time.Hour))},
		{Query: goardex.Any(fTitle.Match("w1 w4 w9"), fBody.MatchAll("w0 w1").Weight(2), fBody.MatchAtLeast(2, "w0 w1 w4")), Limit: 9},
		{Filter: goardex.Or(fTags.In("w1", "w0"), fBrand.In("b1"), fSizes.From(3)), Sort: []goardex.Order{fBrand.Ascending(), fTier.Descending()}, Limit: 5},
		{Filter: goardex.And(fPrice.From(0), fWhen.Before(epoch), goardex.Not(fOpen.Is(true)), fCard.Has()), Limit: 5},
		{Rank: rank.Sum(rank.Gauss(fWhen, epoch, time.Hour), rank.Lookup(fBrand, map[string]float64{"b1": 1}, 0), rank.Lookup(fTier, map[int64]float64{1: 1}, 0)), Limit: 5},
		{Filter: fTier.From(1), Refine: []goardex.Filter{fTags.In("w1")}, Tally: []goardex.Tally{fTags.Tally(3), fBrand.Tally(0), fSizes.Tally(0, 9), fPrice.Tally(0)}},
		{Rank: rank.Similar(fVec, []float32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}), Limit: 5},
		{Rank: rank.Sum(rank.Like(fHalf, 0), rank.Closest(1, rank.Level(1, fBrand, fTags.Largest()))), Limit: 5},
		{Rank: rank.Closest(goardex.Doc(max(0, ix.End()-1)), rank.Level(1, fTags.Largest())), Limit: 5},
	}
	for _, r := range requests {
		_, err := ix.Search(ctx, r)
		ok(err)
		_, err = ix.NewSearcher().Matches(ctx, nil, r.Query, r.Filter)
		ok(err)
		if ix.Len() > 0 {
			_, err = ix.NewSearcher().Explain(ctx, r, 0)
			ok(err)
		}
	}
	_, err := ix.Lookup("1")
	ok(err)
	_, err = fTags.Counts(ix)
	ok(err)
	readColumn(ix, fID.Column, ok)
	readColumn(ix, fTags.Column, ok)
	readColumn(ix, fSizes.Column, ok)
	readColumn(ix, fPrice.Column, ok)
	readColumn(ix, fWhen.Column, ok)
	readColumn(ix, fOpen.Column, ok)
	readColumn(ix, fVec.Column, ok)
	readColumn(ix, fHalf.Column, ok)
	readColumn(ix, fCard.Column, ok)
	readColumn(ix, fAt.Column, ok)
	readColumn(ix, fShops.Column, ok)
}

func readColumn[T any](ix *goardex.Index, column func(*goardex.Index) (goardex.Column[T], error), ok func(error)) {
	c, err := column(ix)
	ok(err)
	if err != nil {
		return
	}
	for d := range ix.End() {
		c.At(d)
		for range c.All(d) {
		}
	}
}

func FuzzDamaged(f *testing.F) {
	for i := range uint64(3) {
		c := newCorpus(f, rand.New(rand.NewPCG(i, 8)), []int{0, 3, 200}[i])
		f.Add(c.data, uint32(100), byte(1))
		f.Add(c.data, uint32(len(c.data)/2), byte(0xff))
	}
	f.Fuzz(func(t *testing.T, data []byte, at uint32, flip byte) {
		data = slices.Clone(data)
		if len(data) > 0 {
			data[int(uint64(at)%uint64(len(data)))] ^= flip
		}
		goardex.Reseal(data)
		useAll(t, data, at%8 == 0)
	})
}

// One changed byte anywhere must be found by Verify, and must do no harm to a
// program that does not call it.
func TestDamaged(t *testing.T) {
	data := newCorpus(t, rand.New(rand.NewPCG(2, 8)), 200).data
	step := 1 + len(data)/4000
	if testing.Short() || raceDetector {
		step *= 10
	}
	inParts(t, len(data), func(t *testing.T, r *rand.Rand, from, to int) {
		for at := from; at < to; at += 1 + r.IntN(step) {
			bad := slices.Clone(data)
			bad[at] ^= byte(1 + r.IntN(255))
			if ix, err := goardex.Open(bad); err == nil && ix.Verify() == nil {
				t.Fatalf("byte %d changed, and Verify did not notice", at)
			}
			// With the checksums put right, only the contents can give it away.
			goardex.Reseal(bad)
			useAll(t, bad, r.IntN(8) == 0)
		}
	})
}

// inParts shares n things among parts of a test that run at once, each with
// random numbers of its own.
func inParts(t *testing.T, n int, f func(t *testing.T, r *rand.Rand, from, to int)) {
	t.Helper()
	const parts = 16
	for i := range parts {
		t.Run(fmt.Sprint("part ", i), func(t *testing.T) {
			t.Parallel()
			f(t, rand.New(rand.NewPCG(uint64(i), 1)), n*i/parts, n*(i+1)/parts)
		})
	}
}

func TestLookupSignals(t *testing.T) {
	n, f, b, w := goardex.Int64("n"), goardex.Float64("f"), goardex.Bool("b"), goardex.Time("w")
	ix := open(t, build(t, []goardex.Field{n, f, b, w},
		[]goardex.Value{n.Value(1 << 40), f.Value(0), b.Value(false), w.Value(epoch)},
		[]goardex.Value{n.Value(-5), f.Value(2.5), b.Value(true), w.Value(epoch.Add(time.Hour))},
		[]goardex.Value{},
	))
	for name, test := range map[string]struct {
		s    rank.Signal
		want [3]float64
	}{
		"wide numbers": {rank.Lookup(n, map[int64]float64{1 << 40: 2, -5: 3, -6: 4, math.MaxInt64: 5}, 1), [3]float64{2, 3, 1}},
		"floats":       {rank.Lookup(f, map[float64]float64{math.Copysign(0, -1): 2, 2.5: 3, math.NaN(): 9}, 1), [3]float64{2, 3, 1}},
		"bools":        {rank.Lookup(b, map[bool]float64{false: 2, true: 3}, 1), [3]float64{2, 3, 1}},
		"times": {rank.Lookup(w, map[time.Time]float64{epoch.In(time.FixedZone("x", 3600)): 2, epoch.Add(-time.Hour): 7}, 1),
			[3]float64{2, 1, 1}},
	} {
		res, err := ix.Search(context.Background(), goardex.Request{Rank: test.s, Limit: 3})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, h := range res.Hits {
			if h.Score != test.want[h.Doc] {
				t.Errorf("%s: document %d has %v, want %v", name, h.Doc, h.Score, test.want[h.Doc])
			}
		}
	}
	twice := rank.Lookup(w, map[time.Time]float64{epoch: 1, epoch.Add(1): 2}, 0)
	if _, err := ix.Search(context.Background(), goardex.Request{Rank: twice}); err == nil {
		t.Error("two values for one millisecond")
	}
}

// A Searcher that has warmed up allocates nothing, unless the analyser does.
func TestSearcherAllocations(t *testing.T) {
	if raceDetector {
		t.Skip("the race detector allocates")
	}
	ctx := context.Background()
	c := newCorpus(t, rand.New(rand.NewPCG(11, 11)), 900)
	s := c.ix.NewSearcher()
	goardex.SkipFrom(c.ix, 0)
	like, _ := (&generator{Rand: rand.New(rand.NewPCG(1, 1)), corpus: c}).likeDoc(func(d *record) []float32 { return d.half })
	for name, r := range map[string]goardex.Request{
		"words":  {Query: goardex.Any(fTitle.Match("w1 w4 w9 w16"), fBody.MatchAll("w0 w1").Weight(2), fBody.MatchAtLeast(2, "w0 w1 w4")), Limit: 9},
		"typing": {Query: fBody.MatchPrefix("w0 w1").Optional(fBody.Match("w0 w1")), Limit: 9},
		"filters": {Filter: goardex.And(goardex.Or(fTags.In("w1", "w0"), fBrand.In("b1")), fSizes.From(3), goardex.Not(fOpen.Is(true)), fWhen.Before(epoch)),
			Sort: []goardex.Order{fBrand.Ascending()}, Limit: 5},
		"skipping": {Query: goardex.Any(fTitle.Match("w1 w4 w9 w16"), fBody.Match("w0 w1").Weight(2)), Limit: 9, Rank: rank.Product(rank.Text(), rank.Gauss(fWhen, epoch, time.Hour))},
		"places":   {Filter: fShops.Within(1e6, geneva), Rank: rank.Exp(fAt, geneva, 1e4), Sort: []goardex.Order{fAt.Nearest(geneva), fShops.Nearest(suva)}, Limit: 5},
		"signals": {Limit: 5, Rank: rank.Sum(rank.Gauss(fWhen, epoch, time.Hour), rank.Like(fHalf, like).Weight(2),
			rank.Closest(like, rank.Level(1, fBrand, fTags.Largest())), rank.Lookup(fTier, map[int64]float64{1: 1}, 0))},
	} {
		search := func() {
			if _, err := s.Search(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		for range 3 {
			search()
		}
		if n := testing.AllocsPerRun(50, search); n != 0 {
			t.Errorf("%s: %v allocations", name, n)
		}
	}
}
