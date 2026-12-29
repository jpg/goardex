// SPDX-License-Identifier: Apache-2.0

// Command goardex searches a folder of pages in the browser. It also builds a
// search index, searches it, and answers searches over HTTP.
package main

import (
	"os"

	"github.com/jpg/goardex/cmd/internal/command"
)

const usage = `goardex searches a folder of web pages or Markdown, as you type.

	goardex public/                             search it in your browser

For a live site, make an index and answer searches from it:

	goardex build -o site.goardex public/       make an index
	goardex serve site.goardex                  answer searches over HTTP
	goardex search site.goardex some words      search in the terminal
	goardex check site.goardex                  see whether a file is undamaged
	goardex info site.goardex                   list what is in a file
	goardex version                             say which goardex this is
	goardex help build                          say more about a command
`

var program = command.Program{
	Name:  "goardex",
	Usage: usage,
	Actions: map[string]command.Action{
		"open":    {Do: open, Usage: "folder", Help: openHelp},
		"build":   {Do: build, Usage: "-o site.goardex folder|pages.json ...", Help: buildHelp},
		"serve":   {Do: serve, Usage: "site.goardex", Help: serveHelp},
		"search":  {Do: search, Usage: "site.goardex [some words]", Help: searchHelp},
		"check":   {Do: check, Usage: "site.goardex ...", Help: checkHelp},
		"info":    {Do: info, Usage: "site.goardex", Help: infoHelp},
		"version": command.Version,
	},
	Short: func(name string) string {
		if info, err := os.Stat(name); err == nil && info.IsDir() {
			return "open"
		}
		return ""
	},
}

func main() { program.Main() }
