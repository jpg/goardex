// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Service is an index that a program serves over HTTP, and opens again when it is
// told to. T is the program's own view of an index.
type Service[T any] struct {
	Open      func(path string) (*T, error)
	Summary   func(*T) Summary
	One, Many string // what a request is called
	Ask       string // tells a person how to use it, with %s for the address
	// Handler answers requests from the index that is live when they come.
	Handler func(live func() *T, log *Log) http.Handler
}

// Serve is an action that takes the path of an index. It adds its own flags to
// those of c.
func (s Service[T]) Serve(ctx context.Context, c *Command, args []string) error {
	listen := c.String("listen", "localhost:8080", "the `address` to answer at; \":8080\" lets other machines in")
	port := c.Uint("port", 8080, "answer at this `number` on this machine only, short for -listen localhost:number")
	format := c.String("log", "", "write the log as `text` or json; without this, text on a terminal and json elsewhere")
	quiet := c.Bool("quiet", false, "log only slow and failed requests")
	args, err := c.Take(args, 1, 1)
	if err != nil {
		return err
	}
	if c.Given("port") {
		if c.Given("listen") {
			return c.Refuse("-listen has a port already, so leave out -port")
		}
		if *port > math.MaxUint16 {
			return c.Refuse("-port is at most %d, not %d", math.MaxUint16, *port)
		}
		*listen = fmt.Sprintf("localhost:%d", *port)
	}
	if *format == "" && !IsTerminal(c.Stderr) {
		*format = "json"
	}
	if *format != "" && *format != "text" && *format != "json" {
		return c.Refuse("-log is text or json, not %q", *format)
	}
	log := NewLog(c.Stderr, *format == "json", *quiet, s.One, s.Many)
	again := make(chan os.Signal, 1)
	signal.Notify(again, syscall.SIGHUP) // before it can be asked, because otherwise SIGHUP ends it
	defer signal.Stop(again)
	start, path := time.Now(), args[0]
	first, err := s.Open(path)
	if err != nil {
		return err
	}
	took := time.Since(start)
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	if summary := s.Summary(first); log.json != nil {
		about := append([]slog.Attr{slog.String("version", programVersion())}, summary.attributes(path, took)...)
		log.json.LogAttrs(ctx, slog.LevelInfo, "serving", append(about, slog.String("address", l.Addr().String()))...)
	} else {
		fmt.Fprintf(c.Stderr, "%s %s\n%s: %s\n%s\nCtrl-C stops it.\n\n",
			c.program.Name, programVersion(), path, summary.text(took), fmt.Sprintf(s.Ask, FromHere(l.Addr())))
	}
	defer log.stopped()

	var live atomic.Pointer[T]
	live.Store(first)
	ctx, stop := context.WithCancel(ctx)
	var reading sync.WaitGroup
	defer reading.Wait()
	defer stop()
	reading.Go(func() {
		defer stop()
		s.readAgain(ctx, again, path, &live, log)
	})
	return ServeOn(ctx, l, s.Handler(live.Load, log))
}

// readAgain opens the index each time that it is asked to, and puts it in the
// place of the one before. It returns when ctx ends, or when the terminal has gone:
// closing its window sends SIGHUP too, and should end the server.
func (s Service[T]) readAgain(ctx context.Context, again <-chan os.Signal, path string, live *atomic.Pointer[T], log *Log) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-again:
		}
		if !log.reading(path) {
			return
		}
		start := time.Now()
		index, err := s.Open(path)
		var summary Summary
		if err == nil {
			live.Store(index)
			summary = s.Summary(index)
		}
		log.Read(path, summary, time.Since(start), err)
	}
}

// lastRequests is how long the requests that there are when a server stops can take. Tests
// change it.
var lastRequests = 10 * time.Second

// ServeOn answers requests until ctx ends, and then finishes those it has.
func ServeOn(ctx context.Context, l net.Listener, h http.Handler) error {
	server := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(l) }()
	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastRequests)
		defer cancel()
		if server.Shutdown(ctx) != nil {
			server.Close()
			return fmt.Errorf("stopped with requests that took more than %v", lastRequests)
		}
		return nil
	}
}

// FromHere is an address that a browser or program on this machine can use.
func FromHere(address net.Addr) string {
	tcp := address.(*net.TCPAddr)
	if tcp.IP.IsLoopback() || tcp.IP.IsUnspecified() {
		return fmt.Sprintf("localhost:%d", tcp.Port)
	}
	return tcp.String()
}

// Reply answers a request with JSON. If there is an error, whoever asked has gone.
func Reply(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store") // or a proxy can keep answers from before a new index
	w.WriteHeader(status)
	return WriteJSON(w, v)
}

// Failure is the answer to a request that went wrong.
type Failure struct {
	Error string `json:"error"`
}
