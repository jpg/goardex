// SPDX-License-Identifier: Apache-2.0

// Command goengines runs the Go programs of the race:
//
//	goengines NAME build WISHES INDEX
//	goengines NAME serve INDEX ITEMS
//
// serve opens the index and then reads lines from standard input. For "all" it answers
// every item, for "one" the first, and for "memory" it says how many bytes it holds. An
// answer is a line for each item, with the nanoseconds, the number of wishes and a
// checksum of their numbers, and then END. The checksum is not timed.
package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"iter"
	"log"
	"os"
	"runtime"
	"time"

	"github.com/jpg/goardex/goarbell/internal/compare/race/data"
)

// program is one of the race's. open returns a function that finds the wishes that an
// item meets. They are in ascending order, and are gone after the next call.
type program struct {
	build func(wishes, index string) error
	open  func(index string) (func(data.Item) (iter.Seq[uint32], error), error)
}

var programs = map[string]program{
	"goarbell":   {buildGoarbell, openGoarbell},
	"be_indexer": {buildBE, openBE},
	"plain":      {buildPlain, openPlain},
}

func main() {
	log.SetFlags(0)
	p := programs[os.Args[1]]
	if os.Args[2] == "build" {
		start := time.Now()
		check(p.build(os.Args[3], os.Args[4]))
		fmt.Printf("%.2f s\n", time.Since(start).Seconds())
		return
	}

	var items []data.Item
	check(data.Each(os.Args[4], func(_ int, v data.Item) error {
		items = append(items, v)
		return nil
	}))
	start := time.Now()
	match, err := p.open(os.Args[3])
	check(err)
	opened := time.Since(start)

	out := bufio.NewWriter(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		ask := items
		switch in.Text() {
		case "opened":
			fmt.Fprintln(out, opened.Nanoseconds())
			ask = nil
		case "memory":
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			fmt.Fprintln(out, m.HeapAlloc)
			ask = nil
		case "one":
			ask = items[:1]
		}
		for _, item := range ask {
			start := time.Now()
			found, err := match(item)
			took := time.Since(start)
			check(err)
			n, sum := 0, uint32(0)
			for wish := range found {
				n++
				sum = crc32.Update(sum, crc32.IEEETable, binary.LittleEndian.AppendUint32(nil, wish))
			}
			fmt.Fprintf(out, "%d\t%d\t%08x\n", took.Nanoseconds(), n, sum)
		}
		fmt.Fprintln(out, "END")
		check(out.Flush())
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
