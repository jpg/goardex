// SPDX-License-Identifier: Apache-2.0

package live

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jpg/goardex"
)

// spoiling is a folder that seems to map its files. It spoils one when it lets go of
// it, so that a test sees any use after that.
type spoiling struct {
	*fake
	open int                 // files that nobody has let go of
	bad  func([]byte) []byte // what it gives in place of a file
}

func (s *spoiling) mapFile(name string) (*contents, error) {
	data, err := s.read(name)
	if err != nil {
		return nil, err
	}
	data = bytes.Clone(data)
	if s.bad != nil {
		if data = s.bad(data); data == nil {
			return nil, errStopped
		}
	}
	s.open++
	return newContents(data, func() error {
		s.open--
		for i := range data {
			data[i] = 0xaa
		}
		return nil
	}), nil
}

func either(f *fake, maps bool) folder {
	if maps {
		return &spoiling{fake: f}
	}
	return f
}

// Every index that Map gave keeps its documents until it is closed, whatever the writer
// does and whichever of its steps fail. After that no file is left open.
func TestMapLasts(t *testing.T) {
	type held struct {
		m    *Mapped
		docs map[string]doc
	}
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 3))
		f := &spoiling{fake: newFake()}
		f.once = true
		w, err := open(f, fields)
		if err != nil {
			t.Fatal(err)
		}
		var all []held
		docs := map[string]doc{}
		look := func(h held) {
			t.Helper()
			if !same(t, h.m.Index, h.docs) {
				t.Fatalf("seed %d: other documents", seed)
			}
		}
		for range 40 {
			change(t, r, w, docs, 10, 40)
			if r.IntN(4) == 0 {
				f.steps = r.IntN(12)
			}
			if r.IntN(6) == 0 {
				err = w.Merge(t.Context())
			} else {
				err = w.Commit()
			}
			f.steps = -1
			if errors.Is(err, ErrClosed) {
				break
			}
			if err != nil {
				if err := w.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			for range r.IntN(3) {
				m, err := w.Map()
				if err != nil {
					t.Fatal(err)
				}
				all = append(all, held{m, maps.Clone(docs)})
			}
			for len(all) > 0 && r.IntN(3) > 0 {
				i := r.IntN(len(all))
				look(all[i])
				if err := errors.Join(all[i].m.Close(), all[i].m.Close()); err != nil {
					t.Fatal(err)
				}
				all = append(all[:i], all[i+1:]...)
			}
			// Index has nothing to close, so it must not depend on the files.
			if r.IntN(10) == 0 {
				ix, err := w.Index()
				if err != nil {
					t.Fatal(err)
				}
				want := maps.Clone(docs)
				defer func() {
					if !same(t, ix, want) {
						t.Errorf("seed %d: Index has other documents after Close", seed)
					}
				}()
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Map(); !errors.Is(err, ErrClosed) {
			t.Errorf("Map after Close: %v", err)
		}
		for _, h := range all {
			look(h)
			if err := h.m.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if f.open != 0 {
			t.Fatalf("seed %d: %d files are still open", seed, f.open)
		}
	}
}

// Searches go on in several goroutines while the writer removes the files they read.
func TestMapWhileWriting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "index")
	w, err := OpenMapped(dir, fields...)
	if err != nil {
		t.Fatal(err)
	}
	docs := map[string]doc{}
	for i := range 20 {
		docs[fmt.Sprint(i)] = doc{"x", "b", 0}
		if err := w.Set(docs[fmt.Sprint(i)].values(fmt.Sprint(i))...); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var searches sync.WaitGroup
	for i := range 4 {
		searches.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				open := w.Map
				if i == 0 {
					open = func() (*Mapped, error) { return Map(dir) }
				}
				m, err := open()
				if err != nil {
					t.Error(err)
					return
				}
				res, err := m.Search(t.Context(), goardex.Request{Query: title.Match("x"), Limit: 5})
				if err != nil || res.Total != 20 {
					t.Error(res, err)
				}
				if err := errors.Join(m.Verify(), m.Close()); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for i := range 60 {
		key := fmt.Sprint(i % 20)
		docs[key] = doc{"x", "b", int64(i)}
		if err := errors.Join(w.Set(docs[key].values(key)...), w.Merge(t.Context())); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	searches.Wait()
	m, err := w.Map()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if !same(t, m.Index, docs) {
		t.Error("other documents after the writer closed")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMapErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := Map(dir); !errors.Is(err, ErrNoIndex) {
		t.Errorf("an empty folder: %v", err)
	}
	if _, err := Map(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no folder: %v", err)
	}
	d, err := openDisk(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (mapping{d}).mapFile("none"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no file: %v", err)
	}
	if _, err := (mapping{d}).mapFile("."); err == nil {
		t.Error("mapped a folder")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	w, err := OpenMapped(dir, fields...)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(w.Set(id.Value("a")), w.Commit()); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, w.last.segments[0].name())
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenMapped(dir, id, title); err == nil {
		t.Error("the folder has other fields")
	}
	// Another file takes its name, because this one may still be mapped.
	if err := errors.Join(os.Remove(name), os.WriteFile(name, nil, 0o666)); err != nil {
		t.Fatal(err)
	}
	if _, err := Map(dir); !errors.Is(err, goardex.ErrFormat) {
		t.Errorf("an empty file: %v", err)
	}
}

// A search through a closed Mapped panics, and does not read what is gone.
func TestMapClosed(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenMapped(dir, fields...)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	m, err := w.Map()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	_, err = m.Search(t.Context(), goardex.Request{Limit: 1})
	t.Error("searched after Close:", err)
}

// A server commits thousands of single documents, and must not gather old files.
func TestMapManyCommits(t *testing.T) {
	f := &spoiling{fake: newFake()}
	w, err := open(f, fields)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3000 {
		if err := errors.Join(w.Set(doc{"x", "b", int64(i)}.values(fmt.Sprint(i%700))...), w.Commit()); err != nil {
			t.Fatal(err)
		}
		m, err := w.Map()
		if err != nil || m.Len() != min(i+1, 700) {
			t.Fatal(m, err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		if f.open != len(w.last.segments) || f.open > 40 {
			t.Fatalf("commit %d: %d files are open for %d segments", i, f.open, len(w.last.segments))
		}
	}
	if err := w.Close(); err != nil || f.open != 0 {
		t.Errorf("%d files are open, %v", f.open, err)
	}
}

// Files that cannot be searched together, or are damaged once they are written.
func TestMapBadFiles(t *testing.T) {
	dir := t.TempDir()
	d, err := openDisk(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var segments []*segment
	for _, fields := range [][]goardex.Field{fields, {id}} {
		w, err := open(newFake(), fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(w.Set(id.Value("a")), w.Commit()); err != nil {
			t.Fatal(err)
		}
		s := w.last.segments[0]
		segments = append(segments, s)
		if err := d.write(s.name(), s.file.data); err != nil {
			t.Fatal(err)
		}
	}
	g := newGeneration(1, segments)
	data, err := g.encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.write(generationName(1), data); err != nil {
		t.Fatal(err)
	}
	if _, err := Map(dir); err == nil {
		t.Error("the files have different fields")
	}
	w := &Writer{last: g}
	if _, err := w.Map(); err == nil {
		t.Error("the writer's files have different fields")
	}

	f := &spoiling{fake: newFake()}
	if w, err = open(f, fields); err != nil {
		t.Fatal(err)
	}
	if err := w.Set(id.Value("a")); err != nil {
		t.Fatal(err)
	}
	f.bad = func(data []byte) []byte { return data[:len(data)/2] }
	if err := w.Commit(); !errors.Is(err, goardex.ErrDamaged) {
		t.Errorf("half a file: %v", err)
	}
	f.bad = func([]byte) []byte { return nil }
	if err := w.Commit(); !errors.Is(err, errStopped) {
		t.Errorf("a file that cannot be mapped: %v", err)
	}
	f.bad = nil
	if err := w.Commit(); err != nil {
		t.Errorf("once the disk is well: %v", err)
	}
	clear(w.last.segments[0].file.data)
	if _, err := w.Index(); err == nil {
		t.Error("a copy of a damaged file")
	}
	if err := w.Close(); err != nil || f.open != 0 {
		t.Errorf("%d files are open, %v", f.open, err)
	}
}
