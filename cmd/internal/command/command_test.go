// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func write(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
	return path
}

// note is an index that only holds a text.
type note struct{ text string }

var notes = Service[note]{
	Open: func(path string) (*note, error) {
		data, err := os.ReadFile(path)
		return &note{string(data)}, err
	},
	Summary: func(n *note) Summary {
		return Summary{Text: Count(1, "note", "notes"), Attributes: []slog.Attr{slog.String("note", n.text)}, Bytes: len(n.text)}
	},
	One: "look", Many: "looks", Ask: "Look at http://%s/",
	Handler: func(live func() *note, log *Log) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			Reply(w, http.StatusOK, live().text)
			log.Request(Event{Outcome: "found", Status: http.StatusOK, Found: 1, Took: time.Microsecond})
		})
	},
}

var program = Program{Name: "noter", Usage: "how to use it\n", Actions: map[string]Action{
	"serve":   {Do: notes.Serve, Usage: "note.txt", Help: "Serves it.\n"},
	"version": Version,
	"fail": {Do: func(_ context.Context, c *Command, args []string) error {
		args, err := c.Take(args, 0, 9)
		return errors.Join(err, errors.New("goardex: one "+strings.Join(args, "+")), errors.New("noter: goarbell: two"))
	}},
	"stop": {Do: func(context.Context, *Command, []string) error { return fmt.Errorf("goardex: %w", context.Canceled) }},
}}

// says runs a program and returns its exit code and all it printed.
func says(t *testing.T, p *Program, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := p.Run(t.Context(), args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func expect(t *testing.T, code int, args []string, texts ...string) {
	t.Helper()
	got, stdout, stderr := says(t, &program, args...)
	if got != code {
		t.Errorf("%q: exit code %d, want %d", args, got, code)
	}
	for _, text := range texts {
		if !strings.Contains(stdout+stderr, text) {
			t.Errorf("%q does not say %q:\n%s%s", args, text, stdout, stderr)
		}
	}
}

func TestProgram(t *testing.T) {
	expect(t, 2, nil, "how to use it")
	for _, ask := range []string{"help", "-h", "-help", "--help"} {
		expect(t, 0, []string{ask}, "how to use it")
	}
	expect(t, 2, []string{"help", "sevre"}, `noter: there is no command "sevre"`, "how to use it")
	expect(t, 0, []string{"help", "serve"}, "usage: noter serve note.txt\n\nServes it.\n", "-listen address\n\tthe address to answer at", "(localhost:8080 unless you say)")
	expect(t, 0, []string{"version"}, "noter ", ", made with go")
	expect(t, 2, []string{"version", "please"}, "usage: noter version", `"noter help version" says more.`)
	expect(t, 2, []string{"serve", "-nonsense"}, "-nonsense", "usage: noter serve note.txt")
	expect(t, 2, []string{"serve"}, "usage: noter serve note.txt")
	expect(t, 1, []string{"fail", "a", "--", "-b"}, "noter: one a+-b\nnoter: noter: two\n")
	expect(t, 1, []string{"fail", "my goardex: notes: goarbell: x"}, "noter: one my goardex: notes: x\n") // the name of a file
	expect(t, 1, []string{"stop"}, "noter: stopped before it was done\n")

	short := Program{Name: "noter", Actions: program.Actions, Short: func(s string) string {
		return map[string]string{"x": "fail"}[s]
	}}
	if code, _, stderr := says(t, &short, "x", "y"); code != 1 || !strings.Contains(stderr, "one x+y") {
		t.Errorf("%d %s", code, stderr)
	}
	if code, _, stderr := says(t, &short, "y"); code != 2 || !strings.Contains(stderr, `no command or folder "y"`) {
		t.Errorf("%d %s", code, stderr)
	}
}

func TestMainExits(t *testing.T) {
	code := -1
	args, before := os.Args, Exit
	defer func() { os.Args, Exit = args, before }()
	os.Args, Exit = []string{"noter", "nothing"}, func(c int) { code = c }
	program.Main()
	if code != 2 {
		t.Errorf("exit code %d", code)
	}
}

func TestLog(t *testing.T) {
	events := []Event{
		{Outcome: "found", Status: 200, Found: 1234567, Took: 1234 * time.Microsecond, Text: "  more", Attributes: []slog.Attr{slog.String("more", "yes")}},
		{Outcome: "abandoned", Took: 100 * time.Millisecond},
		{Outcome: "refused", Status: 400, Problem: "no"},
		{Outcome: "failed", Status: 500, Took: 1500 * time.Millisecond, Problem: "bad"},
	}
	text := func(asJSON, quiet bool) []string {
		var b bytes.Buffer
		l := NewLog(&b, asJSON, quiet, "look", "looks")
		l.now = func() time.Time { return l.started.Truncate(24 * time.Hour).UTC() }
		for _, e := range events {
			l.Request(e)
		}
		return strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	}
	want := []string{
		`00:00:00  1,234,567 found   1.23 ms  more`,
		`00:00:00      abandoned    100 ms  slow`,
		`00:00:00        refused            no`,
		`00:00:00         failed     1.5 s  bad`,
	}
	if got := text(false, false); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := text(false, true); len(got) != 2 || !strings.Contains(got[0], "slow") || !strings.Contains(got[1], "failed") {
		t.Errorf("quiet: %q", got)
	}
	var lines []map[string]any
	for _, line := range text(true, false) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, m)
	}
	if first := lines[0]; !strings.HasSuffix(first["time"].(string), "Z") || first["msg"] != "look" || first["found"] != 1234567.0 || first["ms"] != 1.23 || first["more"] != "yes" {
		t.Errorf("%v", first)
	}
	if lines[1]["level"] != "WARN" || lines[2]["level"] != "INFO" || lines[3]["level"] != "ERROR" || lines[3]["problem"] != "bad" {
		t.Errorf("%v", lines[1:])
	}

	for asJSON, want := range map[bool]string{false: ": 2 looks, 1 refused, 1 failed.\n", true: `"looks":2,"refused":1,"failed":1,"seconds":0}` + "\n"} {
		var b bytes.Buffer
		l := NewLog(&b, asJSON, false, "look", "looks")
		for _, e := range events {
			l.Request(e)
		}
		if l.stopped(); !strings.HasSuffix(b.String(), want) {
			t.Errorf("%s, want %s", b.String(), want)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(123*time.Millisecond + 456*time.Microsecond)
		var b bytes.Buffer
		if NewLog(&b, true, false, "look", "looks").Request(events[0]); !strings.Contains(b.String(), `:00.123Z"`) {
			t.Error(b.String())
		}
	})
}

// Quiet leaves out what went well and in time.
func TestSlow(t *testing.T) {
	for took, want := range map[time.Duration]bool{99 * time.Millisecond: false, slow: true, 101 * time.Millisecond: true} {
		var b bytes.Buffer
		if NewLog(&b, false, true, "look", "looks").Request(Event{Outcome: "found", Took: took}); (b.Len() > 0) != want {
			t.Errorf("%v: %q", took, b.String())
		}
	}
}

// null is a device, as a terminal is.
func null(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestIsTerminal(t *testing.T) {
	null := null(t)
	file, err := os.Open(write(t, "log", ""))
	if err != nil {
		t.Fatal(err)
	}
	if !IsTerminal(null) || !IsTerminal(&checked{to: null}) || IsTerminal(file) || IsTerminal(io.Discard) {
		t.Error("cannot tell a terminal from a file")
	}
	file.Close()
	if IsTerminal(file) {
		t.Error("a closed file is a terminal")
	}
}

func TestFromHere(t *testing.T) {
	for address, want := range map[string]string{
		"127.0.0.1:80": "localhost:80", "[::1]:80": "localhost:80", "[::]:80": "localhost:80", "10.0.0.1:80": "10.0.0.1:80",
	} {
		tcp, err := net.ResolveTCPAddr("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		if got := FromHere(tcp); got != want {
			t.Errorf("%s gives %s", address, got)
		}
	}
}

func TestText(t *testing.T) {
	for n, want := range map[int]string{1: "1 byte", 999: "999 bytes", 1000: "1 KB", 2_345_678: "2.3 MB"} {
		if got := BytesText(n); got != want {
			t.Errorf("%d gives %s", n, got)
		}
	}
	if got := Tame("a\x1b[31m\nb"); got != `a\x1b[31m\nb` {
		t.Error(got)
	}
	if got := Tame(strings.Repeat("é", 61)); got != strings.Repeat("é", 60)+"…" {
		t.Error(got)
	}
}

func TestFiles(t *testing.T) {
	var v struct{ A int }
	for text, want := range map[string]string{`{"a": 1}`: "", `{"b": 1}`: `unknown field "b"`, `{} {}`: "something follows the JSON", `{} ]`: "something follows the JSON", `{} x`: "something follows the JSON", " null\n": "the JSON is null", ``: "EOF"} {
		if err := ReadJSON([]byte(text), &v); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

// writing calls a function that writes.
type writing func(io.Writer) (int64, error)

func (f writing) WriteTo(w io.Writer) (int64, error) { return f(w) }

func TestSave(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "out")
	hello := func() io.WriterTo { return strings.NewReader("hello") }
	names := func(want ...string) {
		t.Helper()
		entries, err := os.ReadDir(folder)
		var got []string
		for _, e := range entries {
			got = append(got, e.Name())
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("the folder has %q, %v", got, err)
		}
	}
	mode := func(path string) os.FileMode {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode()
	}
	if n, err := Save(t.Context(), hello(), path); n != 5 || err != nil {
		t.Error(n, err)
	}
	names("out")
	usual := filepath.Join(t.TempDir(), "usual")
	if err := os.WriteFile(usual, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if mode(path) != mode(usual) {
		t.Errorf("a new file has the mode %v", mode(path))
	}

	// The new file can be read by those who could read the old one, and nobody before it is there.
	// A file of the user's stays.
	if err := os.WriteFile(path+".tmp", []byte("mine"), 0o666); err != nil {
		t.Fatal(err)
	}
	for _, want := range []os.FileMode{0o600, 0o664, 0o640} {
		if err := os.Chmod(path, want); err != nil {
			t.Fatal(err)
		}
		old := mode(path)
		_, err := Save(t.Context(), writing(func(w io.Writer) (int64, error) {
			parts, err := filepath.Glob(path + ".*.tmp")
			if err != nil || len(parts) != 1 || runtime.GOOS != "windows" && mode(parts[0]) != 0o600 {
				t.Errorf("writes to %q, %v", parts, err)
			}
			return hello().WriteTo(w)
		}), path)
		if err != nil || mode(path) != old {
			t.Errorf("the mode was %v and is %v, %v", old, mode(path), err)
		}
	}
	names("out", "out.tmp")

	// If anything goes wrong, nothing is left over, and the old file is as it was.
	bad := errors.New("bad")
	ctx, stop := context.WithCancel(t.Context())
	for want, part := range map[error]writing{
		bad:          func(w io.Writer) (int64, error) { return 0, bad },
		os.ErrClosed: func(w io.Writer) (int64, error) { return 0, w.(until).to.(*os.File).Close() },
		context.Canceled: func(w io.Writer) (int64, error) {
			if _, err := w.Write([]byte("half")); err != nil {
				t.Error(err)
			}
			stop()
			n, err := hello().WriteTo(w)
			if err == nil {
				t.Error("goes on writing")
			}
			return n, err
		},
	} {
		c := t.Context()
		if want == context.Canceled {
			c = ctx
		}
		if _, err := Save(c, part, path); !errors.Is(err, want) {
			t.Errorf("%v, not %v", err, want)
		}
	}
	if _, err := Save(ctx, writing(func(io.Writer) (int64, error) { return 0, nil }), path); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	for _, to := range []string{folder, filepath.Join(folder, "no", "out")} {
		if _, err := Save(t.Context(), hello(), to); err == nil {
			t.Errorf("saved to %s", to)
		}
	}
	names("out", "out.tmp")
	if data, err := os.ReadFile(path); err != nil || string(data) != "hello" {
		t.Errorf("%q, %v", data, err)
	}
	if left, err := filepath.Glob(folder + ".*"); err != nil || len(left) > 0 {
		t.Errorf("%q are left over, %v", left, err)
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

func waitFor(t *testing.T, log *output, text string) {
	t.Helper()
	for start := time.Now(); !strings.Contains(log.String(), text); time.Sleep(time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("the log does not say %q: %s", text, log.String())
		}
	}
}

// serving runs a server while f does something, and returns its log.
func serving(t *testing.T, flags []string, f func(address string, log *output)) string {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var log output
	code := make(chan int, 1)
	go func() { code <- program.Run(ctx, append([]string{"serve"}, flags...), io.Discard, &log) }()
	address := ""
	if slices.Contains(flags, "text") {
		waitFor(t, &log, "Ctrl-C")
		_, address, _ = strings.Cut(log.String(), "http://")
		address, _, _ = strings.Cut(address, "/")
	} else {
		waitFor(t, &log, `"address":`)
		_, address, _ = strings.Cut(log.String(), `"address":"`)
		address, _, _ = strings.Cut(address, `"`)
	}
	f(address, &log)
	stop()
	if c := <-code; c != 0 {
		t.Errorf("exit code %d", c)
	}
	return log.String()
}

func look(t *testing.T, address, want string) {
	t.Helper()
	r, err := http.Get("http://" + address)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil || string(body) != want+"\n" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("%s, %v", body, err)
	}
}

func TestServe(t *testing.T) {
	path := write(t, "note.txt", "<hello>")
	once := func(address string, _ *output) { look(t, address, `"<hello>"`) }
	log := serving(t, []string{path, "-listen", "127.0.0.1:0"}, once)
	lines := strings.Split(strings.TrimSpace(log), "\n")
	if len(lines) != 3 || !strings.Contains(lines[0], `"msg":"serving","version":"`) || !strings.Contains(lines[0], `"note":"<hello>","bytes":7,"ms":`) ||
		!strings.Contains(lines[1], `"msg":"look","outcome":"found","status":200,"found":1`) || !strings.Contains(lines[2], `"msg":"stopped","looks":1,"refused":0,"failed":0`) {
		t.Errorf("%s", log)
	}
	log = serving(t, []string{path, "-port", "0", "-log", "text", "-quiet"}, once)
	if !strings.Contains(log, path+": 1 note, 7 bytes, opened in ") || !onlySlow(log) || !strings.Contains(log, ": 1 look, 0 refused, 0 failed.\n") {
		t.Errorf("%s", log)
	}
	expect(t, 2, []string{"serve", path, "-port", "80", "-listen", ":80"}, "noter: -listen has a port already, so leave out -port")
	expect(t, 2, []string{"serve", path, "-port", "65536"}, "noter: -port is at most 65535, not 65536", "usage: noter serve")
	expect(t, 1, []string{"serve", path, "-listen", "nowhere:x"}, "noter: listen")
	expect(t, 2, []string{"serve", path, "-log", "xml"}, `noter: -log is text or json, not "xml"`)
	expect(t, 1, []string{"serve", "no such file"}, "no such file")

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if err := ServeOn(t.Context(), l, http.NotFoundHandler()); err == nil {
		t.Error("serves without a connection")
	}
}

// onlySlow reports whether a log has no request that was fast. On a busy machine any can be slow.
func onlySlow(log string) bool {
	for line := range strings.Lines(log) {
		if strings.Contains(line, "found") && !strings.Contains(line, "slow") {
			return false
		}
	}
	return true
}

// A server that stops finishes the requests it has, but does not wait for ever.
func TestLastRequests(t *testing.T) {
	before := lastRequests
	defer func() { lastRequests = before }()
	for _, test := range []struct {
		wait time.Duration
		want string
	}{{time.Minute, ""}, {10 * time.Millisecond, "stopped with requests that took more than 10ms"}} {
		lastRequests = test.wait
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(t.Context())
		asked, answer, stopped := make(chan bool), make(chan bool), make(chan error, 1)
		go func() {
			stopped <- ServeOn(ctx, l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked <- true
				<-answer
			}))
		}()
		got := make(chan error, 1)
		go func() {
			r, err := http.Get("http://" + l.Addr().String())
			if err == nil {
				r.Body.Close()
			}
			got <- err
		}()
		<-asked
		stop()
		if test.want == "" {
			close(answer)
		}
		if err := <-stopped; (err == nil) != (test.want == "") || err != nil && err.Error() != test.want {
			t.Errorf("%v: %v", test.wait, err)
		}
		if err := <-got; (err == nil) != (test.want == "") {
			t.Errorf("%v: the request ends with %v", test.wait, err)
		}
		if test.want != "" {
			close(answer)
		}
	}
}

// A new index takes the place of the old one, unless it cannot be read.
func TestReadAgain(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		var live atomic.Pointer[note]
		live.Store(&note{"old"})
		ctx, stop := context.WithCancel(t.Context())
		again := make(chan os.Signal)
		var log output
		done := make(chan bool)
		path := filepath.Join(t.TempDir(), "note.txt")
		go func() {
			notes.readAgain(ctx, again, path, &live, NewLog(&log, asJSON, false, "look", "looks"))
			close(done)
		}()
		again <- syscall.SIGHUP // no file
		// Only then make one.
		for end := time.Now().Add(10 * time.Second); !strings.Contains(log.String(), "kept the old index") && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		if err := os.Rename(write(t, "note.txt", "new"), path); err != nil {
			t.Fatal(err)
		}
		again <- syscall.SIGHUP // it takes this when it is done with the one before
		stop()
		<-done
		if live.Load().text != "new" {
			t.Error(live.Load().text)
		}
		want := []string{"  reading " + path + " again\n", "kept the old index: open " + path, "  now 1 note, "}
		if asJSON {
			want = []string{`"level":"ERROR","msg":"kept the old index"`, `"msg":"read the new index"`, `"note":"new"`}
		}
		for _, text := range want {
			if !strings.Contains(log.String(), text) {
				t.Errorf("the log does not say %q:\n%s", text, log.String())
			}
		}
	}

	// A terminal that has gone cannot be written to.
	file, err := os.Open(write(t, "log", "")) // only for reading
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	again := make(chan os.Signal, 1)
	again <- syscall.SIGHUP
	log := NewLog(file, false, false, "look", "looks")
	log.Terminal = true
	notes.readAgain(t.Context(), again, "", nil, log) // returns
	if NewLog(null(t), true, false, "", "").Terminal || !NewLog(null(t), false, false, "", "").Terminal {
		t.Error("JSON is for a program, also at a terminal")
	}
	if log.Terminal = false; !log.reading("") {
		t.Error("stops because of a log file")
	}
}

func TestSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there is no SIGHUP")
	}
	path := write(t, "note.txt", "old")
	serving(t, []string{path, "-port", "0"}, func(address string, log *output) {
		look(t, address, `"old"`)
		if err := os.WriteFile(path, []byte("new"), 0o666); err != nil {
			t.Fatal(err)
		}
		self, err := os.FindProcess(os.Getpid())
		if err != nil {
			t.Fatal(err)
		}
		if err := self.Signal(syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		waitFor(t, log, `"msg":"read the new index"`)
		look(t, address, `"new"`)
	})
}
