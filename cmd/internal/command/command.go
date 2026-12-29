// SPDX-License-Identifier: Apache-2.0

// Package command holds what the goardex and goarbell commands have in common:
// their arguments, their log, and how they serve an index over HTTP.
package command

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
)

// Program is a command such as goardex.
type Program struct {
	Name    string
	Usage   string // what it says without arguments
	Actions map[string]Action
	// Short, if set, returns the action that a first argument is short for, or "".
	Short func(string) string
}

// Action is something that a program can do.
type Action struct {
	Do    func(context.Context, *Command, []string) error
	Usage string // the arguments
	Help  string
}

// Exit ends the program. Tests change it.
var Exit = os.Exit

// Main runs the program with the arguments that it was started with, and ends it.
func (p *Program) Main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // so that a second Ctrl-C stops it at once
	Exit(p.Run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// Run returns 0 if all went well, 1 if something failed, and 2 if it did not
// understand the arguments.
func (p *Program) Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, p.Usage)
		return 2
	}
	name, args := args[0], args[1:]
	if name == "help" || name == "-h" || name == "-help" || name == "--help" {
		if len(args) == 0 {
			fmt.Fprint(stdout, p.Usage)
			return 0
		}
		name, args = args[0], []string{"-h"}
	}
	a, ok := p.Actions[name]
	if !ok && p.Short != nil {
		if long := p.Short(name); long != "" {
			args = append([]string{name}, args...)
			name, a, ok = long, p.Actions[long], true
		}
	}
	if !ok {
		what := "command"
		if p.Short != nil {
			what = "command or folder"
		}
		fmt.Fprintf(stderr, "%s: there is no %s %q\n\n%s", p.Name, what, name, p.Usage)
		return 2
	}
	out := &checked{to: stdout}
	c := &Command{FlagSet: flag.NewFlagSet(name, flag.ContinueOnError), Stdout: out, Stderr: stderr, program: p, action: a}
	c.SetOutput(stderr)
	c.FlagSet.Usage = func() {} // Take says what is needed
	err := a.Do(ctx, c, args)
	if err == nil {
		err = out.err
	}
	switch {
	case err == nil || errors.Is(err, flag.ErrHelp):
		return 0
	case errors.Is(err, errUsage):
		return 2
	case errors.Is(err, context.Canceled):
		err = errors.New("stopped before it was done")
	}
	// There may be several errors, and those of the libraries name them too.
	for line := range strings.Lines(library.ReplaceAllString(err.Error(), "$1") + "\n") {
		fmt.Fprintf(stderr, "%s: %s", p.Name, line)
	}
	return 1
}

// library is what the errors of the libraries begin with.
var library = regexp.MustCompile(`(?m)(^|: )(?:(?:goardex|goarbell): )+`)

// checked remembers the first error of writing. With a full disk, half of an answer must not look
// like all of it.
type checked struct {
	to  io.Writer
	err error
}

func (o *checked) Write(p []byte) (int, error) {
	n, err := o.to.Write(p)
	if o.err == nil {
		o.err = err
	}
	return n, err
}

// Command is one run of an action, with its flags.
type Command struct {
	*flag.FlagSet
	Stdout, Stderr io.Writer

	program *Program
	action  Action
}

var errUsage = errors.New("wrong arguments") // already explained to the user

// Take reads the flags, and returns the arguments that are not flags, of which
// there must be from least to most. Flags can come before or after them, and "--"
// ends the flags.
func (c *Command) Take(args []string, least, most int) ([]string, error) {
	var rest []string
	for len(args) > 0 {
		if err := c.Parse(args); errors.Is(err, flag.ErrHelp) {
			c.describe(c.Stdout)
			return nil, err
		} else if err != nil {
			return nil, c.Misused()
		}
		parsed := len(args) - c.NArg()
		if parsed > 0 && args[parsed-1] == "--" {
			rest = append(rest, c.Args()...)
			break
		}
		if args = c.Args(); len(args) > 0 {
			rest, args = append(rest, args[0]), args[1:]
		}
	}
	if len(rest) < least || len(rest) > most {
		return nil, c.Misused()
	}
	return rest, nil
}

// Given says whether the user gave a flag.
func (c *Command) Given(name string) bool {
	given := false
	c.Visit(func(f *flag.Flag) { given = given || f.Name == name })
	return given
}

// Refuse says what is wrong with an argument. An action returns what it returns.
func (c *Command) Refuse(format string, args ...any) error {
	fmt.Fprintf(c.Stderr, "%s: %s\n", c.program.Name, fmt.Sprintf(format, args...))
	return c.Misused()
}

// Misused reminds the user of the arguments. An action returns what it returns.
func (c *Command) Misused() error {
	fmt.Fprintf(c.Stderr, "usage: %[1]s %[2]s %[3]s\n\"%[1]s help %[2]s\" says more.\n", c.program.Name, c.Name(), c.action.Usage)
	return errUsage
}

// describe prints all there is to know about an action.
func (c *Command) describe(w io.Writer) {
	fmt.Fprintf(w, "usage: %s %s %s\n\n%s", c.program.Name, c.Name(), c.action.Usage, c.action.Help)
	c.VisitAll(func(f *flag.Flag) {
		kind, what := flag.UnquoteUsage(f)
		fmt.Fprintf(w, "\n  -%s %s\n\t%s", f.Name, kind, what)
		if f.DefValue != "" && f.DefValue != "false" {
			fmt.Fprintf(w, " (%s unless you say)", f.DefValue)
		}
	})
	fmt.Fprintln(w)
}

// Version is the action that says which version of the program this is.
var Version = Action{Do: version, Help: "Says which version this is, and which Go made it.\n"}

func version(_ context.Context, c *Command, args []string) error {
	if _, err := c.Take(args, 0, 0); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s %s, made with %s\n", c.program.Name, programVersion(), runtime.Version())
	return nil
}

func programVersion() string {
	made, _ := debug.ReadBuildInfo() // always there in a program that go build made
	return made.Main.Version
}
