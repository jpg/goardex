// SPDX-License-Identifier: Apache-2.0

// Command goarbell builds an index of what people want, says who wants each new
// page, and answers the same over HTTP.
package main

import "github.com/jpg/goardex/cmd/internal/command"

const usage = `goarbell keeps what people want, and says who wants each new page.

	goarbell build -o wishes.goarbell wishes.json   make an index of wishes
	goarbell match wishes.goarbell new.json         see who wants the pages in a file
	goarbell serve wishes.goarbell                  answer the same over HTTP
	goarbell check wishes.goarbell                  see whether a file is undamaged
	goarbell info wishes.goarbell                   list what is in a file
	goarbell version                                say which goarbell this is
	goarbell help build                             say more about a command

The pages are those that goardex build reads.
`

var program = command.Program{
	Name:  "goarbell",
	Usage: usage,
	Actions: map[string]command.Action{
		"build":   {Do: build, Usage: "-o wishes.goarbell wishes.json ...", Help: buildHelp},
		"match":   {Do: match, Usage: "wishes.goarbell pages.json ...", Help: matchHelp},
		"serve":   {Do: serve, Usage: "wishes.goarbell", Help: serveHelp},
		"check":   {Do: check, Usage: "wishes.goarbell ...", Help: checkHelp},
		"info":    {Do: info, Usage: "wishes.goarbell", Help: infoHelp},
		"version": command.Version,
	},
}

func main() { program.Main() }
