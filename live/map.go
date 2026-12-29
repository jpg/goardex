// SPDX-License-Identifier: Apache-2.0

package live

import (
	"bytes"
	"errors"
	"sync/atomic"

	"github.com/jpg/goardex"
)

// Mapped is an index whose files are mapped: the system reads the parts that are
// needed, keeps them while it has room, and shares them between programs.
//
// Close it once nothing uses the Index any more, nor anything that points into it:
// searchers, columns, vectors, stored bytes and bitmaps. Go cannot check this. Whoever
// uses them after Close reads memory that is gone, which stops the program. Searching
// through the Mapped itself after Close is a nil pointer, which a server can recover
// from.
//
// A copy of a Mapped is the same Mapped: whoever closes one closes both.
type Mapped struct {
	*goardex.Index
	from *use
}

// use is that of a generation by a Mapped and its copies.
type use struct {
	*generation
	over atomic.Bool
}

// Map is like [Read], but it maps the folder's files and does not read them into
// memory. Where Go cannot map a file, which includes Windows, it reads them.
//
// The files must be on a disk that stays. If one cannot be read later, or another
// program cuts it short, the program stops. A [Writer] never changes a file, and one
// that it removes stays readable until Close.
func Map(dir string) (*Mapped, error) {
	d, err := openDisk(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close() // which leaves the files mapped
	g, err := readLast(mapping{d})
	if err != nil {
		return nil, err
	}
	ix, err := g.index()
	if err != nil {
		return nil, errors.Join(err, g.drop())
	}
	return &Mapped{ix, &use{generation: g}}, nil
}

// Close lets go of the files. A second Close does nothing.
func (m *Mapped) Close() error {
	m.Index = nil
	if m.from == nil || m.from.over.Swap(true) {
		return nil
	}
	return m.from.drop()
}

// OpenMapped is like [Open], but the Writer maps the folder's files, as [Map] does,
// and keeps only changes in memory. Use its Map in place of its Index.
func OpenMapped(dir string, fields ...goardex.Field) (*Writer, error) {
	return openFolder(dir, func(d disk) folder { return mapping{d} }, fields)
}

// Map returns the index as of the last commit, without reading the folder. It is
// quick, so a program can call it for each search and Close what it gives right after.
// Until the next commit it gives the same Index.
//
// Unlike the Writer's other methods, it can be called by any goroutine at any time.
// What it gives outlives later commits, and the Writer.
func (w *Writer) Map() (*Mapped, error) {
	w.lastLock.Lock()
	defer w.lastLock.Unlock()
	if w.last == nil {
		return nil, ErrClosed
	}
	ix, err := w.last.index()
	if err != nil {
		return nil, err
	}
	w.last.uses.Add(1)
	return &Mapped{ix, &use{generation: w.last}}, nil
}

// mapper is a folder that maps its files.
type mapper interface {
	mapFile(name string) (*contents, error)
}

type mapping struct{ disk }

// contents is what is in a file. Several generations can have it. Whoever makes it has
// the first use of it.
type contents struct {
	data    []byte
	uses    atomic.Int64
	release func() error // nil if data is ordinary memory
}

func newContents(data []byte, release func() error) *contents {
	c := &contents{data: data, release: release}
	c.uses.Store(1)
	return c
}

func (c *contents) drop() error {
	if c.uses.Add(-1) > 0 || c.release == nil {
		return nil
	}
	return c.release()
}

// load maps a file if the folder can, and reads it otherwise.
func load(f folder, name string) (*contents, error) {
	if m, ok := f.(mapper); ok {
		return m.mapFile(name)
	}
	data, err := f.read(name)
	return newContents(data, nil), err
}

// drop ends one use of the generation. The last one lets go of its files.
func (g *generation) drop() error {
	if g.uses.Add(-1) > 0 {
		return nil
	}
	var err error
	for _, s := range g.segments {
		err = errors.Join(err, s.file.drop())
	}
	return err
}

// copied returns a segment with a copy of its file in ordinary memory.
func (s *segment) copied() (*segment, error) {
	c := newContents(bytes.Clone(s.file.data), nil)
	ix, err := goardex.Open(c.data)
	return &segment{ix, c, s.dead}, err
}
