// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"text/tabwriter"

	"github.com/jpg/goardex/cmd/internal/command"
)

const checkHelp = `Reads whole index files, and says whether they are complete and undamaged. If
one is not, the exit code is 1, so a script can stop:

	goarbell check wishes.goarbell && scp wishes.goarbell server:/srv/
`

const infoHelp = `Lists the fields of an index, with how many wishes ask about each and how many
bytes that takes.

	goarbell info wishes.goarbell
`

// check reads whole files, and fails if any is damaged.
func check(_ context.Context, c *command.Command, args []string) error {
	args, err := c.Take(args, 1, math.MaxInt)
	if err != nil {
		return err
	}
	var failed []error
	for _, path := range args {
		if _, _, err := readIndex(path); err != nil { // which checks everything
			failed = append(failed, err)
			continue
		}
		fmt.Fprintf(c.Stdout, "%s: complete and undamaged\n", path)
	}
	return errors.Join(failed...)
}

// info lists the fields of an index and what each takes.
func info(_ context.Context, c *command.Command, args []string) error {
	args, err := c.Take(args, 1, 1)
	if err != nil {
		return err
	}
	ix, size, err := readIndex(args[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s, %s\n\n", wishesText(ix.Len()), command.BytesText(size))
	t := tabwriter.NewWriter(c.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(t, "wishes\tbytes\t  field")
	for _, f := range ix.Fields() {
		kind := f.Type
		if f.Analyzer != "" {
			kind += ", " + f.Analyzer
		}
		fmt.Fprintf(t, "%s\t%s\t  %s (%s)\n", command.Number(f.Wishes), command.Number(int(f.Size)), f.Name, kind)
	}
	return t.Flush()
}
