// SPDX-License-Identifier: Apache-2.0

// Package live keeps an index that changes, in a folder.
//
// A [Writer] adds, replaces and deletes documents by their keys. Its changes take
// effect together, when it commits them. [Read] gives an ordinary [goardex.Index] of
// what the last commit left, whose results are those of one full build of the same
// documents. Only similarities can differ, by the little that vectors in 16 bits are
// rounded.
//
// The folder has several goardex files, and for each commit a small one that says which
// of them count and which of their documents are deleted. A file never changes once it
// has its name. So a program that stops at any moment, or loses power, leaves the last
// commit or the one before, and never a part of one.
//
// [Read] and [Open] keep the whole index in memory. [Map] and [OpenMapped] leave it on
// disk, for the system to read as needed. Their users must say when they are done.
//
// One Writer at a time can have a folder open. Any number of programs can read it, and
// need not know of the Writer or of each other.
package live

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync/atomic"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/internal/inside"
)

var (
	// ErrLocked reports a folder that another Writer has open.
	ErrLocked = errors.New("goardex: another writer has the folder open")
	// ErrNoIndex reports a folder without an index.
	ErrNoIndex = errors.New("goardex: the folder has no index")
	// ErrClosed reports the use of a Writer after Close, or after a Commit that may
	// or may not have taken effect. Open the folder again.
	ErrClosed = errors.New("goardex: the writer is closed")
)

// Read reads a folder's index, as its last commit left it, into memory. The
// Index does not change when the folder does. To see later commits, read again. [Map]
// leaves the files on disk.
func Read(dir string) (*goardex.Index, error) {
	d, err := openDisk(dir)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	g, err := readLast(d)
	if err != nil {
		return nil, err
	}
	return g.index()
}

// generation is what one commit left.
type generation struct {
	number   uint64
	segments []*segment
	ix       *goardex.Index // of them all, once somebody wants it
	uses     atomic.Int64   // after the last, it lets go of its files
}

// newGeneration takes over the uses of the segments' files, and has one use itself.
func newGeneration(number uint64, segments []*segment) *generation {
	g := &generation{number: number, segments: segments}
	g.uses.Store(1)
	return g
}

// segment is one of its files. It does not change.
type segment struct {
	ix   *goardex.Index
	file *contents
	dead *goaring.Bitmap // nil if no document is deleted
}

func (s *segment) name() string { return fmt.Sprintf("%x%s", inside.Identity(s.ix), segmentEnd) }

func (s *segment) deleted() uint64 {
	if s.dead == nil {
		return 0
	}
	return s.dead.Count()
}

func (s *segment) live() uint64 { return uint64(s.ix.Len()) - s.deleted() }

// index makes one index of the segments.
func (g *generation) index() (*goardex.Index, error) {
	if g.ix != nil {
		return g.ix, nil
	}
	ix, err := compose(g.segments)
	g.ix = ix
	return ix, err
}

func compose(segments []*segment) (*goardex.Index, error) {
	if len(segments) == 1 && segments[0].dead == nil {
		return segments[0].ix, nil
	}
	files, dead := make([]any, len(segments)), make([]*goaring.Bitmap, len(segments))
	for i, s := range segments {
		files[i], dead[i] = s.ix, s.dead
	}
	ix, err := inside.Compose(files, dead)
	if err != nil {
		return nil, err
	}
	return ix.(*goardex.Index), nil
}

// readLast reads the newest generation and its files. A commit can remove those of an
// older one while they are read, so if one cannot be read it looks for a newer. The error
// is not always that the file is gone. While a file goes, Windows can also say that access
// is denied, or that somebody else uses it.
//
// The list of names can also have no generation at all, although there always is one: the
// system can leave out a file that came after the folder was opened, and the commit after
// that removes the older one before the names are read. Then it looks again, a few times. A
// folder without a lock never had a Writer here, and nobody changes it.
func readLast(f folder) (*generation, error) {
	last, none := uint64(0), 0
	for {
		names, err := f.names()
		if err != nil {
			return nil, err
		}
		number := newest(names)
		if number == 0 {
			if none++; none == 5 || !slices.Contains(names, lockName) {
				return nil, ErrNoIndex
			}
			continue
		}
		g, err := readGeneration(f, number)
		var unread *fs.PathError
		if !errors.As(err, &unread) || number == last {
			return g, err
		}
		last = number
	}
}

func newest(names []string) (number uint64) {
	for _, name := range names {
		if n, ok := generationNumber(name); ok {
			number = max(number, n)
		}
	}
	return number
}

func readGeneration(f folder, number uint64) (*generation, error) {
	name := generationName(number)
	data, err := f.read(name)
	if err != nil {
		return nil, err
	}
	rows, err := decode(data, number)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	g := newGeneration(number, nil)
	for _, r := range rows {
		s := &segment{dead: r.dead}
		if s.file, err = load(f, r.name()); err != nil {
			return nil, errors.Join(err, g.drop())
		}
		g.segments = append(g.segments, s)
		s.ix, err = goardex.Open(s.file.data)
		if err == nil && (inside.Identity(s.ix) != r.identity || uint64(len(s.file.data)) != r.size || uint32(s.ix.End()) != r.docs) {
			err = fmt.Errorf("%w: it is not the file that %s names", goardex.ErrDamaged, name)
		} else if err == nil && !inside.Whole(s.ix) {
			err = fmt.Errorf("%w: it has no key, or not every field", goardex.ErrDamaged)
		}
		if err != nil {
			return nil, errors.Join(fmt.Errorf("%s: %w", r.name(), err), g.drop())
		}
	}
	return g, nil
}

// names lists the generation's files.
func (g *generation) names() []string {
	out := []string{generationName(g.number)}
	for _, s := range g.segments {
		out = append(out, s.name())
	}
	return out
}

// like returns the segment with the same file, or nil. Setting documents to what they are
// makes the same file again.
func (g *generation) like(s *segment) *segment {
	for _, x := range g.segments {
		if x.ix == s.ix || bytes.Equal(x.file.data, s.file.data) {
			return x
		}
	}
	return nil
}
