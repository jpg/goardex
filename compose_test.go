// SPDX-License-Identifier: Apache-2.0

package goardex

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/jpg/goaring"

	"github.com/jpg/goardex/internal/expr"
)

func opened(t *testing.T, data []byte) *Index {
	t.Helper()
	ix, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func composed(t *testing.T, dead []*goaring.Bitmap, files ...*Index) *Index {
	t.Helper()
	ix, err := compose(files, dead)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestCompose(t *testing.T) {
	a, b := opened(t, sound(t)), opened(t, same(t))
	if _, err := compose([]*Index{a, b}, make([]*goaring.Bitmap, 2)); err == nil {
		t.Error("the files have different fields")
	}
	_, err := compose([]*Index{b}, []*goaring.Bitmap{goaring.Of(3)})
	checkDamage(t, err, "deleted document 3 of 3")
	huge := opened(t, same(t))
	huge.n = maxDocs - 2
	if _, err := compose([]*Index{huge, b}, make([]*goaring.Bitmap, 2)); !errors.Is(err, errFullIndex) {
		t.Errorf("too many documents: %v", err)
	}
	unkeyed := composed(t, make([]*goaring.Bitmap, 2), b, b)
	res, err := unkeyed.Search(context.Background(), Request{Limit: 5})
	if err = errors.Join(err, unkeyed.Verify()); err != nil || res.Total != 6 || len(res.Hits) != 5 {
		t.Fatalf("files without a key: %+v, %v", res, err)
	}
	for i, h := range res.Hits {
		if h.Doc != Doc(i) {
			t.Errorf("hit %d of equal documents is %d", i, h.Doc)
		}
	}
	twice := composed(t, make([]*goaring.Bitmap, 2), a, a)
	checkDamage(t, twice.Verify(), `two documents have the key "d0"`)
	if _, err := twice.Join(nil); err == nil {
		t.Error("an index of several files was joined to another")
	}
	if _, err := Keyword("nothing").Counts(twice); !errors.Is(err, ErrField) {
		t.Errorf("Counts: %v", err)
	}
}

// Damage that a search of one file would not come upon.
func TestComposeDamaged(t *testing.T) {
	good := opened(t, sound(t))
	none := make([]*goaring.Bitmap, 2)
	keys := func(p *parts) {
		rows := good.key.words.blocks() + 1
		p.put(wordsSection, atID, wordsHeader+rows*wordsRow, 1, 1)
	}
	for name, test := range map[string]struct {
		change func(p *parts)
		use    func(ix *Index) error
	}{
		"the order of two files": {
			func(p *parts) { p.put(wordsSection, atTag, wordsHeader+2*wordsRow, 1, 1) },
			func(ix *Index) error {
				_, err := ix.Search(context.Background(), Request{Sort: []Order{dTag.Ascending()}, Limit: 200})
				return err
			},
		},
		"the keys": {
			keys,
			func(ix *Index) error { return ix.verifyKeys() },
		},
		"one key": {
			keys,
			func(ix *Index) error {
				_, err := ix.Lookup("d0")
				return err
			},
		},
		"a value like another file's": {
			func(p *parts) { p.put(wordsSection, atTag, wordsHeader+2*wordsRow, 1, 1) },
			func(ix *Index) error {
				levels := []expr.Level{{Fields: []any{dTag}, Value: 1}}
				_, err := ix.Search(context.Background(), Request{Rank: signal(expr.Node{Op: expr.Closest, Factor: 1, Doc: 0, Levels: levels}), Limit: 1})
				return err
			},
		},
	} {
		bad := opened(t, rewrite(t, sound(t), test.change))
		if err := test.use(composed(t, none, bad, good)); !errors.Is(err, ErrDamaged) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMergeErrors(t *testing.T) {
	ix := opened(t, sound(t))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := merge(ctx, io.Discard, ix); !errors.Is(err, context.Canceled) {
		t.Errorf("after the context ended: %v", err)
	}
	unnamed := opened(t, sound(t))
	unnamed.fields[0].name = ""
	if err := merge(context.Background(), io.Discard, unnamed); err == nil || !strings.Contains(err.Error(), "a name is") {
		t.Errorf("a field without a name: %v", err)
	}
	numbers := make([]uint32, ix.n)
	for _, at := range []uint16{atText, atTag} {
		f := again{ix.fields[at], false}
		b, err := NewBuilder(f)
		if err != nil {
			t.Fatal(err)
		}
		b.fields[0].lists.blocks = make([][]byte, maxBlocks)
		if err := b.fields[0].merge(ix, ix.fields[at], numbers); !errors.Is(err, errFull) || f.Name() != ix.fields[at].name {
			t.Errorf("%s: %v", f.Name(), err)
		}
	}
	if got := (named{}).Analyze(nil, []byte("a text")); got != nil {
		t.Errorf("an analyser that is only a name gives %v", got)
	}
}
