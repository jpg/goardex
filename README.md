<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/goardex-logo-dark.svg">
    <img src="brand/goardex-logo-light.svg" alt="Goardex" height="96">
  </picture>
</h1>

[![Go Reference](https://pkg.go.dev/badge/github.com/jpg/goardex.svg)](https://pkg.go.dev/github.com/jpg/goardex)
[![Tests](https://github.com/jpg/goardex/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/jpg/goardex/actions/workflows/test.yml)

**A search engine in one file, for Go.** Build it into your own program, or run it as a server with
one command. In 11 kinds of search over 1.56 million Wikipedia articles, the typical search is
faster than with Lucene or Tantivy in every one. [See the speeds](#speed).

Say what can be searched, add your documents, and write a file. Then search it:

```go
var (
	name  = goardex.Text("name", english.Analyzer)
	brand = goardex.Keyword("brand")
	year  = goardex.Int64("year")
)

b, _ := goardex.NewBuilder(name, brand, year) // this example leaves out the errors
b.Add(name.Value("Diving watch in steel"), brand.Value("Rolex"), year.Value(1969))
b.Add(name.Value("Gold watch for divers"), brand.Value("Omega"), year.Value(1957))
b.Add(name.Value("Racing chronograph"), brand.Value("Heuer"), year.Value(1963))

var file bytes.Buffer
b.WriteTo(&file)

ix, _ := goardex.Open(file.Bytes())
found, _ := ix.Search(context.Background(), goardex.Request{
	Query:  name.Match("watches"), // finds "watch" too
	Filter: year.From(1960),
	Limit:  10,
})
brands, _ := brand.Column(ix) // what each document has
for _, hit := range found.Hits {
	fmt.Println(brands.At(hit.Doc)) // Rolex true: it has a brand, and this is it
}
```

[The same as a whole program](https://pkg.go.dev/github.com/jpg/goardex#example-package) has the
imports, and looks at the errors.

```sh
go get github.com/jpg/goardex
```

It needs Go 1.25 or later. Its only dependency is [Goaring](https://github.com/jpg/goaring), which
has none.

[Tutorial](https://goaring.com/goardex/tutorial/) ·
[How-to guides](https://goaring.com/goardex/how-to/) ·
[Reference](https://pkg.go.dev/github.com/jpg/goardex) ·
[Playground](https://goaring.com/goardex/playground/)

**On this page:** [Why Goardex](#why-goardex) · [What it can do](#what-it-can-do) ·
[Speed](#speed) · [Without writing Go](#without-writing-go) · [In a Go program](#in-a-go-program) ·
[Search in reverse](#search-in-reverse) ·
[Moving from the legacy Go library](#moving-from-the-legacy-go-library) ·
[In other programs](#in-other-programs) · [When not to use it](#when-not-to-use-it) · [Documentation](#documentation)

## Why Goardex

- **An index is one file.** Copy it, put it in a container image or embed it in your program.
  There is no server to run, unless you want one.
- **The compiler checks your searches.** A field is a typed value, so looking for a word in a field
  of numbers is an error before anything runs.
- **You decide the ranking, and can see why.** Add up text, age, distance, likeness and your own
  numbers, each with a weight. `Explain` shows what every part gave.
- **Totals are exact**, and so are the counts beside each filter.
- **It stays right when documents change.** A folder with changes gives the same results, scores
  and order as an index built anew, and a commit survives a power cut. Only the similarity of
  vectors can differ, by about a millionth.
- **Damaged files are safe to open.** They give an error, and never crash your program. `Open` and
  every search check what they read, and `Verify` or `goardex check` finds any byte that changed.
  The [file format](FORMAT.md) is written down, and the same input gives the same bytes.

It runs in production at [Cerulean](https://ceruleanjobs.com), the job board for luxury
professionals, for its search and its job alerts.

## What it can do

| | |
| --- | --- |
| Fields | Text, text in several languages, keywords, whole numbers, decimals, times, true or false, vectors, places, stored bytes |
| Words | Any, all, or at least some of them; [phrases](https://goaring.com/goardex/how-to/phrases), with room for other words among theirs; the beginning of a word; any part of a word; [typing errors](https://goaring.com/goardex/how-to/typing-errors) |
| Languages | 35, with their endings, from Arabic to Yiddish. The standard analyser is for most others, but not for Thai, Lao, Khmer and Burmese, which have no spaces between words. You can write your own. A search can look [in French first, and in English otherwise](https://goaring.com/goardex/how-to/languages). |
| Filters | Values, ranges, distances and boxes, any query, and sets of your own, with and, or and not |
| Ranking | BM25, [decay with age](https://goaring.com/goardex/how-to/recency) or distance, similar vectors, shared values, weights, [your own function](https://goaring.com/goardex/how-to/custom-ranking) |
| Results | Sort by score, keyword, number, time, distance or key; exact totals, [counts for filters](https://goaring.com/goardex/how-to/facets), [extracts with the words marked](https://goaring.com/goardex/how-to/highlight) |
| Similar documents | The [nearest vectors](https://goaring.com/goardex/how-to/vector-search), compared exactly |
| Changes | [Add, replace and delete](https://goaring.com/goardex/how-to/change), while others search |
| The search box | [A syntax](SYNTAX.md) for what people type, such as `"diving watch" -quartz brand:Rolex` |

## Speed

The middle one of 400 searches, in milliseconds, with version 1.0 on one core of an Intel Xeon
8488C. Lower is better.

| | Goardex | Tantivy | Lucene |
| --- | --: | --: | --: |
| Best 10, any word | **0.44** | 0.80 | 0.64 |
| Best 10, any word, with the total | **0.49** | 4.16 | 9.06 |
| Best 10, every word, with the total | **0.27** | 0.34 | 0.48 |
| With a broad filter | **0.83** | 18.4 | 31.9 |
| With a narrow filter | **0.64** | 2.45 | 0.92 |
| Last 90 days only | **1.56** | 12.4 | 15.5 |
| Newer ranks higher | **1.14** | 12.0 | 43.8 |
| Newest first | **0.84** | 10.9 | 9.21 |
| Count matches | **0.11** | 1.47 | 0.72 |
| List every match | **0.45** | 2.34 | 3.10 |
| List with a filter | **0.11** | 1.54 | 0.58 |

It is not ahead everywhere:

- **Slow searches.** Among the slowest 5%, Goardex leads in 10 of the 11 tests, and is level with
  Lucene in the best 10 for any word.
- **Size and memory.** Tantivy and Lucene make smaller files, and needed less memory while they
  searched when that was last measured. Tantivy also opens an index faster, and builds one in less
  memory.

The legacy Go library, [Bleve](https://github.com/blevesearch/bleve), was in an earlier round of the
same tests, before version 1.0. The typical search with Goardex was at least 6 times as fast in each
of them.

[BENCHMARKS.md](BENCHMARKS.md) has every figure, with the versions, the machine and the rules. The
[programs that timed them](internal/compare/race) are here too, so you can check.

## Without writing Go

The `goardex` command searches a folder of web pages or Markdown, such as the `public` folder of a
Hugo site. It opens a search box that answers as you type, and forgives typing errors:

```sh
go install github.com/jpg/goardex/cmd/goardex@latest

goardex public/
```

For a live site, make an index and answer searches from it:

```sh
goardex build -o site.goardex public/
goardex serve site.goardex
curl 'http://localhost:8080/api/search?query=diving+watch'
```

Tags and other taxonomies of a Hugo site become filters. `build` also reads JSON, for pages from
anywhere else:

```json
[{"url": "/diver/", "title": "A diver from 1969", "content": "The text of the page.", "facets": {"brand": ["Rolex"]}}]
```

`goardex search` answers in the terminal, `goardex check` finds damage in a file, and
`goardex info` lists what is in it. A search box made for the search that Hugo 0.173 has built in
can [use Goardex instead](https://goaring.com/goardex/hugo/).
[SPEC.md](SPEC.md#the-goardex-command) has the details.

## In a Go program

**Rank** by more than words. Here `listed` is a field of times. A watch listed today gains most, and
one from a week ago half of that:

```go
goardex.Request{
	Query: name.Match("diving watch"),
	Rank: rank.Sum(
		rank.TextOverBest(0).Weight(0.7),
		rank.Gauss(listed, time.Now(), 7*24*time.Hour).Weight(0.3),
	),
	Limit: 10,
}
```

**Count** what each filter would give, beside the results:

```go
goardex.Request{
	Query:  name.Match("watch"),
	Refine: []goardex.Filter{brand.In("Rolex")},                // what somebody has chosen
	Tally:  []goardex.Tally{brand.Tally(20), city.Tally(20)}, // the brands still show the others
	Limit:  10,
}
```

**Change** an index in a folder. Readers keep what they opened:

```go
id := goardex.Key("id") // every document has its own

w, _ := live.Open("index", id, name, brand) // this example leaves out the errors too
w.Set(id.Value("6541"), name.Value("Milgauss"), brand.Value("Rolex")) // add, or replace
w.Remove("6542")
w.Commit() // safe on disk when it returns
w.Close()  // nobody else can change the folder until then

ix, _ := live.Read("index") // in any program
```

There are [more examples](https://pkg.go.dev/github.com/jpg/goardex#pkg-examples) in the reference,
for phrases, places, typing errors and similar documents. All of them run as tests.

## Search in reverse

[Goarbell](goarbell/SPEC.md) is a package in this repository that keeps what many people want, and
finds everyone who wants a new item. It is for alerts, by email or at once. It takes the same fields
as a search, and [nearly all of its filters](goarbell/SPEC.md#wishes). There is a command for it too:

```sh
go install github.com/jpg/goardex/cmd/goarbell@latest

goarbell build -o wishes.goarbell wishes.json
goarbell match wishes.goarbell new.json
```

`new.json` has pages, as [above](#without-writing-go), and
[the spec](goarbell/SPEC.md#the-goarbell-command) shows what goes into `wishes.json`.

[What it is for](https://goaring.com/goarbell/) · [How fast it is](https://goaring.com/goarbell/speed/) ·
[Reference](https://pkg.go.dev/github.com/jpg/goardex/goarbell)

## Moving from the legacy Go library

The files are different, so build the index again from your documents. The calls map like this:

| blevesearch/bleve | Goardex |
| --- | --- |
| `NewIndexMapping`, with a mapping for each field | Fields as Go values, such as `goardex.Text("name", english.Analyzer)` |
| `bleve.New(path, mapping)`, `bleve.Open(path)` | `live.Open(path, fields...)` |
| `bleve.NewBuilder` | `goardex.NewBuilder(fields...)` |
| `index.Index(id, doc)`, `index.Delete(id)` | `w.Set(values...)`, `w.Remove(id)`, then `w.Commit()` |
| `index.Batch(batch)` | Several of those before one `w.Commit()` |
| `NewMatchQuery` | `name.Match`, or `name.MatchAll` for every word |
| `NewMatchPhraseQuery` | `name.Phrase`, with a field that is `WithPositions` |
| `NewPrefixQuery` | `name.MatchPrefix`, or `brand.Prefix` for keywords |
| `NewFuzzyQuery` | `name.Match(text).Fuzzy(1)` |
| `NewWildcardQuery("*part*")` | `name.MatchInside("part")` |
| `NewTermQuery` on a keyword | `brand.In("Rolex")` |
| `NewNumericRangeQuery`, `NewDateRangeQuery` | `year.Range`, `year.From`, `year.Before` |
| `NewGeoDistanceQuery`, `NewGeoBoundingBoxQuery` | `at.Within`, `at.Box` |
| `NewConjunctionQuery`, `NewDisjunctionQuery` | `goardex.All`, `goardex.Any`; for filters `goardex.And`, `goardex.Or` |
| `NewQueryStringQuery` | Package [`syntax`](SYNTAX.md) |
| `SetBoost` | `Weight` |
| `Size`, `From`, `SortBy` | `Limit`, `Offset`, `Sort`. To sort by a text, add it as a keyword too. |
| `AddFacet` | `Tally`, and `Refine` for what is chosen |
| `NewHighlight` | Package `highlight`, with the text from you |
| `Fields` | A `Stored` field, or the `Column` of any but text |

Three things work differently:

- **Filters don't score.** In the legacy library an exact keyword adds to the score. Here you say so, with
  `brand.In("Rolex").Score(2)`.
- **The order of results changes a little**, so look at some real searches before you switch.
- **Text comes from you when you show an extract.** The index keeps words, and not the text, unless
  you put it in a `Stored` field.

## In other programs

We put Goardex into three programs that can search with the legacy Go library. These are our own
unofficial forks, which the projects have not reviewed, so each is a change to read or try:

- [Opengist](https://github.com/jpg/opengist/tree/goardex), to search the code of its gists
- [Gitea](https://github.com/jpg/gitea/tree/goardex), as one more way to search its issues
- [OpenList](https://github.com/jpg/OpenList/tree/goardex), to search its file names

[What got faster, and what got slower](https://goaring.com/forks/#goardex)

## When not to use it

- **The index has to be spread over several machines.** Goardex searches one index in one process.
  Elasticsearch and others are made for that.
- **You save one document at a time, many times a second.** Each commit is made safe on disk.
  Commit several changes together, or use a database.
- **You need** regular expressions, synonyms, shapes on a map, nested documents, or an approximate
  index for millions of vectors. The legacy library has all of these.

## Documentation

| | |
| --- | --- |
| [Tutorial](https://goaring.com/goardex/tutorial/) | A search for watches, from the first line to a web page |
| [How-to guides](https://goaring.com/goardex/how-to/) | One task each, with code that runs |
| [How it works](https://goaring.com/goardex/learn/) | Words, scores, and what Goardex skips |
| [Reference](https://pkg.go.dev/github.com/jpg/goardex) | Every type and function |
| [SPEC.md](SPEC.md) | What Goardex does, edge cases included, and the command and its answers |
| [SYNTAX.md](SYNTAX.md) | What people can type into a search box |
| [FORMAT.md](FORMAT.md) | Where each byte of the file goes |
| [BENCHMARKS.md](BENCHMARKS.md) | Every speed, and how it was measured |

## Versions

Goardex follows [semantic versioning](https://semver.org), and [CHANGELOG.md](CHANGELOG.md) says
what changed. Every version from 1.0 on reads the files that 1.0 writes, and finds the same
documents in them.

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) says what a change needs, how the code is laid out and how to
test it. Questions and bugs are welcome as [issues](https://github.com/jpg/goardex/issues). Please
report a security problem in private, as [SECURITY.md](SECURITY.md) says.

## Thanks

[Bleve](https://github.com/blevesearch/bleve) brought full-text search to Go, and the analysers here
for French, German, Spanish, Italian and plain words began as ports of it. The stemmers come from
[Snowball](https://snowballstem.org) and [Apache Lucene](https://lucene.apache.org).
[NOTICE](NOTICE) has the details.

Apache 2.0. See [LICENSE](LICENSE).
