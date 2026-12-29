// SPDX-License-Identifier: Apache-2.0

package goarbell

import (
	"errors"
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/inside"
)

// spec is a field as the index has it.
type spec struct {
	name string
	kind inside.Kind

	analyzer        string // of a text field
	analyzerVersion uint32
}

func specOf(f inside.Field) spec {
	s := spec{name: f.Name, kind: f.Kind}
	if f.Analyzer != nil {
		s.analyzer, s.analyzerVersion = f.Analyzer.Name(), f.Analyzer.Version()
	}
	return s
}

// asked reports whether wishes can ask about fields of this kind.
func asked(k inside.Kind) bool {
	return k == inside.Keyword || k == inside.Text || k == inside.Bool || k == inside.Point || ordered(k)
}

// skipped reports whether a kind of field is passed over. A program can then use one
// list of fields, and the same values of an item, for an index to search and an
// index of wishes.
func skipped(k inside.Kind) bool {
	return k == inside.Key || k == inside.Vector || k == inside.Stored
}

func ordered(k inside.Kind) bool { return k >= inside.Int64 && k <= inside.Time }

// specs returns the fields that wishes can ask about, with one for each language
// of a multilingual field.
func specs(fields []goardex.Field) ([]spec, error) {
	var out []spec
	for _, f := range fields {
		each, err := inside.Fields(f)
		if err != nil {
			return nil, err
		}
		for _, f := range each {
			if !skipped(f.Kind) {
				out = append(out, specOf(f))
			}
		}
	}
	return out, nil
}

// maxWord is the most bytes that a word, keyword or key can have, and maxFields
// how many fields there can be.
const (
	maxWord   = math.MaxUint16
	maxFields = math.MaxUint16
)

func (s *spec) valid() error {
	switch {
	case !asked(s.kind):
		return errors.New("not declared")
	case !validName(s.name):
		return errors.New("a name is 1 to 255 bytes of UTF-8")
	case s.kind == inside.Text && !validName(s.analyzer):
		return errors.New("no analyser, or one whose name is not 1 to 255 bytes of UTF-8")
	}
	return nil
}

func validName(s string) bool { return s != "" && len(s) <= 255 && utf8.ValidString(s) }

// same returns an error unless other declares the same field.
func (s *spec) same(other spec) error {
	switch {
	case s.kind != other.kind:
		return fmt.Errorf("%w: %s, not %s", goardex.ErrFieldType, s.kind, other.kind)
	case s.analyzer != other.analyzer || s.analyzerVersion != other.analyzerVersion:
		return fmt.Errorf("%w: %s version %d, not %s version %d", goardex.ErrAnalyzer,
			s.analyzer, s.analyzerVersion, other.analyzer, other.analyzerVersion)
	}
	return nil
}
