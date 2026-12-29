// SPDX-License-Identifier: Apache-2.0

package live

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jpg/goardex"
)

// This folder is what 1.0 writes: three files, two with deleted documents. Every later
// version has to read it and go on from there, so it never changes once 1.0 is out. If a
// later version writes something else, save its folder beside this one. Until 1.0,
// go test -run TestSaved ./live -save makes it again.
const savedFolder = "testdata/1.0"

var save = flag.Bool("save", false, "write the files in testdata again")

// savedDocs is what is in the folder in the end.
func savedDocs(t *testing.T, dir string) map[string]doc {
	t.Helper()
	docs := map[string]doc{}
	w, err := Open(dir, fields...)
	if err != nil {
		t.Fatal(err)
	}
	set := func(i int, title string) {
		key, d := fmt.Sprintf("k%02d", i), doc{title, fmt.Sprint("b", i%3), int64(i)}
		docs[key] = d
		err = errors.Join(err, w.Set(d.values(key)...))
	}
	for i := range 80 {
		set(i, "diving watch")
	}
	err = errors.Join(err, w.Commit())
	for i := range 9 {
		set(75+i, "gold watch")
	}
	err = errors.Join(err, w.Commit())
	_, e := w.Remove("k03")
	delete(docs, "k03")
	set(76, "racing chronograph")
	if err = errors.Join(err, e, w.Commit(), w.Close()); err != nil {
		t.Fatal(err)
	}
	return docs
}

func TestSaved(t *testing.T) {
	fresh := t.TempDir()
	docs := savedDocs(t, fresh)
	if *save {
		if err := os.RemoveAll(savedFolder); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(savedFolder, os.DirFS(fresh)); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(savedFolder, lockName)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(dir string) map[string]string {
		names, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, n := range names {
			if n.Name() == lockName {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, n.Name()))
			if err != nil {
				t.Fatal(err)
			}
			out[n.Name()] = string(data)
		}
		return out
	}
	saved := read(savedFolder)
	// Drop this once a version writes something else on purpose.
	if !maps.Equal(saved, read(fresh)) {
		t.Error("a Writer now writes other files for the same documents")
	}
	if len(saved) != 5 {
		t.Errorf("%d files, want the last two generations and three files", len(saved))
	}

	for _, version := range []byte{1, 0} {
		dir := t.TempDir()
		for name, data := range saved {
			b := []byte(data)
			if _, ok := generationNumber(name); ok { // version 0 differs in nothing but its number
				b[8] = version
				le.PutUint32(b[32:], checksum(b))
			}
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o666); err != nil {
				t.Fatal(err)
			}
		}
		ix, err := Read(dir)
		if err != nil {
			t.Fatal(err)
		}
		check := func(when string, ix *goardex.Index) {
			if err := ix.Verify(); err != nil {
				t.Errorf("version %d, %s: %v", version, when, err)
			}
			for query, q := range map[string]goardex.Query{"watch": title.Match("watch"), "gold": title.Phrase("gold watch"), "racing": title.Match("racing")} {
				res, err := ix.Search(t.Context(), goardex.Request{Query: q, Limit: 100})
				if err != nil {
					t.Fatal(err)
				}
				names, err := id.Column(ix)
				if err != nil {
					t.Fatal(err)
				}
				got, want := []string{}, []string{}
				for _, h := range res.Hits {
					key, _ := names.At(h.Doc)
					got = append(got, key)
				}
				for key, d := range docs {
					if query == "watch" && d.title != "racing chronograph" || query == "gold" && d.title == "gold watch" || query == "racing" && d.title == "racing chronograph" {
						want = append(want, key)
					}
				}
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("version %d, %s, %s: %v, want %v", version, when, query, got, want)
				}
			}
		}
		check("as it is", ix)

		w, err := Open(dir, fields...)
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Merge(t.Context()); err != nil {
			t.Fatal(err)
		}
		if ix, err = w.Index(); err != nil {
			t.Fatal(err)
		}
		check("joined", ix)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
