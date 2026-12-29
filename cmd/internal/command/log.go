// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"sync"
	"time"
)

// slow is when a request is worth a look. Most take less than a millisecond.
const slow = 100 * time.Millisecond

// Log says what a server does: in short lines for a person, or as JSON for a
// program.
type Log struct {
	Terminal bool // whether it writes for a person at one

	to        io.Writer
	json      *slog.Logger // nil to write for a person
	quiet     bool         // whether to leave out requests that went well
	one, many string       // what a request is called
	now       func() time.Time

	mu                    sync.Mutex
	started               time.Time
	done, refused, failed int
}

// Event is one request.
type Event struct {
	Outcome string // "found", "refused", "abandoned" or "failed"
	Status  int    // 0 if there was no answer
	Found   int
	Took    time.Duration
	Problem string
	// What else there is to say: Text for a person, and Attributes for a program.
	Text       string
	Attributes []slog.Attr
}

// NewLog makes a log of requests of one kind, such as a "search" among "searches".
func NewLog(to io.Writer, asJSON, quiet bool, one, many string) *Log {
	l := &Log{Terminal: !asJSON && IsTerminal(to), to: to, quiet: quiet, one: one, many: many, now: time.Now, started: time.Now()}
	if asJSON {
		l.json = slog.New(slog.NewJSONHandler(to, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				a.Value = slog.TimeValue(a.Value.Time().UTC().Truncate(time.Millisecond))
			}
			return a
		}}))
	}
	return l
}

// IsTerminal says whether a person is probably reading.
func IsTerminal(w io.Writer) bool {
	if c, ok := w.(*checked); ok {
		w = c.to
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (l *Log) clock() string { return l.now().Format(time.TimeOnly) }

// reading says that the index is being read again. It returns false if that was for
// a person whose terminal has gone.
func (l *Log) reading(path string) bool {
	if l.json != nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err := fmt.Fprintf(l.to, "%s  reading %s again\n", l.clock(), path)
	return err == nil || !l.Terminal
}

// Read says how that went.
func (l *Log) Read(path string, s Summary, took time.Duration, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.json != nil && err != nil:
		l.json.Error("kept the old index", "index", path, "problem", err.Error())
	case l.json != nil:
		l.json.LogAttrs(context.Background(), slog.LevelInfo, "read the new index", s.attributes(path, took)...)
	case err != nil:
		fmt.Fprintf(l.to, "%s  kept the old index: %v\n", l.clock(), err)
	default:
		fmt.Fprintf(l.to, "%s  now %s\n", l.clock(), s.text(took))
	}
}

// Request adds a line for a request.
func (l *Log) Request(e Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	level := slog.LevelInfo
	switch e.Outcome {
	case "refused":
		l.refused++
	case "failed":
		l.failed++
		level = slog.LevelError
	default:
		l.done++
		if e.Took >= slow {
			level = slog.LevelWarn
		}
	}
	if l.quiet && level == slog.LevelInfo {
		return
	}
	if l.json != nil {
		l.json.LogAttrs(context.Background(), level, l.one, e.attributes()...)
		return
	}
	outcome := e.Outcome
	if outcome == "found" {
		outcome = Number(e.Found) + " found"
	}
	took := ""
	if e.Took > 0 {
		took = DurationText(e.Took)
	}
	line := fmt.Sprintf("%s  %13s  %8s", l.clock(), outcome, took)
	if level == slog.LevelWarn {
		line += "  slow"
	}
	if e.Problem != "" {
		line += "  " + e.Problem
	}
	fmt.Fprintln(l.to, line+e.Text)
}

func (e Event) attributes() []slog.Attr {
	out := []slog.Attr{slog.String("outcome", e.Outcome)}
	if e.Status != 0 {
		out = append(out, slog.Int("status", e.Status))
	}
	if e.Outcome == "found" {
		out = append(out, slog.Int("found", e.Found))
	}
	out = append(out, slog.Float64("ms", Milliseconds(e.Took)))
	if e.Problem != "" {
		out = append(out, slog.String("problem", e.Problem))
	}
	return append(out, e.Attributes...)
}

func (l *Log) stopped() {
	l.mu.Lock()
	defer l.mu.Unlock()
	up := l.now().Sub(l.started)
	if l.json != nil {
		l.json.Info("stopped", l.many, l.done, "refused", l.refused, "failed", l.failed, "seconds", math.Round(up.Seconds()))
		return
	}
	fmt.Fprintf(l.to, "\nStopped after %s: %s, %s refused, %s failed.\n",
		up.Round(time.Second), Count(l.done, l.one, l.many), Number(l.refused), Number(l.failed))
}

// Summary says what is in an index.
type Summary struct {
	Text       string // such as "7 pages in en, fr"
	Attributes []slog.Attr
	Bytes      int
}

func (s Summary) text(took time.Duration) string {
	return fmt.Sprintf("%s, %s, opened in %s", s.Text, BytesText(s.Bytes), DurationText(took))
}

func (s Summary) attributes(path string, took time.Duration) []slog.Attr {
	out := append([]slog.Attr{slog.String("index", path)}, s.Attributes...)
	return append(out, slog.Int("bytes", s.Bytes), slog.Float64("ms", Milliseconds(took)))
}
