// SPDX-License-Identifier: Apache-2.0

package compare

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"path"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/custom"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/keyword"
	"github.com/blevesearch/bleve/v2/analysis/token/lowercase"
	white "github.com/blevesearch/bleve/v2/analysis/tokenizer/whitespace"
	"github.com/blevesearch/bleve/v2/search/query"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis"
	"github.com/jpg/goardex/analysis/whitespace"
	"github.com/jpg/goardex/live"
)

// This file has a list of files that people search by any part of their names, as a file
// server does. The program shows each file it finds, and may have to look at every one of
// them to see who may know of it. So it reads columns of text, with a value for each file.

const files = 50_000

type file struct {
	folder, name string
	size         int64
}

func (f file) path() string { return path.Join(f.folder, f.name) }

var (
	filePath   = goardex.Key("path")
	fileFolder = goardex.Keyword("folder")
	fileName   = goardex.Keyword("name")
	fileWords  = goardex.Text("words", lower{}).WithParts()
	fileSize   = goardex.Int64("size")
	fileFields = []goardex.Field{filePath, fileFolder, fileName, fileWords, fileSize}
	byName     = []goardex.Order{fileName.Ascending(), filePath.Ascending()}
)

func (f file) values() []goardex.Value {
	return []goardex.Value{filePath.Value(f.path()), fileFolder.Value(f.folder),
		fileName.Value(f.name), fileWords.Value(f.name), fileSize.Value(f.size)}
}

// lower splits names at white space only, so that what is typed is looked for as it is.
type lower struct{}

func (lower) Name() string    { return "lower" }
func (lower) Version() uint32 { return 1 }

func (lower) Analyze(dst []analysis.Token, text []byte) []analysis.Token {
	n := len(dst)
	dst = whitespace.Analyzer.Analyze(dst, text)
	for i := range dst[n:] {
		dst[n+i].Word = bytes.ToLower(dst[n+i].Word)
	}
	return dst
}

// list makes files with names as people give them: with dots, underscores or spaces
// between the words, capital letters, numbers, and some in Chinese. No two have one path.
func list() []file {
	r := rand.New(rand.NewPCG(4, 1))
	words := make([]string, 5000)
	for i := range words {
		var b strings.Builder
		for range 2 + r.IntN(3) {
			b.WriteByte("bcdfghklmnprstvz"[r.IntN(16)])
			b.WriteByte("aeiou"[r.IntN(5)])
		}
		words[i] = b.String()
	}
	word := func() string {
		w := words[int(r.Float64()*r.Float64()*float64(len(words)))]
		if r.IntN(2) == 0 {
			return strings.ToUpper(w[:1]) + w[1:]
		}
		return w
	}
	chinese := []rune("山水火木金土日月年大小中上下東西南北人口手足目耳花草鳥魚馬牛")
	folders := []string{"/"}
	for len(folders) < files/20 {
		folders = append(folders, path.Join(folders[r.IntN(len(folders))], word()+fmt.Sprint(len(folders))))
	}
	out, seen := make([]file, 0, files), map[string]bool{}
	for len(out) < files {
		var name strings.Builder
		between := []string{".", "_", " ", "-"}[r.IntN(4)]
		if r.IntN(10) == 0 {
			for range 3 + r.IntN(5) {
				name.WriteRune(chinese[r.IntN(len(chinese))])
			}
		} else {
			for range 1 + r.IntN(4) {
				name.WriteString(word() + between)
			}
			fmt.Fprint(&name, 1990+r.IntN(40))
		}
		name.WriteString([]string{".mkv", ".jpg", ".JPG", ".pdf", ".txt"}[r.IntN(5)])
		f := file{folders[r.IntN(len(folders))], name.String(), int64(r.IntN(1 << 30))}
		if !seen[f.path()] {
			seen[f.path()] = true
			out = append(out, f)
		}
	}
	return out
}

// typed is what people look for in the names, each kind with several searches.
func typed(all []file) map[string][]string {
	r := rand.New(rand.NewPCG(5, 1))
	part := func(chinese bool) string { // some letters from inside a name
		for {
			for w := range strings.FieldsFuncSeq(all[r.IntN(len(all))].name, func(r rune) bool { return strings.ContainsRune("._- ", r) }) {
				letters := []rune(w)
				if long := len(letters) >= 4; long && (letters[0] > 0x7f) == chinese {
					from := r.IntN(len(letters) - 2)
					return string(letters[from:min(from+2+r.IntN(4), len(letters))])
				}
			}
		}
	}
	out := map[string][]string{"common": {"mkv", "jpg", "PDF", ".txt"}}
	for range 40 {
		out["part"] = append(out["part"], part(false))
		out["capitals"] = append(out["capitals"], strings.ToUpper(part(false)))
		out["two parts"] = append(out["two parts"], part(false)+" "+part(false))
		out["Chinese"] = append(out["Chinese"], part(true))
		out["whole name"] = append(out["whole name"], all[r.IntN(len(all))].name)
	}
	return out
}

func setAll(t testing.TB, dir string, all []file, batch int) *live.Writer {
	t.Helper()
	w, err := live.OpenMapped(dir, fileFields...)
	if err != nil {
		t.Fatal(err)
	}
	for some := range slices.Chunk(all, batch) {
		for _, f := range some {
			if err := w.Set(f.values()...); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

// setAllLegacy gives legacy what it needs for the same answers: words between spaces, in
// small letters, that it looks inside of.
func setAllLegacy(t testing.TB, dir string, all []file, batch int) bleve.Index {
	t.Helper()
	m := bleve.NewIndexMapping()
	if err := m.AddCustomAnalyzer("lower", map[string]any{"type": custom.Name,
		"tokenizer": white.Name, "token_filters": []string{lowercase.Name}}); err != nil {
		t.Fatal(err)
	}
	words, exact, number := bleve.NewTextFieldMapping(), bleve.NewTextFieldMapping(), bleve.NewNumericFieldMapping()
	words.Analyzer, exact.Analyzer = "lower", keyword.Name
	words.Store, words.IncludeTermVectors, words.DocValues = false, false, false
	exact.IncludeTermVectors = false
	words.IncludeInAll, exact.IncludeInAll, number.IncludeInAll = false, false, false
	doc := bleve.NewDocumentStaticMapping()
	doc.AddFieldMappingsAt("words", words)
	doc.AddFieldMappingsAt("name", exact)
	doc.AddFieldMappingsAt("folder", exact)
	doc.AddFieldMappingsAt("size", number)
	m.DefaultMapping = doc
	ix, err := bleve.New(dir, m)
	if err != nil {
		t.Fatal(err)
	}
	for some := range slices.Chunk(all, batch) {
		b := ix.NewBatch()
		for _, f := range some {
			if err := b.Index(f.path(), f.legacy()); err != nil {
				t.Fatal(err)
			}
		}
		if err := ix.Batch(b); err != nil {
			t.Fatal(err)
		}
	}
	return ix
}

func (f file) legacy() map[string]any {
	return map[string]any{"words": f.name, "name": f.name, "folder": f.folder, "size": float64(f.size)}
}

func insideLegacy(search string) query.Query {
	var each []query.Query
	for w := range strings.FieldsSeq(strings.ToLower(search)) {
		q := bleve.NewWildcardQuery("*" + w + "*")
		q.SetField("words")
		each = append(each, q)
	}
	return bleve.NewConjunctionQuery(each...)
}

func shownLegacy(t testing.TB, ix bleve.Index, search string, most int) (out []file, total int) {
	r := bleve.NewSearchRequestOptions(insideLegacy(search), most, 0, false)
	r.Fields = []string{"folder", "name", "size"}
	r.SortBy([]string{"name", "_id"})
	res, err := ix.Search(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range res.Hits {
		out = append(out, file{h.Fields["folder"].(string), h.Fields["name"].(string), int64(h.Fields["size"].(float64))})
	}
	return out, int(res.Total)
}

// view reads files from the index as it is after the last commit.
type view struct {
	*live.Mapped
	folders, names goardex.Column[string]
	sizes          goardex.Column[int64]
}

func see(t testing.TB, m *live.Mapped, err error) *view {
	v := &view{Mapped: m}
	if err == nil {
		v.folders, err = fileFolder.Column(m.Index)
	}
	if err == nil {
		v.names, err = fileName.Column(m.Index)
	}
	if err == nil {
		v.sizes, err = fileSize.Column(m.Index)
	}
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (v *view) file(d goardex.Doc) (f file) {
	f.folder, _ = v.folders.At(d)
	f.name, _ = v.names.At(d)
	f.size, _ = v.sizes.At(d)
	return f
}

func (v *view) shown(t testing.TB, q goardex.Query, filter goardex.Filter, most int) (out []file, total int) {
	res, err := v.Search(t.Context(), goardex.Request{Query: q, Filter: filter, Sort: byName, Limit: most})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range res.Hits {
		out = append(out, v.file(h.Doc))
	}
	return out, res.Total
}

func shown(t testing.TB, w *live.Writer, search string, most int) ([]file, int) {
	m, err := w.Map()
	v := see(t, m, err)
	defer v.Close()
	return v.shown(t, fileWords.MatchInside(search), goardex.Filter{}, most)
}

// scan finds files as a database does that reads every name.
func scan(all []file, search, folder string) (out []file) {
	words := strings.Fields(strings.ToLower(search))
	for _, f := range all {
		name := strings.ToLower(f.name)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) &&
			(folder == "" || f.folder == folder || strings.HasPrefix(f.folder, folder+"/")) {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b file) int {
		return cmp(a.name, b.name, a.path(), b.path())
	})
	return out
}

func cmp(a, b, c, d string) int {
	if n := strings.Compare(a, b); n != 0 {
		return n
	}
	return strings.Compare(c, d)
}

// A search finds the names that have everything that was typed, in order, and nothing else.
// That stays so while files come and go.
func TestNames(t *testing.T) {
	all := list()
	dir := filepath.Join(t.TempDir(), "goardex")
	w := setAll(t, dir, all, 5000)
	defer func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	}()
	same := func(what string, got []file, total int, want []file) {
		t.Helper()
		if total != len(want) || !slices.Equal(got, want[:min(len(want), 100)]) {
			t.Errorf("%s: %d files, want %d, or others", what, total, len(want))
		}
	}
	check := func(all []file) {
		t.Helper()
		m, err := w.Map()
		v := see(t, m, err)
		defer v.Close()
		for kind, searches := range typed(list()) {
			found := 0
			for i, s := range searches {
				want := scan(all, s, "")
				got, total := v.shown(t, fileWords.MatchInside(s), goardex.Filter{}, 100)
				same(kind+" "+s, got, total, want)
				found += len(want)

				folder := all[i].folder
				if folder == "/" {
					continue
				}
				in := goardex.Or(fileFolder.In(folder), fileFolder.Prefix(folder+"/"))
				got, total = v.shown(t, fileWords.MatchInside(s), in, 100)
				same(s+" in "+folder, got, total, scan(all, s, folder))
			}
			if found == 0 {
				t.Errorf("%s finds nothing", kind)
			}
		}
		got, total := v.shown(t, goardex.Query{}, goardex.Filter{}, 100)
		same("everything", got, total, scan(all, "", ""))
	}
	check(all)

	all = slices.Clone(all)
	for i := range 100 { // each in the list once, however often it is set
		all[i].size++
		if err := w.Set(all[i].values()...); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range all[len(all)-100:] {
		if was, err := w.Remove(f.path()); err != nil || !was {
			t.Fatalf("%s was there: %t, %v", f.path(), was, err)
		}
	}
	all = all[:len(all)-100]
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
	check(all)

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	if w, err = live.OpenMapped(dir, fileFields...); err != nil {
		t.Fatal(err)
	}
	check(all)
}

// Legacy finds as many, if it is set up for that.
func TestNamesLegacy(t *testing.T) {
	all := list()
	ix := setAllLegacy(t, filepath.Join(t.TempDir(), "legacy"), all, 5000)
	defer ix.Close()
	for kind, searches := range typed(all) {
		for _, s := range searches[:4] {
			want := scan(all, s, "")
			if got, total := shownLegacy(t, ix, s, 100); total != len(want) || !slices.Equal(got, want[:min(len(want), 100)]) {
				t.Errorf("%s %q: %d files, want %d, or others", kind, s, total, len(want))
			}
		}
	}
}

func heap() float64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / 1e6
}

// peak returns the most memory in objects while f runs, above what there was before. That
// has garbage in it that was not collected yet, as what the system sees has.
func peak(f func()) float64 {
	before := heap()
	now := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	most, stop, done := 0., make(chan bool), make(chan bool)
	go func() {
		defer close(done)
		for {
			metrics.Read(now)
			most = max(most, float64(now[0].Value.Uint64())/1e6)
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	f()
	close(stop)
	<-done
	return max(most-before, 0)
}

// Reading folders and names keeps no more in memory than each different one once, as a
// string. That is a lot for a list of millions, so less would be better.
func TestNamesHeld(t *testing.T) {
	all, dir := list(), t.TempDir()
	if err := setAll(t, dir, all, files).Close(); err != nil {
		t.Fatal(err)
	}
	different := map[string]bool{}
	for _, f := range all {
		different["folder "+f.folder], different["name "+f.name] = true, true
	}
	most := 0.1 // for the rest of the index
	for s := range different {
		most += float64(len(s)+16) / 1e6 // 16 for a string that points to it
	}
	different = nil

	before := heap()
	m, err := live.Map(dir)
	v := see(t, m, err)
	if got, _ := v.shown(t, fileWords.MatchInside("mkv"), goardex.Filter{}, limit); len(got) != limit {
		t.Fatal(got)
	}
	held := heap() - before
	t.Logf("%.2f MB, of %.2f allowed", held, most)
	if held > most {
		t.Errorf("it holds %.2f MB, more than %.2f", held, most)
	}
	if err := v.Close(); err != nil {
		t.Error(err)
	}
	runtime.KeepAlive(all)
}

func BenchmarkInProgramsNames(b *testing.B) {
	all := list()
	dir := b.TempDir()
	folder, folderLegacy := filepath.Join(dir, "goardex"), filepath.Join(dir, "legacy")
	w := setAll(b, folder, all, 5000)
	ix := setAllLegacy(b, folderLegacy, all, 5000)
	defer func() {
		if err := errors.Join(w.Close(), ix.Close()); err != nil {
			b.Error(err)
		}
	}()
	b.Logf("on disk: legacy %.1f MB, goardex %.1f MB", size(b, folderLegacy), size(b, folder))

	kinds := typed(all)
	for _, kind := range []string{"part", "two parts", "Chinese", "common"} {
		searches := kinds[kind]
		b.Run("first page of "+kind+"/legacy", func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				shownLegacy(b, ix, searches[i%len(searches)], limit)
			}
		})
		b.Run("first page of "+kind+"/goardex", func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				shown(b, w, searches[i%len(searches)], limit)
			}
		})
	}

	// The program looks at every file that is found, a fifth of all.
	b.Run("every file of common/legacy", func(b *testing.B) {
		for b.Loop() {
			if got, _ := shownLegacy(b, ix, "mkv", files); len(got) < files/10 {
				b.Fatal(len(got))
			}
		}
	})
	b.Run("every file of common/goardex", func(b *testing.B) {
		for b.Loop() {
			m, err := w.Map()
			v := see(b, m, err)
			found, err := v.NewSearcher().Matches(b.Context(), nil, fileWords.MatchInside("mkv"), goardex.Filter{})
			if err != nil {
				b.Fatal(err)
			}
			n := 0
			for d := range found.All() {
				n += min(len(v.file(goardex.Doc(d)).name), 1)
			}
			if n < files/10 {
				b.Fatal(n)
			}
			v.Close()
		}
	})

	r := rand.New(rand.NewPCG(6, 1))
	next := func() file {
		f := all[r.IntN(len(all))]
		f.size = r.Int64N(1 << 30)
		return f
	}
	must := func(err error) {
		if err != nil {
			b.Fatal(err)
		}
	}
	set := func(f file) { must(w.Set(f.values()...)); must(w.Commit()) }
	setLegacy := func(f file) { must(ix.Index(f.path(), f.legacy())) }
	remove := func(f file) {
		_, err := w.Remove(f.path())
		must(err)
		must(w.Commit())
	}
	removeLegacy := func(f file) { must(ix.Delete(f.path())) }
	for _, s := range []struct {
		name        string
		set, remove func(file)
		search      func()
	}{
		{"legacy", setLegacy, removeLegacy, func() { shownLegacy(b, ix, kinds["part"][0], limit) }},
		{"goardex", set, remove, func() { shown(b, w, kinds["part"][0], limit) }},
	} {
		b.Run("save one/"+s.name, func(b *testing.B) {
			for b.Loop() {
				s.set(next())
			}
		})
		b.Run("first search after it/"+s.name, func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				s.set(next())
				b.StartTimer()
				s.search()
			}
		})
		b.Run("remove one/"+s.name, func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				f := next()
				s.set(f)
				b.StartTimer()
				s.remove(f)
				b.StopTimer()
				s.set(f)
				b.StartTimer()
			}
		})
		b.Run("60 saves with a search after each/"+s.name, func(b *testing.B) {
			most := 0.
			for b.Loop() {
				most = max(most, peak(func() {
					for range 60 {
						s.set(next())
						s.search()
					}
				}))
			}
			b.ReportMetric(most, "MB-peak")
		})
	}
}

// BenchmarkInProgramsNamesOpen opens the list and searches it once. MB-held is what stays
// in the program's memory after that, without what the system keeps of files.
func BenchmarkInProgramsNamesOpen(b *testing.B) {
	all := list()
	search := typed(all)["part"][0]
	dir := b.TempDir()
	folder, folderLegacy := filepath.Join(dir, "goardex"), filepath.Join(dir, "legacy")
	if err := errors.Join(setAll(b, folder, all, files).Close(), setAllLegacy(b, folderLegacy, all, files).Close()); err != nil {
		b.Fatal(err)
	}
	for _, s := range []struct {
		name string
		open func() (closeIt func() error)
	}{
		{"legacy", func() func() error {
			ix, err := bleve.Open(folderLegacy)
			if err != nil {
				b.Fatal(err)
			}
			shownLegacy(b, ix, search, limit)
			return ix.Close
		}},
		{"goardex", func() func() error {
			m, err := live.Map(folder)
			v := see(b, m, err)
			v.shown(b, fileWords.MatchInside(search), goardex.Filter{}, limit)
			return v.Close
		}},
	} {
		b.Run(s.name, func(b *testing.B) {
			b.ReportAllocs()
			var memory []float64
			for b.Loop() {
				b.StopTimer()
				before := heap()
				b.StartTimer()
				closeIt := s.open()
				b.StopTimer()
				memory = append(memory, heap()-before)
				if err := closeIt(); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
			slices.Sort(memory)
			b.ReportMetric(memory[len(memory)/2], "MB-held")
		})
	}
}

func BenchmarkInProgramsNamesBuild(b *testing.B) {
	all := list()
	for _, batch := range []int{1000, 5000, files} {
		for _, s := range []struct {
			name  string
			build func(dir string) error
		}{
			{"legacy", func(dir string) error { return setAllLegacy(b, dir, all, batch).Close() }},
			{"goardex", func(dir string) error { return setAll(b, dir, all, batch).Close() }},
		} {
			b.Run(fmt.Sprintf("%d at a time/%s", batch, s.name), func(b *testing.B) {
				most, onDisk := 0., 0.
				for b.Loop() {
					dir := filepath.Join(b.TempDir(), "index")
					most = max(most, peak(func() {
						if err := s.build(dir); err != nil {
							b.Fatal(err)
						}
					}))
					onDisk = size(b, dir)
				}
				b.ReportMetric(most, "MB-peak")
				b.ReportMetric(onDisk, "MB-on-disk")
			})
		}
	}
}
