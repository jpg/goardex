# Contributing

Please open an issue before a large change, so that nobody writes code in vain. There is no
agreement to sign: by sending a change you agree to license it under the
[Apache License 2.0](LICENSE).

A change needs these:

- **Tests.** Results are checked against a slow and obvious scan of the same documents, for random
  searches. A bug fix comes with a test that fails without it. Every statement has to be run by
  some test, on ARM, on x86-64 or with the plain Go code. Only code for other systems, such as
  Windows, and what Snowball's compiler writes are not counted.
- **The plain Go version too.** Each assembly routine has one that gives the same answers.
  `go test -tags goardex_portable ./...` runs it.
- **Checks kept.** A speedup must not drop a check on a file.
- **Timings, if it is about speed.** Give before and after from the same machine, for the median
  and for the slowest 5%. [BENCHMARKS.md](BENCHMARKS.md) says what else counts.
- **No dependencies**, besides Goaring. Tests that need other libraries go in a folder with its own
  module, such as `internal/compare`.
- **The documents.** A change to the file goes into [FORMAT.md](FORMAT.md), and one to what
  Goardex does into [SPEC.md](SPEC.md) and [CHANGELOG.md](CHANGELOG.md).

Run `gofmt`, `go vet ./...` and `go test ./...` before you send it.

## Layout

| Files | What they hold |
| --- | --- |
| `field.go`, `point.go`, `query.go`, `index.go`, `column.go`, `tally.go`, `explain.go`, `signal.go` | The public API |
| `builder.go`, `lists.go`, `write.go`, `merge.go` | Making a file |
| `format.go`, `number.go`, `segments.go`, `verify.go` | Reading and checking one, or several as one |
| `search.go`, `match.go`, `score.go`, `skip.go`, `peaks.go` | Searching: what matches, what it scores and what can be passed over |
| `words.go`, `looks.go`, `places.go`, `parts.go` | Words, the documents with them, and where they stand |
| `vector.go`, `dot*` | Vectors, in Go and in assembly |
| `rank`, `highlight`, `syntax`, `live`, `goarbell` | The other packages, each with its own documentation |
| `analysis` | One package for each analyser. `analysis/internal/snowball/generate.sh` writes the code that takes off the endings of 30 of them. |
| `cmd` | The two commands, with the search page and the client for Hugo |
| `internal/compat`, `internal/compare` | Checks and timings against the legacy library, in modules of their own |
| `internal/compare/race` | The race against Tantivy, Lucene and legacy |

## Testing

```sh
go test ./...                              # against a slow scan of the same documents
go test -race -short ./...
go test -tags goardex_portable ./...       # without assembly
GOARCH=386 go test ./...                   # as a program with 32 bits, on x86-64
go test -list Fuzz ./...                   # the fuzz tests; run one with go test -fuzz
SNOWBALL_DATA="$PWD/snowball-data" go test -run TestLists ./analysis/internal/snowball # its comment says where from
(cd internal/compat && go test ./...)      # words, against the legacy analysers
(cd internal/compare && go test .)         # searches, against the legacy library
HUGO=$(which hugo) go test -v -run TestHugo ./cmd/goardex
```

No one machine can run every statement, so the `test` workflow adds up what ran on ARM and x86-64,
and with the plain Go code, and fails if a statement ran in none. It also runs the oldest Go that
Goardex allows, a 32-bit processor and one with the other byte order, the lists of words, Windows,
the race detector, the fuzz tests and three browsers.
