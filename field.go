// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"cmp"
	"fmt"
	"time"

	"github.com/jpg/goardex/analysis"
)

// Field is any of the field types.
type Field interface {
	Name() string
	spec() spec
}

// spec is a field as it was declared.
type spec struct {
	name     string
	kind     kind
	analyzer analysis.Analyzer
	dims     int
	compact  bool
	pick     pick
	places   bool // whether a builder keeps the positions of its words
	parts    bool // whether it writes where the parts of words are
}

// pick says which of a document's values to use.
type pick uint8

const (
	pickOnly pick = iota
	pickSmallest
	pickLargest
)

type kind uint8

const (
	keyKind kind = iota + 1
	textKind
	keywordKind
	int64Kind
	float64Kind
	timeKind
	boolKind
	vectorKind
	pointKind
	storedKind
)

// LookupField is a field whose exact values can choose a number, for
// rank.Lookup: keywords, numbers, times and booleans.
type LookupField[K comparable] interface {
	Field
	lookup(K)
}

// DecayField is a field along which a signal can fall, for rank.Gauss: numbers, times
// and places. T is a value, and S is the distance between two, which is in metres for
// places.
type DecayField[T, S any] interface {
	Field
	apart(T, S)
}

// Value is one field of one document, on its way into a [Builder].
type Value struct {
	spec    spec
	strings []string
	numbers []number
	vector  []float32
	bytes   []byte
	set     bool
	err     error
}

// KeyField names documents. Every document needs one, and no two are alike.
type KeyField struct{ name string }

// Key declares a key field. An index has one at most.
func Key(name string) KeyField { return KeyField{name} }

// Name returns the name that the field was declared with.
func (f KeyField) Name() string { return f.name }
func (f KeyField) spec() spec   { return spec{name: f.name, kind: keyKind} }

// Value holds a document's key, which no other document can have.
func (f KeyField) Value(key string) Value {
	return Value{spec: f.spec(), strings: []string{key}, set: true}
}

// In admits the documents with any of these keys. A key that no document has
// is no error.
func (f KeyField) In(keys ...string) Filter { return inFilter(f, keys) }

// Ascending and Descending put documents in the order of their keys, compared as bytes.
func (f KeyField) Ascending() Order  { return Order{field: f, descending: false} }
func (f KeyField) Descending() Order { return Order{field: f, descending: true} }

// Column reads documents' keys.
func (f KeyField) Column(ix *Index) (Column[string], error) { return stringColumn(ix, f) }

// TextField holds words. One of more than 65,535 bytes, such as a picture written as
// letters, is left out of documents and of searches, as if the analyser had done so.
type TextField struct {
	name     string
	analyzer analysis.Analyzer
	places   bool
	parts    bool
}

// Text declares a text field, whose words the analyser finds.
func Text(name string, analyzer analysis.Analyzer) TextField {
	return TextField{name: name, analyzer: analyzer}
}

// WithPositions returns the field for an index that says where each word is, which
// [TextField.Phrase] needs. That takes about 2 bytes for each word of the texts.
func (f TextField) WithPositions() TextField {
	f.places = true
	return f
}

// WithParts returns the field for an index that says which words have each three letters,
// so that [TextField.MatchInside] is quick. It makes the field about a fifth larger.
// Results are the same without it. As changes to an index join its files, those
// without it get it from the ones that have it.
func (f TextField) WithParts() TextField {
	f.parts = true
	return f
}

// Name returns the name that the field was declared with.
func (f TextField) Name() string { return f.name }
func (f TextField) spec() spec {
	return spec{name: f.name, kind: textKind, analyzer: f.analyzer, places: f.places, parts: f.parts}
}

// Value holds one text or several, which count as one field.
func (f TextField) Value(texts ...string) Value {
	return Value{spec: f.spec(), strings: texts, set: len(texts) > 0}
}

// Has admits the documents with a value, even one without words.
func (f TextField) Has() Filter { return hasFilter(f) }

// Language is a language that text can be in: a short name for it, such as "fr",
// and the analyser that finds its words.
type Language struct {
	Name     string
	Analyzer analysis.Analyzer
}

// MultilingualField holds a text in several languages, such as a title and its
// translations. A document can have it in any of them.
type MultilingualField struct {
	name      string
	languages []Language
	places    bool
	parts     bool
}

// Multilingual declares a field with a text in each of these languages. The
// index keeps a text field for each, called "title.fr" for the field "title"
// and the language "fr".
func Multilingual(name string, languages ...Language) MultilingualField {
	return MultilingualField{name: name, languages: append([]Language(nil), languages...)}
}

// WithPositions returns the field for an index that says where each word is. See
// [TextField.WithPositions].
func (f MultilingualField) WithPositions() MultilingualField {
	f.places = true
	return f
}

// WithParts returns the field for an index that is quick to look inside words. See
// [TextField.WithParts].
func (f MultilingualField) WithParts() MultilingualField {
	f.parts = true
	return f
}

// Name returns the name that the field was declared with.
func (f MultilingualField) Name() string { return f.name }
func (f MultilingualField) spec() spec   { return spec{name: f.name} }

// Value holds a document's text in one language, or several texts that count as
// one. An empty text is the same as none, so that a search falls back to another
// language where a translation is missing.
func (f MultilingualField) Value(l Language, texts ...string) Value {
	kept := make([]string, 0, len(texts))
	for _, t := range texts {
		if t != "" {
			kept = append(kept, t)
		}
	}
	return f.In(l).Value(kept...)
}

// In is the field in one language, for searching that language only.
func (f MultilingualField) In(l Language) TextField {
	return TextField{name: f.name + "." + l.Name, analyzer: l.Analyzer, places: f.places, parts: f.parts}
}

// Has admits the documents with a value in any language.
func (f MultilingualField) Has() Filter {
	var any []Filter
	for _, l := range f.languages {
		any = append(any, f.In(l).Has())
	}
	return Or(any...)
}

// single replaces each multilingual field with its text fields.
func single(fields []Field) ([]Field, error) {
	var out []Field
	for _, f := range fields {
		m, ok := f.(MultilingualField)
		if !ok {
			out = append(out, f)
			continue
		}
		if len(m.languages) == 0 {
			return nil, fmt.Errorf("goardex: field %q: no languages", m.name)
		}
		for _, l := range m.languages {
			if m.name == "" || l.Name == "" {
				return nil, fmt.Errorf("goardex: field %q, language %q: both need a name", m.name, l.Name)
			}
			out = append(out, m.In(l))
		}
	}
	return out, nil
}

// KeywordField holds exact strings.
type KeywordField struct {
	name string
	pick pick
}

// Keyword declares a field of exact strings, such as brands or cities.
func Keyword(name string) KeywordField { return KeywordField{name: name} }

// Name returns the name that the field was declared with.
func (f KeywordField) Name() string { return f.name }
func (f KeywordField) spec() spec   { return spec{name: f.name, kind: keywordKind, pick: f.pick} }
func (KeywordField) lookup(string)  {}

// Value holds one string or several. Repeats count once.
func (f KeywordField) Value(values ...string) Value {
	return Value{spec: f.spec(), strings: values, set: len(values) > 0}
}

// In admits the documents with any of these values, and none if there are no
// values.
func (f KeywordField) In(values ...string) Filter { return inFilter(f, values) }

// Prefix admits the documents with a value that begins with any of these. So
// city.Prefix("Gen") admits Geneva and Genoa. An empty one admits every document
// with a value.
//
// It compares bytes, as In does: "gen" is not the beginning of "Geneva". To find
// that too, keep the values in small letters in a field of their own.
func (f KeywordField) Prefix(prefixes ...string) Filter {
	return Filter{&filterNode{op: prefixOp, field: f, values: append([]string(nil), prefixes...)}}
}

// Has admits the documents with a value.
func (f KeywordField) Has() Filter { return hasFilter(f) }

// Ascending and Descending put documents in the order of their values, compared as
// bytes. Those without one come last in both.
func (f KeywordField) Ascending() Order  { return Order{field: f, descending: false} }
func (f KeywordField) Descending() Order { return Order{field: f, descending: true} }

// Smallest and Largest say which value of several to sort or rank by. A search
// that needs one value refuses a field with several unless one was chosen.
func (f KeywordField) Smallest() KeywordField { f.pick = pickSmallest; return f }
func (f KeywordField) Largest() KeywordField  { f.pick = pickLargest; return f }

// Column reads documents' values.
func (f KeywordField) Column(ix *Index) (Column[string], error) { return stringColumn(ix, f) }

// Counts lists the field's different values, in order, with how many documents
// have each.
func (f KeywordField) Counts(ix *Index) ([]Count, error) {
	if ix.segments != nil {
		return f.joinCounts(ix)
	}
	fd, err := ix.use(f.spec())
	if err != nil {
		return nil, err
	}
	counts := make([]Count, 0, fd.words.n)
	err = fd.words.each(func(e *entry) error {
		counts = append(counts, Count{string(e.word), int(e.df)})
		return nil
	})
	if err != nil {
		return nil, fieldError(fd, err)
	}
	return counts, nil
}

// Count is a value and how many documents have it.
type Count struct {
	Value string
	Docs  int
}

// OrderedField holds numbers or times. T is a value, and S is the distance
// between two.
type OrderedField[T comparable, S any] struct {
	_ [0]struct { // so that Go cannot convert one kind of number field into another
		value    *T
		distance *S
	}
	name string
	kind kind
	pick pick
}

type (
	// Int64Field holds whole numbers.
	Int64Field = OrderedField[int64, int64]
	// Float64Field holds numbers with a fraction.
	Float64Field = OrderedField[float64, float64]
	// TimeField holds times, to the millisecond.
	TimeField = OrderedField[time.Time, time.Duration]
)

// Int64 declares a field of whole numbers.
func Int64(name string) Int64Field { return Int64Field{name: name, kind: int64Kind} }

// Float64 declares a field of numbers. NaN is refused, and -0 becomes 0.
func Float64(name string) Float64Field { return Float64Field{name: name, kind: float64Kind} }

// Time declares a field of times, which it keeps to the millisecond, rounded
// down.
func Time(name string) TimeField { return TimeField{name: name, kind: timeKind} }

// Name returns the name that the field was declared with.
func (f OrderedField[T, S]) Name() string { return f.name }
func (f OrderedField[T, S]) spec() spec   { return spec{name: f.name, kind: f.kind, pick: f.pick} }
func (OrderedField[T, S]) lookup(T)       {}
func (OrderedField[T, S]) apart(T, S)     {}

// Value holds one value or several. Repeats count once.
func (f OrderedField[T, S]) Value(values ...T) Value {
	v := Value{spec: f.spec(), numbers: make([]number, 0, len(values)), set: len(values) > 0}
	for _, x := range values {
		n, err := toNumber(x)
		if err != nil {
			v.err = err
		}
		v.numbers = append(v.numbers, n)
	}
	return v
}

// In admits the documents with at least one of these values. Times are compared as the
// index keeps them.
func (f OrderedField[T, S]) In(values ...T) Filter {
	if len(values) == 1 {
		return f.Range(Including(values[0]), Including(values[0]))
	}
	n := &filterNode{op: oneOfOp, field: f, numbers: make([]number, len(values))}
	for i, v := range values {
		var err error
		n.numbers[i], err = toNumber(v)
		n.err = cmp.Or(n.err, err)
	}
	return Filter{n}
}

// From admits values of at least v.
func (f OrderedField[T, S]) From(v T) Filter { return f.Range(Including(v), Bound[T]{}) }

// After admits values greater than v.
func (f OrderedField[T, S]) After(v T) Filter { return f.Range(Excluding(v), Bound[T]{}) }

// Before admits values less than v.
func (f OrderedField[T, S]) Before(v T) Filter { return f.Range(Bound[T]{}, Excluding(v)) }

// UpTo admits values of at most v.
func (f OrderedField[T, S]) UpTo(v T) Filter { return f.Range(Bound[T]{}, Including(v)) }

// Range admits the documents with a value between two bounds. If a document
// has several values, one of them must satisfy both. Times are compared as the
// index keeps them.
func (f OrderedField[T, S]) Range(low, high Bound[T]) Filter {
	return rangeFilter(f, low.limit(), high.limit())
}

// Has admits the documents with a value.
func (f OrderedField[T, S]) Has() Filter { return hasFilter(f) }

// Ascending and Descending put documents in the order of their values. Those without
// one come last in both.
func (f OrderedField[T, S]) Ascending() Order  { return Order{field: f, descending: false} }
func (f OrderedField[T, S]) Descending() Order { return Order{field: f, descending: true} }

// Smallest and Largest say which value of several to sort or rank by. A search
// that needs one value refuses a field with several unless one was chosen.
func (f OrderedField[T, S]) Smallest() OrderedField[T, S] { f.pick = pickSmallest; return f }
func (f OrderedField[T, S]) Largest() OrderedField[T, S]  { f.pick = pickLargest; return f }

// Column reads documents' values.
func (f OrderedField[T, S]) Column(ix *Index) (Column[T], error) {
	return numberColumn(ix, f, func(n number) T { return fromNumber[T](n) })
}

// Bound is one end of a range. The zero Bound leaves it open.
type Bound[T any] struct {
	value     T
	set, open bool
}

func (b Bound[T]) limit() limit {
	if !b.set {
		return limit{}
	}
	n, err := toNumber(b.value)
	return limit{value: n, set: true, open: b.open, err: err}
}

// Including is a bound that the range includes.
func Including[T any](v T) Bound[T] { return Bound[T]{value: v, set: true} }

// Excluding is a bound that the range stops short of.
func Excluding[T any](v T) Bound[T] { return Bound[T]{value: v, set: true, open: true} }

// BoolField holds true or false.
type BoolField struct{ name string }

// Bool declares a field of true or false.
func Bool(name string) BoolField { return BoolField{name} }

// Name returns the name that the field was declared with.
func (f BoolField) Name() string { return f.name }
func (f BoolField) spec() spec   { return spec{name: f.name, kind: boolKind} }
func (BoolField) lookup(bool)    {}

// Value holds true or false. A document without a value is neither.
func (f BoolField) Value(v bool) Value {
	return Value{spec: f.spec(), numbers: []number{boolNumber(v)}, set: true}
}

// Is admits the documents with this value, which leaves out those without one.
func (f BoolField) Is(v bool) Filter {
	b := limit{value: boolNumber(v), set: true}
	return rangeFilter(f, b, b)
}

// Has admits the documents with a value.
func (f BoolField) Has() Filter { return hasFilter(f) }

// Column reads documents' values.
func (f BoolField) Column(ix *Index) (Column[bool], error) {
	return numberColumn(ix, f, func(n number) bool { return n.i != 0 })
}

// VectorField holds a list of numbers that says what a document is about.
type VectorField struct {
	name    string
	dims    int
	compact bool
}

// Vector declares a field of vectors with this many dimensions, from 1 to
// 65,535. They are stored in 16 bits a number if that gives back every number
// to within float32 rounding, and otherwise in 32.
func Vector(name string, dims int) VectorField { return VectorField{name: name, dims: dims} }

// Compact returns a field that always stores 16 bits a number, and rounds each by up to
// one part in 256 if it must. Numbers at the limits of float32, such as those below
// 2^-126, can lose more.
func (f VectorField) Compact() VectorField {
	f.compact = true
	return f
}

// Name returns the name that the field was declared with.
func (f VectorField) Name() string { return f.name }
func (f VectorField) spec() spec {
	return spec{name: f.name, kind: vectorKind, dims: f.dims, compact: f.compact}
}

// Value holds a vector. One without numbers is the same as no value.
func (f VectorField) Value(v []float32) Value {
	return Value{spec: f.spec(), vector: v, set: len(v) > 0}
}

// Has admits the documents with a vector.
func (f VectorField) Has() Filter { return hasFilter(f) }

// Column reads documents' vectors, which must not be changed. A vector stored
// in 16 bits is copied each time it is read.
func (f VectorField) Column(ix *Index) (Column[[]float32], error) {
	if ix.segments != nil {
		return joinColumns(ix, f.Column)
	}
	fd, err := ix.use(f.spec())
	if err != nil {
		return Column[[]float32]{}, err
	}
	return Column[[]float32]{docs: ix.n, find: func(d uint32) (lo, hi int) {
		i, ok := fd.vectors.index(d)
		if !ok {
			return 0, 0
		}
		return i, i + 1
	}, value: fd.vectors.read}, nil
}

// StoredField holds bytes that goardex keeps and does not look into.
type StoredField struct{ name string }

// Stored declares a field of bytes to read back, such as what a page of results shows.
func Stored(name string) StoredField { return StoredField{name} }

// Name returns the name that the field was declared with.
func (f StoredField) Name() string { return f.name }
func (f StoredField) spec() spec   { return spec{name: f.name, kind: storedKind} }

// Value holds bytes, and is a value even if there are none.
func (f StoredField) Value(b []byte) Value { return Value{spec: f.spec(), bytes: b, set: true} }

// Has admits the documents with a value.
func (f StoredField) Has() Filter { return hasFilter(f) }

// Column reads documents' bytes, which must not be changed.
func (f StoredField) Column(ix *Index) (Column[[]byte], error) {
	if ix.segments != nil {
		return joinColumns(ix, f.Column)
	}
	fd, err := ix.use(f.spec())
	if err != nil {
		return Column[[]byte]{}, err
	}
	return Column[[]byte]{docs: ix.n, find: func(d uint32) (lo, hi int) {
		if fd.present != nil && !fd.present.Contains(d) {
			return 0, 0
		}
		return int(d), int(d) + 1
	}, value: fd.stored.read}, nil
}

var (
	_ LookupField[string]    = KeywordField{}
	_ LookupField[int64]     = Int64Field{}
	_ LookupField[float64]   = Float64Field{}
	_ LookupField[time.Time] = TimeField{}
	_ LookupField[bool]      = BoolField{}
	_ Field                  = KeyField{}
	_ Field                  = TextField{}
	_ Field                  = VectorField{}
	_ Field                  = StoredField{}
	_ Field                  = PointField{}
)
