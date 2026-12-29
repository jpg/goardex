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

	goardex check site.goardex && scp site.goardex server:/srv/
`

const infoHelp = `Lists the fields of an index, with how many documents have each and how many
bytes it takes.

	goardex info site.goardex
`

// check reads whole files, and fails if any is damaged.
func check(_ context.Context, c *command.Command, args []string) error {
	args, err := c.Take(args, 1, math.MaxInt)
	if err != nil {
		return err
	}
	var failed []error
	for _, path := range args {
		ix, _, err := readIndex(path)
		if err == nil {
			if err = ix.Verify(); err != nil {
				err = fmt.Errorf("%s: %w", path, err)
			}
		}
		if err != nil {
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
	ix, data, err := readIndex(args[0])
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "%s, %s, index %s\n\n", command.Count(ix.Len(), "document", "documents"), command.BytesText(len(data)), buildOf(data))
	t := tabwriter.NewWriter(c.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(t, "documents\tbytes\t  field")
	for _, f := range ix.Fields() {
		kind := f.Type
		if f.Analyzer != "" {
			kind += ", " + f.Analyzer
		}
		if f.Dims > 0 {
			kind += fmt.Sprintf(", %d numbers", f.Dims)
		}
		fmt.Fprintf(t, "%s\t%s\t  %s (%s)\n", command.Number(f.Docs), command.Number(int(f.Size)), f.Name, kind)
	}
	return t.Flush()
}
