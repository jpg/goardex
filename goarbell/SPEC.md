# Goarbell spec

Goarbell is search in reverse. It keeps what many people want, and finds everyone who wants a new item. It is a package of Goardex, `github.com/jpg/goardex/goarbell`, with a small [command](#the-goarbell-command) for people who don't write Go.

Goardex keeps items and finds those that somebody asks for. Goarbell keeps what is asked for, with the same fields, values and filters, so an item reaches the people whose search would find it.

| | Goardex | Goarbell |
| --- | --- | --- |
| Keeps | Items | Wishes |
| Is asked with | A search | An item |
| Makes an index | `goardex.NewBuilder`, `Add`, `WriteTo` | `goarbell.NewBuilder`, `Set`, `WriteTo` |
| Uses one | `goardex.Open`, then a `Searcher` | `goarbell.Open`, then `Match` |
| Says why | `Explain` | `Explain` |
| Ranks | Yes | No |
| Command | `goardex build`, `search`, `serve`, `check`, `info` | `goarbell build`, `match`, `serve`, `check`, `info` |

The two have files of their own, and neither can read the other's. A program that only searches does not get the code of Goarbell.

## Wishes

A wish is a [filter](../SPEC.md#queries-and-filters) with a key, such as the ID of a person. A person with several wishes needs a key for each.

| Wish | Admits an item with |
| --- | --- |
| `city.In("Geneva", "Paris")` | one of the values |
| `title.Match("watch clock").Filter()` | one of the words |
| `title.MatchAll("diving watch").Filter()` | every word |
| `title.Phrase("diving watch").Filter()` | these words, side by side. `Near` allows others among them. |
| `year.From(1960)`, `After`, `Before`, `UpTo`, `Range` | a value in the range |
| `shop.Within(50_000, geneva)`, `Box` | a place in the circle or box |
| `boxed.Is(true)` | that value |
| `price.Has()` | any value |
| `And(…)`, `Or(…)`, `Not(…)` | all, one or none of them |

Every filter and query of Goardex can be a wish, except those that name documents, ask how a keyword begins, look inside words, forgive typing errors or have an unfinished word. `Set` refuses these. A query's score is ignored.

- **Something the item does not say.** A filter on a field needs a value there, and its `Not` does not. To let an item through that does not say: `Or(pay.From(90_000), Not(pay.Has()))`.
- **No choice made.** `In` of no values admits nothing, as in Goardex. Leave the condition out for somebody who chose nothing. `And()` and the zero `Filter` admit everything.
- **Several values.** An item can have several in one field. `And(skill.In("go"), skill.In("sql"))` needs both.
- **Places within places.** Give the item every level, as in `place.Value("Geneva", "Switzerland")`, and people can choose any.
- **Phrases.** The field needs no `WithPositions`, because the item is in memory. A phrase never goes from one value of a field to the next.
- **Several languages.** A search in French, then English, looks at the French title if there is one, and otherwise at the English.

A wish is stored as conditions that must all hold, each with alternatives. One that would need more than 1,000 conditions is an error. It can be made several wishes.

## Go API

```go
b, err := goarbell.NewBuilder(fields...) // of goardex
err = b.Set(key, filter) // a new wish, or a new version of an old one
found := b.Remove(key)
n, err := b.WriteTo(file)

ix := b.Index()              // or
ix, err := goarbell.Open(data)
who, err := ix.Match(dst, values...) // a *goaring.Bitmap
key, err := ix.Key(wish)
wish, err := ix.Lookup(key)
e, err := ix.Explain(wish, values...)
next := ix.NewBuilder()
```

- **Numbers.** Each wish has a number, and `Match` gives a set of them. A wish keeps its number when it changes. A removed number is not used again, so a program can keep its own data beside the wishes, by number, up to `End`. A new `Builder` starts again from 0.
- **Memory.** The caller of `Match` owns the result, and can pass it again as `dst`. An `Index` from `Open` reads its sets where they lie in `data`, which must not change.
- **Goroutines.** An `Index` never changes, and any number of goroutines can use it at once. A `Builder` is for one goroutine. Keep the live `Index` in an `atomic.Pointer`, and store the next one when it is ready. The library starts no goroutines.
- **Declaring fields.** An index knows the type of each field, and the name and version of its analyser. A field that does not agree is an error, and `Check` looks for that when a program starts. `Match` refuses a value in a field that the index lacks. `Has` says which there are.
- **One list of fields for both.** Wishes cannot ask about keys, vectors and stored fields, so `NewBuilder`, `Check` and `Match` pass over them. The fields and values that a program gives to Goardex can go to Goarbell as they are.
- **Items.** `Match` refuses what `Builder.Add` of Goardex would: a value of more than 65,535 bytes, or an analyser that gives a word without letters or a position that goes back. It leaves out longer words, as Goardex does.
- **Errors.** `ErrFormat`, `ErrVersion`, `ErrDamaged` and `ErrNoWish`. Those about fields are Goardex's own: `ErrField`, `ErrFieldType` and `ErrAnalyzer`.
- **Checks.** `Open` checks everything, checksums included, because matching needs nearly all of the file. So there is no `Verify`.

## Matching

Wishes whose conditions have the same shape are looked at together. A shape is a list of fields, and what is asked of each: one of some values, any value, a range, a phrase, or an area. For each shape there is a set of those who ask, and for each value a set of those who name it. An item's few values pick a few of these sets, and Goaring combines them. The time depends on the number of shapes and values far more than on the number of wishes.

Ranges, phrases and areas come last. They are checked one by one, for the wishes that everything else has left. For a phrase these are few, because every one of its words has to be in the item first.

Tens of thousands of shapes are no problem: each takes memory only for those who ask.

## The goarbell command

| Command | What it does |
| --- | --- |
| `goarbell build -o wishes.goarbell wishes.json` | Makes an index from JSON files |
| `goarbell match wishes.goarbell new.json` | Lists who wants each page, the first 10 unless `-limit` says. `-explain` shows what each wish asks for, and `-key` looks at one wish only. `-json` prints what `serve` would answer, with everyone unless there is a `-limit`. |
| `goarbell serve wishes.goarbell` | Answers the same over HTTP |
| `goarbell check wishes.goarbell` | Reads everything. The exit code is 1 if a file is damaged. |
| `goarbell info wishes.goarbell` | Lists the fields, how many wishes ask about them, and their sizes |
| `goarbell help`, `goarbell version` | |

The exit code is 0 if all went well, 1 if something failed and 2 for wrong arguments. `check` and `info` read any index. `serve` and `match` read only those that `build` made.

**The wishes** are a list. Only `key` is required, and one thing to ask for. An unknown name is an error, so that a misspelt one doesn't tell people of what they do not want.

```json
[
  {
    "key": "ann",
    "query": "diving watch",
    "language": "en",
    "filter": ["brand:Rolex", "brand:Omega", "tags:steel"],
    "without": ["tags:replica"],
    "ranges": {"year": {"from": 1960, "to": 1969}}
  }
]
```

- `query`, `language` and `filter` mean what they do in `goardex serve`. A page needs every word, in its title, description or content, and one of the values given for each facet. Each language finds the words in its own way, the same 35 languages as there.
- `query` can have [the same syntax](../SYNTAX.md): quotes, a minus, `OR`, `title:diver` and `brand:Rolex`. A name before a colon is a facet if some wish has it in `filter` or `without`, or if `-facets brand,tags` says so. `build` mentions names that may have been meant as facets.
- Three things differ in `query`. Its last word is a whole word, because nobody is still typing it. A word with a star, such as `div*`, is an error. And it forgives no typing errors, because nobody is there to see what it was taken for.
- Without `language`, pages of every language will do. A wish for French gets pages in `fr`, `fr-CH` and `fr-FR`. One for `fr-CH` gets those, and pages that say only `fr`, but not `fr-FR`.
- `without` has values that the page must not have.
- `ranges` needs a number of the page, from the first to the last, both included.
- An empty value, such as `brand:`, is an error. So is a range that ends before it begins, or a query with no words to look for. So is a list without wishes, unless `-allow-empty` says that this is right.

`-languages en,fr` says which languages the pages have. Without it, a wish that names no language needs conditions for each of the 35, and for all others together. For 70,000 such wishes of two words, that is a file of 17 MB instead of 1.6 MB, and 30 seconds to build instead of 2. One can have at most 27 words then. A page in a language that is not listed reaches no wish with a query and without a language.

**The pages** are those that `goardex build` reads, and the same files will do. Only `numbers` are for this command, such as `"numbers": {"year": 1968}`. `null` is as good as no number. Facets and numbers that no wish asks about are ignored, and so are `meta` and `site`. The names of facets and numbers can be in small or large letters, and the values of facets in `filter` and `without` cannot.

**The server** answers `POST /api/match`. The body is one page, of at most 16 MB, and nothing in it is required.

| Parameter | Meaning |
| --- | --- |
| `limit`, `offset` | Which wishes to list. All unless given. |

```json
{"url": "/diver/", "total": 2, "results": [{"id": 0, "key": "ann"}, {"id": 4, "key": "eve"}]}
```

- The results are in the order of the file, not ranked. `id` is the number of the wish in this index, and another index can give it to another wish. So after `offset`, a new index can leave out a wish or list it twice. Ask for all at once if one may come in between.
- A request that makes no sense gets status 400, with `{"error": "…"}`. A page that did not arrive in full gets 408.
- `-port`, `-listen`, `-log` and `-quiet`, `GET /health`, SIGHUP and stopping work as in [`goardex serve`](../SPEC.md#the-goardex-command). The two programs share that code.
- There is no `-allow-origin`. Answers name people, so no web page should read them. Keep the server where only your own programs reach it.
- The log has the address of each page and how many want it, and never says who.

## Performance

With version 1.0.0 on one core of an Apple M1 Max, on 29 December 2026, with made-up people and items. Each person chooses up to three values in each of up to five fields. With numbers, half of them also name a lowest salary. Times are the middle one of three runs.

| | 70,000 people | 1,000,000 people |
| --- | --: | --: |
| 400 items, without numbers | 13 ms | 62 ms |
| 400 items, with numbers | 30 ms | 270 ms |
| Size of the file, without numbers | 1.0 MB | 15 MB |
| Size of the file, with numbers | 1.6 MB | 23 MB |

The rest is with numbers:

| | 70,000 people | 1,000,000 people |
| --- | --: | --: |
| Change one wish, and make the next `Index` | 0.7 ms | 6.5 ms |
| Open the index from a file in memory | 6 ms | 125 ms |
| Make every wish and build the index | 230 ms | 3.8 s |

For 70,000 people without numbers, where half also want one of these:

| Also wanted | 400 items | Size of the file |
| --- | --: | --: |
| Nothing | 13 ms | 1.0 MB |
| A place within 50 km | 33 ms | 1.6 MB |
| Two words in a text of 200 | 42 ms | 1.4 MB |
| The two words as a phrase | 53 ms | 1.9 MB |

Taking the words from the texts is part of the time.

`go test -run '^$' -bench . -cpu 1 ./goarbell` repeats all of this.

## Testing

- Random wishes and items, against a plain check of each wish, and again after changes, saving and opening.
- The same random filters and items in Goardex and Goarbell, which must agree on every pair.
- The same random queries and pages in the two commands, which must agree too.
- Every byte of a file changed, and every length cut. A fuzz test puts any bytes in the sections, with the right checksums.
- The tests run every statement, as [those of Goardex](../SPEC.md#testing) do.
