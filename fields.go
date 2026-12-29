// SPDX-License-Identifier: Apache-2.0

package goardex

// FieldInfo describes a field of an index.
type FieldInfo struct {
	Name string
	// Type is "key", "text", "keyword", "int64", "float64", "time", "bool",
	// "vector", "point" or "stored". Each language of a multilingual field is a
	// text field.
	Type string
	// Analyzer is the name of a text field's analyser, and AnalyzerVersion its
	// version.
	Analyzer        string
	AnalyzerVersion uint32
	// Positions says whether a text field has the positions of its words.
	Positions bool
	// Parts says whether searches inside a text field's words are quick. See
	// [TextField.WithParts].
	Parts bool
	// Dims is how many numbers a vector has.
	Dims int
	// Docs is how many documents have a value, and Size how many bytes the
	// field takes in the file. Both are 0 for a field in a file that has not
	// been joined.
	Docs int
	Size int64
}

// Fields lists the index's fields, in the order that they were declared.
func (ix *Index) Fields() []FieldInfo {
	if ix.segments != nil {
		return ix.joinFields()
	}
	out := make([]FieldInfo, len(ix.fields))
	for i, fd := range ix.fields {
		out[i] = FieldInfo{
			Name: fd.name, Type: fd.kind.String(), Dims: fd.dims, Docs: int(fd.docs),
			Analyzer: fd.analyzer, AnalyzerVersion: fd.version, Positions: fd.places, Parts: fd.parts != nil,
		}
	}
	for _, f := range ix.files {
		for _, s := range f.sections {
			if int(s.field) < len(out) {
				out[s.field].Size += int64(len(s.data))
			}
		}
	}
	return out
}

func (k kind) String() string {
	return [...]string{
		keyKind: "key", textKind: "text", keywordKind: "keyword", int64Kind: "int64", float64Kind: "float64",
		timeKind: "time", boolKind: "bool", vectorKind: "vector", pointKind: "point", storedKind: "stored",
	}[k]
}
