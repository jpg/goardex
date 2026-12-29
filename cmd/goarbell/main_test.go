// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jpg/goardex"
	"github.com/jpg/goardex/analysis/plain"
	"github.com/jpg/goardex/cmd/internal/command"
	"github.com/jpg/goardex/goarbell"
)

const wishes = `[
	{"key": "ann", "query": "diving WATCHES", "filter": ["Brand:Rolex", "brand:Omega", "tags:steel"], "ranges": {"Year": {"from": 1960, "to": 1969}}},
	{"key": "ben", "filter": ["brand:Rolex"], "without": ["tags:gold"]},
	{"key": "cleo", "query": "montre", "language": "fr-CH"},
	{"key": "dan", "language": "fr"},
	{"key": "eve", "ranges": {"price": {"to": 9000.5}}},
	{"key": "fay", "query": "uhr", "language": "de"}, {"key": "gil", "query": "reloj", "language": "es"},
	{"key": "hal", "query": "orologio", "language": "it"}, {"key": "ida", "query": "relógio", "language": "pt_BR"}
]`

const pages = `[
	{"url": "/diver/", "title": "A diver from 1969", "description": "Steel and black.", "content": "A watch for diving.",
	 "facets": {"BRAND": ["Rolex"], "tags": ["diving", "steel", ""]}, "numbers": {"year": 1969}, "meta": {"thumb": "/diver.webp"}},
	{"url": "/fr/plongee/", "title": "Montre de plongée", "language": "fr-CH", "facets": {"brand": ["Rolex"], "tags": ["gold"], "colour": ["red"]}, "numbers": {"price": 9000.5}},
	{"url": "/pt/", "title": "Um relógio", "language": "pt"},
	{"url": "/plain/", "title": "Nothing <else>"}
]`

func write(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
	return path
}

// goarbellSays runs the program and returns its exit code and all it printed.
func goarbellSays(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := program.Run(t.Context(), args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func buildFrom(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "wishes.goarbell")
	if code, _, stderr := goarbellSays(t, "build", "-o", path, write(t, "wishes.json", text)); code != 0 {
		t.Fatal(stderr)
	}
	return path
}

func openFrom(t *testing.T, text string) *book {
	t.Helper()
	b, err := openBook(buildFrom(t, text))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// expect runs the program, and looks for texts in what it printed.
func expect(t *testing.T, code int, args []string, texts ...string) {
	t.Helper()
	got, stdout, stderr := goarbellSays(t, args...)
	if got != code {
		t.Errorf("%q: exit code %d, want %d", args, got, code)
	}
	for _, text := range texts {
		if !strings.Contains(stdout+stderr, text) {
			t.Errorf("%q does not say %q:\n%s%s", args, text, stdout, stderr)
		}
	}
}

func TestHelp(t *testing.T) {
	expect(t, 2, nil, "goarbell build -o")
	expect(t, 2, []string{"bild"}, `no command "bild"`, "goarbell build -o")
	expect(t, 2, []string{"help", "bild"}, `no command "bild"`)
	for _, ask := range []string{"help", "-h", "-help", "--help"} {
		expect(t, 0, []string{ask}, "goarbell build -o")
	}
	for name := range program.Actions {
		for _, args := range [][]string{{"help", name}, {name, "-h"}, {name, "--help"}} {
			code, stdout, stderr := goarbellSays(t, args...)
			if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "usage: goarbell "+name) {
				t.Errorf("%q: %d\n%s%s", args, code, stdout, stderr)
			}
		}
		expect(t, 2, []string{name, "-nonsense"}, "-nonsense", "goarbell help "+name)
	}
	for _, name := range []string{"build", "match", "serve", "check", "info"} {
		expect(t, 2, []string{name}, "usage: goarbell "+name)
	}
	expect(t, 2, []string{"build", "wishes.json"}, "usage: goarbell build")
	expect(t, 0, []string{"help", "match"}, "-limit many", "(10 unless you say)")
	expect(t, 0, []string{"version"}, "goarbell ", "made with go")
	expect(t, 2, []string{"version", "please"}, "usage: goarbell version")
}

func TestProgram(t *testing.T) {
	code := -1
	args, before := os.Args, command.Exit
	defer func() { os.Args, command.Exit = args, before }()
	os.Args, command.Exit = []string{"goarbell", "version"}, func(c int) { code = c }
	main()
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
}

func TestBuild(t *testing.T) {
	path := buildFrom(t, wishes)
	expect(t, 0, []string{"check", path}, "complete and undamaged")
	expect(t, 0, []string{"info", path}, "9 wishes, ", "text.fr (text, goardex-french)", "text.other (text, goardex-words)", "facets.brand (keyword)", "numbers.year (float64)", "language (keyword)")

	// The same wishes give the same bytes.
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		again, err := os.ReadFile(buildFrom(t, wishes))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, again) {
			t.Fatal("the same wishes gave different bytes")
		}
	}

	out := filepath.Join(t.TempDir(), "out")
	expect(t, 0, []string{"build", write(t, "a", `[{"key": "a", "language": "en"}]`), write(t, "b", `[{"key": "b", "language": "en"}]`), "-o", out}, "2 wishes, ")
	expect(t, 0, []string{"build", "-o", out, "--", write(t, "a", `[{"key": "a", "language": "en"}]`)}, "1 wish, ")
	expect(t, 0, []string{"build", "-o", out, "-allow-empty", write(t, "a", `[]`)}, "0 wishes, ")
	expect(t, 0, []string{"match", out, write(t, "pages.json", pages)}, "0 wishes")
	expect(t, 0, []string{"build", "-o", out, write(t, "a", `[{"key": "a", "query": "Brand:Rolex Brand:Omega colour:red https://goaring.com 12:30 x:y"}, {"key": "b", "query": "brand:Omega", "filter": ["Colour:red"]}]`)},
		"\"Brand:Rolex\" is taken for words. If Brand is a facet, say -facets Brand\n\"x:y\" is taken")
	if _, err := os.Stat(out + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file is left over: %v", err)
	}
}

func TestBuildRefuses(t *testing.T) {
	long := strings.Repeat("x", 1<<16)
	for text, want := range map[string]string{
		`{}`:                            "cannot unmarshal object",
		`[]`:                            "there are no wishes; if that is right, say -allow-empty",
		`null`:                          "the JSON is null",
		`[] ]`:                          "something follows",
		`[{"key": "a", "filters": []}]`: `unknown field "filters"`,
		`[{"key": "a"}] []`:             "something follows",
		`[{"query": "a"}]`:              "wish 1 needs a key",
		`[{"key": "a"}, {"key": "a"}]`:  `wish 2: a wish before it also has the key "a"`,
		`[{"key": "a", "query": " "}]`:  "a: it asks for nothing",
		`[{"key": "a", "query": "the", "language": "en"}]`:                      `a: "the" has no words to look for`,
		`[{"key": "a", "query": "` + long + `", "language": "en"}]`:             `has no words to look for`, // it is too long
		`[{"key": "a", "filter": ["Rolex"]}]`:                                   `"Rolex": a filter is a facet and a value`,
		`[{"key": "a", "without": [":Rolex"]}]`:                                 `":Rolex": a filter is`,
		`[{"key": "a", "filter": ["brand:"]}]`:                                  `"brand:": a filter is`,
		`[{"key": "a", "without": ["brand:"]}]`:                                 `"brand:": a filter is`,
		`[{"key": "a", "query": "the of", "language": "en-GB"}]`:                `a: "the of" has no words to look for`,
		`[{"key": "a", "query": "-the", "language": "en"}]`:                     `a: "-the" has no words to look for`,
		`[{"key": "a", "query": "diving wat*"}]`:                                `a: "wat*": a wish cannot have a word that is not finished`,
		`[{"key": "a", "query": "title:wat*"}]`:                                 `"wat*": a wish`,
		`[{"key": "a", "query": "brand:\"Patek Ph\"*", "filter": ["brand:x"]}]`: `"Patek Ph*": a wish`,
		`[{"key": "a", "ranges": {"year": {}}}]`:                                `the range of "year" needs from, to or both`,
		`[{"key": "a", "ranges": {"year": null}}]`:                              `the range of "year" needs from, to or both`,
		`[{"key": "a", "ranges": {"year": {"from": 9, "to": 1}}}]`:              `the range of "year" goes from 9 down to 1`,
		`[{"key": "a", "ranges": {"year": {"to": 9}, "YEAR": {"from": 1}}}]`:    `the number "year" is there twice`,
		`[{"key": "a", "filter": ["` + long + `:x"]}]`:                          "a name is 1 to 255 bytes",
		`[{"key": "a", "filter": ["x:` + long + `"]}]`:                          `wish "a": field "facets.x": a value of 65536 bytes`,
	} {
		expect(t, 1, []string{"build", "-o", filepath.Join(t.TempDir(), "out"), write(t, "wishes.json", text)}, want)
	}
	file := write(t, "wishes.json", wishes)
	expect(t, 1, []string{"build", "-o", "out", "no such file"}, "no such file")
	expect(t, 1, []string{"build", "-o", filepath.Join(t.TempDir(), "no", "out"), file}, filepath.Join("no", "out"))
	folder := t.TempDir()
	expect(t, 1, []string{"build", "-o", folder, file}, "goarbell: ")
	if _, err := os.Stat(folder + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file is left over: %v", err)
	}
}

func TestMatch(t *testing.T) {
	path, file := buildFrom(t, wishes), write(t, "pages.json", pages)
	code, stdout, stderr := goarbellSays(t, "match", path, file)
	want := `A diver from 1969
/diver/
2 wishes
  ann
  ben

Montre de plongée
/fr/plongee/
3 wishes
  cleo
  dan
  eve

Um relógio
/pt/
1 wish
  ida

Nothing <else>
/plain/
0 wishes
`
	if code != 0 || stdout != want {
		t.Errorf("%d: %s%s", code, stdout, stderr)
	}
	expect(t, 0, []string{"match", path, file, "-json", "-limit", "1", "-offset", "1"},
		`{"url":"/diver/","total":2,"results":[{"id":1,"key":"ben"}]}`+"\n"+`{"url":"/fr/plongee/","total":3,"results":[{"id":3,"key":"dan"}]}`+"\n"+
			`{"url":"/pt/","total":1,"results":[]}`+"\n")
	expect(t, 0, []string{"match", path, file, "-json"}, `"results":[{"id":2,"key":"cleo"},{"id":3,"key":"dan"},{"id":4,"key":"eve"}]}`)
	expect(t, 0, []string{"match", path, file, "-limit", "1"}, "/diver/\n2 wishes\n  ann\n  and 1 more\n", "/fr/plongee/\n3 wishes\n  cleo\n  and 2 more\n", "/pt/\n1 wish\n  ida\n\n")
	expect(t, 0, []string{"match", path, file, "-limit", "1", "-offset", "1"}, "/diver/\n2 wishes\n  ben\n\n", "/fr/plongee/\n3 wishes\n  dan\n  and 1 more\n")
	expect(t, 0, []string{"match", path, file, "-explain"}, "  ann\n    yes  facets.brand is \"Omega\" or \"Rolex\"\n", "  dan\n    yes  language is \"fr\"\n")
	expect(t, 0, []string{"match", path, file, "-key", "ben", "-explain"},
		"/diver/\n1 wish\n  ben\n", "/fr/plongee/\n0 wishes\n  ben\n", "    no   not: facets.tags is \"gold\"\n", "    yes  facets.brand is \"Rolex\"\n")

	expect(t, 0, []string{"match", path, file, "-key", "ann", "-explain"}, "    yes  text.en has the word \"dive\"\n", "    yes  numbers.year is from 1960 to 1969\n",
		"/pt/\n0 wishes\n  ann\n    no   facets.brand is", "    no   text.pt has the word \"diving\"\n")

	many := []wish{}
	for i := range 12 {
		many = append(many, wish{Key: fmt.Sprint(i), Language: "en"})
	}
	data, err := json.Marshal(many)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, 0, []string{"match", buildFrom(t, string(data)), file}, "  9\n  and 2 more\n")
	expect(t, 0, []string{"match", buildFrom(t, string(data)), file, "-json"}, `{"id":11,"key":"11"}]}`)

	expect(t, 1, []string{"match", path, file, "-key", "zoe"}, `goarbell: "zoe": no such wish`)
	expect(t, 2, []string{"match", path, file, "-limit", "-1"}, "negative", "usage: goarbell match")
	expect(t, 2, []string{"match", path, file, "-json", "-explain"}, "leave out -explain")
	expect(t, 1, []string{"match", path, "no such file"}, "no such file")
	expect(t, 1, []string{"match", "no such file", file}, "no such file")
	expect(t, 1, []string{"match", path, write(t, "p", `[{"url": "a"}]`)}, `page 1 ("a", "") needs a url and a title`)
	expect(t, 1, []string{"match", path, write(t, "p", `[{"url": "a", "titel": "A"}]`)}, `unknown field "titel"`)
	expect(t, 1, []string{"match", path, write(t, "p", `[{"url": "a", "title": "A"}, {"url": "b", "title": "B", "numbers": {"a": 1, "A": 2}}]`)}, `p: page 2: the number "a" is there twice`)
	expect(t, 1, []string{"info", "no such file"}, "no such file")
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left") }

func TestFullDisk(t *testing.T) {
	path, file := buildFrom(t, wishes), write(t, "pages.json", pages)
	for _, args := range [][]string{{"match", path, file}, {"match", path, file, "-json"}, {"check", path}, {"info", path}} {
		var stderr bytes.Buffer
		if code := program.Run(t.Context(), args, fullDisk{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "no space left") {
			t.Errorf("%q: exit code %d, %s", args, code, stderr.String())
		}
	}
}

// index makes one with a program's own fields.
func index(t *testing.T, fields ...goardex.Field) string {
	t.Helper()
	b, err := goarbell.NewBuilder(fields...)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "own.goarbell")
	if _, err := command.Save(t.Context(), b, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOtherIndexes(t *testing.T) {
	file := write(t, "pages.json", pages)
	own := index(t, goardex.Bool("boxed"))
	expect(t, 0, []string{"check", own}, "undamaged")
	expect(t, 0, []string{"info", own}, "0 wishes, ", "boxed (bool)")
	expect(t, 1, []string{"match", own, file}, "goarbell build did not make this index")
	expect(t, 1, []string{"match", index(t, language, goardex.Text("text.en", plain.Analyzer)), file}, "build it again")
	expect(t, 1, []string{"match", index(t, goardex.Keyword("facets.brand")), file}, "goarbell build did not make this index")
	for _, name := range []string{"brand", "text.xx", "text.nb", "facet.brand"} {
		expect(t, 1, []string{"match", index(t, language, goardex.Keyword(name)), file}, "goarbell build did not make this index")
	}
	expect(t, 1, []string{"serve", index(t, language, goardex.Int64("facets.brand"))}, "another type")
}

func TestCheck(t *testing.T) {
	good := buildFrom(t, wishes)
	data, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	short := write(t, "short", string(data[:len(data)-1]))
	changed := bytes.Clone(data)
	changed[len(changed)-1]++
	wrong := write(t, "wrong", string(changed))
	code, stdout, stderr := goarbellSays(t, "check", short, good, wrong, write(t, "text", "hello"))
	if code != 1 || stdout != good+": complete and undamaged\n" {
		t.Errorf("%d: %s", code, stdout)
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "goarbell: "+short+": damaged index: ") ||
		!strings.HasPrefix(lines[1], "goarbell: "+wrong+": damaged index: ") || !strings.HasSuffix(lines[2], string(filepath.Separator)+"text: not an index") {
		t.Errorf("%q", lines)
	}
}

func only(b *book) func() *book { return func() *book { return b } }

// ask sends a request to a handler, and returns the answer and the log.
func ask(t *testing.T, b *book, method, target string, body io.Reader) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var logged bytes.Buffer
	log := command.NewLog(&logged, false, false, "match", "matches")
	w := httptest.NewRecorder()
	handler(only(b), log).ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, target, body))
	return w, logged.String()
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// gone is the answer to someone who has left.
type gone struct{ http.ResponseWriter }

func (gone) Write([]byte) (int, error) { return 0, errors.New("gone") }

func TestHandler(t *testing.T) {
	b := openFrom(t, wishes)
	const page = `{"url": "/diver/", "facets": {"brand": ["Rolex"]}, "numbers": {"price": 1}}`
	for _, c := range []struct {
		method, target, page string
		status               int
		body, log            string
	}{
		{"POST", "/api/match", page, 200, `{"url":"/diver/","total":2,"results":[{"id":1,"key":"ben"},{"id":4,"key":"eve"}]}`, "  /diver/\n"},
		{"POST", "/api/match?limit=1&offset=1", page, 200, `{"url":"/diver/","total":2,"results":[{"id":4,"key":"eve"}]}`, "        2 found  "},
		{"POST", "/api/match?offset=2", page, 200, `{"url":"/diver/","total":2,"results":[]}`, ""},
		{"POST", "/api/match", `{}`, 200, `{"total":0,"results":[]}`, "0 found"},
		{"POST", "/api/match", `{"titel": "A"}`, 400, `{"error":"json: unknown field \"titel\""}`, "refused"},
		{"POST", "/api/match", `{} {}`, 400, `{"error":"something follows the JSON"}`, ""},
		{"POST", "/api/match", `{"facets": {"brand": ["` + strings.Repeat("x", 1<<16) + `"]}}`, 400, `{"error":"goarbell: field \"facets.brand\": a value of 65536 bytes; at most 65535"}`, ""},
		{"POST", "/api/match", `null`, 400, `{"error":"the JSON is null"}`, ""},
		{"POST", "/api/match", `{"numbers": {"a": 1, "A": 1}}`, 400, `{"error":"the number \"a\" is there twice, in small and in large letters"}`, ""},
		{"POST", "/api/match", `{"site": "/v1/", "numbers": {"price": null, "year": null}}`, 200, `{"total":0,"results":[]}`, ""},
		{"POST", "/api/match", ``, 400, `{"error":"EOF"}`, ""},
		{"POST", "/api/match", `"` + strings.Repeat("x", maxPage), 413, `{"error":"a page is at most 16777216 bytes"}`, ""},
		{"POST", "/api/match?limit=ten", page, 400, `{"error":"limit must be a whole number, from 0"}`, "limit must be"},
		{"POST", "/api/match?offset=-1", page, 400, `{"error":"offset must be a whole number, from 0"}`, ""},
		{"POST", "/api/match?limit=%zz", page, 400, `{"error":"the address is not encoded as it should be"}`, ""},
		{"POST", "/api/match", "{}" + strings.Repeat(" ", 16<<20-2), 200, `{"total":0,"results":[]}`, ""},
		{"POST", "/api/match", "{}" + strings.Repeat(" ", 16<<20-1), 413, `{"error":"a page is at most 16777216 bytes"}`, ""},
		{"POST", "/api/match?limit=0&x=" + strings.Repeat("1", 4000-len("limit=0&x=")), page, 200, `{"url":"/diver/","total":2,"results":[]}`, ""},
		{"POST", "/api/match?limit=0&x=" + strings.Repeat("1", 4001-len("limit=0&x=")), page, 400, `{"error":"an address is at most 4000 bytes"}`, ""},
		{"POST", "/api/match?limit=" + strings.Repeat("1", 4000), page, 400, `{"error":"an address is at most 4000 bytes"}`, ""},
		{"GET", "/api/match", "", 405, `{"error":"send a page to POST /api/match"}`, "  send a page to POST /api/match, not GET /api/match\n"},
		{"POST", "/health", "", 405, `{"error":"send a page to POST /api/match"}`, ""},
		{"POST", "/match", page, 404, `{"error":"send a page to POST /api/match"}`, ""},
	} {
		w, log := ask(t, b, c.method, c.target, strings.NewReader(c.page))
		if allow := map[string]string{"/health": "GET, HEAD", "/api/match": "POST"}[c.target]; c.status == 405 && w.Header().Get("Allow") != allow {
			t.Errorf("%s: %v", c.target, w.Header())
		}
		if w.Code != c.status || w.Body.String() != c.body+"\n" || w.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%.80s: %d %v\n%s", c.target, w.Code, w.Header(), w.Body)
		}
		if !strings.Contains(log, c.log) {
			t.Errorf("%.80s: the log does not say %q: %q", c.target, c.log, log)
		}
	}

	// Without a limit everyone is there. No other site may read who.
	var many []wish
	for i := range 111 {
		many = append(many, wish{Key: fmt.Sprintf("person %d", i), Language: "en"})
	}
	data, err := json.Marshal(many)
	if err != nil {
		t.Fatal(err)
	}
	crowd := openFrom(t, string(data))
	for _, method := range []string{"POST", "OPTIONS"} {
		r := httptest.NewRequest(method, "/api/match", strings.NewReader(`{}`))
		r.Header.Set("Origin", "https://other.example")
		r.Header.Set("Content-Type", "text/plain")
		var logged bytes.Buffer
		w := httptest.NewRecorder()
		handler(only(crowd), command.NewLog(&logged, true, false, "match", "matches")).ServeHTTP(w, r)
		for name := range w.Header() {
			if strings.HasPrefix(name, "Access-Control-") {
				t.Errorf("%s: %v", method, w.Header())
			}
		}
		var a answer
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || method == "POST" && (a.Total != 111 || len(a.Results) != 111 || a.Results[110].Key != "person 110") {
			t.Errorf("%s: %d of %d, %v", method, len(a.Results), a.Total, err)
		}
		if strings.Contains(logged.String(), "person") {
			t.Errorf("the log says who: %s", logged.String())
		}
	}

	var logged bytes.Buffer
	log := command.NewLog(&logged, true, false, "match", "matches")
	handler(func() *book { return b }, log).ServeHTTP(gone{httptest.NewRecorder()}, httptest.NewRequest("POST", "/api/match", strings.NewReader(page)))
	if !strings.Contains(logged.String(), `"outcome":"abandoned","ms":`) {
		t.Errorf("%s", logged.String())
	}
	if w, log := ask(t, b, "GET", "/health", nil); w.Code != 200 || w.Body.String() != `{"status":"ok","wishes":9}`+"\n" || log != "" {
		t.Errorf("%d %s: %s", w.Code, w.Body, log)
	}
	if w, log := ask(t, b, "POST", "/api/match", broken{}); w.Code != 408 || w.Body.String() != `{"error":"the page did not arrive"}`+"\n" || !strings.Contains(log, "refused") {
		t.Errorf("%s: %s", w.Body, log)
	}
}

// output can be read while the server writes it.
type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// serving starts the server, sends it pages, and returns its log.
func serving(t *testing.T, path string, sent int, flags ...string) string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var log output
	code := make(chan int, 1)
	go func() {
		args := append([]string{"serve", path}, flags...)
		if !slices.Contains(flags, "-port") {
			args = append(args, "-listen", "127.0.0.1:0")
		}
		code <- program.Run(ctx, args, io.Discard, &log)
	}()
	address := ""
	for start := time.Now(); address == ""; time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("it did not start: %s", log.String())
		}
		s := log.String()
		if _, rest, ok := strings.Cut(s, `"address":"`); ok {
			address, _, _ = strings.Cut(rest, `"`)
		} else if _, rest, ok := strings.Cut(s, "http://"); ok {
			address, _, _ = strings.Cut(rest, "/")
		}
	}
	for range sent {
		r, err := http.Post("http://"+address+"/api/match", "application/json", strings.NewReader(`{"url": "/new/", "facets": {"brand": ["Rolex"]}}`))
		if err != nil {
			t.Fatal(err)
		}
		var a answer
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil || a.Total != 1 || a.Results[0].Key != "ben" {
			t.Errorf("%+v, %v", a, err)
		}
		r.Body.Close()
	}
	stop()
	if c := <-code; c != 0 {
		t.Errorf("exit code %d", c)
	}
	return log.String()
}

func TestServe(t *testing.T) {
	path := buildFrom(t, wishes)
	log := serving(t, path, 1)
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"msg":"serving"`) || !strings.Contains(lines[0], `"wishes":9,`) || !strings.Contains(lines[1], `"found":1`) ||
		!strings.Contains(lines[1], `"url":"/new/"`) || strings.Contains(log, "ben") || !strings.Contains(lines[2], `"msg":"stopped","matches":1,"refused":0`) {
		t.Errorf("%s", log)
	}
	if log := serving(t, path, 1, "-log", "text"); !strings.Contains(log, "9 wishes, ") || !strings.Contains(log, ": 1 match, 0 refused, 0 failed.\n") {
		t.Errorf("%s", log)
	}
	if log := serving(t, path, 2, "-log", "text", "-quiet"); !strings.Contains(log, ": 2 matches, ") {
		t.Errorf("%s", log)
	}
	if log := serving(t, path, 1, "-port", "0"); !strings.Contains(log, `"address":"127.0.0.1:`) && !strings.Contains(log, `"address":"[::1]:`) {
		t.Errorf("%s", log)
	}
	expect(t, 2, []string{"serve", path, "-port", "80", "-listen", ":80"}, "leave out -port")
	expect(t, 2, []string{"serve", path, "-port", "65536"}, "goarbell: -port is at most 65535")
	expect(t, 2, []string{"serve", path, "-log", "xml"}, `-log is text or json, not "xml"`)
	expect(t, 1, []string{"serve", "no such file"}, "no such file")
}
