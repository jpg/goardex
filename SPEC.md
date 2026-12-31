# Goardex spec

What Goardex does, edge cases included. The [README](README.md) shows how to begin, [FORMAT.md](FORMAT.md) says where each byte of a file goes, and [SYNTAX.md](SYNTAX.md) is the guide to what people can type into a search box.

Goardex is a Go library that builds a search index into a file and searches it inside your own program. A small [command](#the-goardex-command) does the same for people who don't write Go. It uses [Goaring](https://github.com/jpg/goaring) for its sets of documents. Where [Bleve](https://github.com/blevesearch/bleve) comes up below, it is version 2.6.1.

## Decisions

- Documents are numbers from 0 to N-1. Once documents can be removed, some numbers are not in use. Bitmaps, scores, columns, vectors and stored bytes all use them.
- Queries score and filters do not. They are different Go types.
- Ranking is built in: text, decay, vector similarity, closeness and boosts are signals that Goardex combines.
- Finding similar documents is as important as finding words. Vector search is exact.
- Text scores use BM25, and only BM25.

## Scope

| In Goardex | |
| --- | --- |
| Fields | Text in one language or several, keywords, numbers, times, booleans, vectors, [points](#points), stored bytes |
| Words | Any, all, none, optional extras, field weights, [phrases](#phrases) with room for other words among theirs, words that are still being typed, parts of words, typing errors |
| Filters | Values, beginnings of keywords, ranges, distances, any query, and your own sets |
| Results | BM25, ranking signals, exact totals, offset and limit, [counts](#counts) by value or range, [extracts](#extracts) with the words marked, explanations of a score |
| Changes | [Add, update, delete](#add-update-and-delete) |
| For people who type | [A search syntax](SYNTAX.md): phrases in quotes, words to leave out, either-or, fields |
| Without Go | The [`goardex` command](#the-goardex-command): build from JSON or a folder, serve, search, check, info |
| Search in reverse | [Goarbell](goarbell/SPEC.md) keeps filters, and finds those that a new item meets |

Not there: shapes, synonyms, averages, approximate vector search, one-byte vectors, wildcards inside a word, and nested documents.

Never in the library: a server, copying between machines, splitting one index across machines, creating embeddings, or guessing a schema from JSON. The command has a server, but a small one that only reads, and its JSON has a fixed form.

## Documents and fields

Document numbers follow the order of adding. They belong to one build and mean nothing in the next. A lasting name is a key field, which must be unique. N is at most 2^32 - 1.

| Type | Holds | Can do |
| --- | --- | --- |
| Key | One string, unique | Look up, filter, break ties |
| Text | Words from an analyser | Match, prefix, fuzzy, phrase |
| Multilingual | A text and its translations, each with its language's analyser | As for text, with an order of languages to fall back on |
| Keyword | Exact strings | Filter, prefix, count, sort, closeness |
| Int64, Float64 | Numbers | Any of, range, sort, decay, boost, count by range |
| Time | Milliseconds since 1970, in UTC | As for numbers |
| Bool | True or false | Filter, boost |
| Vector | A fixed count of float32, from 1 to 65,535 | Similarity, nearest |
| Point | Latitude and longitude, to about a centimetre | Distance, box, nearest first, distance decay |
| Stored | Any bytes | Read by document |

**Several values.** Text, keyword, number and point fields accept several.

- Text: the values form one field for word counts and length. Phrases never cross from one value to the next.
- Keywords and numbers: a repeated value counts once, and the index keeps them in order, smallest first.
- A range matches if any value is inside it.
- Of several points, the nearest counts, for a filter, an order and a decay.
- Sorting, decay and boosts by a keyword or number need one value. The caller picks the smallest or largest, and Goardex refuses the request otherwise.

**Missing values.** A document has a value if at least one was added, even an empty string or text that the analyser reduces to no words. An empty list is the same as no value. Missing values sort last in both directions. Each signal says what a missing value scores.

**Vectors** come back as supplied, with their length beside them. Goardex does not rescale them, because a caller may need the originals. Each field has its own number of dimensions, and its own precision. Some models work in 16-bit numbers, and Goardex then stores 16 bits, if that gives back every number to within float32 rounding (one part in two million). Otherwise it stores all 32. A program can also ask for 16 bits with `Compact`, and accept numbers rounded by up to one part in 256, or more if they are at the limits of float32, as [FORMAT.md](FORMAT.md#vectors) says. A vector with the wrong number of dimensions, NaN or infinity is refused when added.

**Cost.** A field pays only for what it keeps. Word positions are off unless a text field asks for them, with `WithPositions`. So is what makes searches inside words quick, with `WithParts`.

## Analysis

An analyser turns text into words. Each word has its bytes, its start and end in the original, and its position. A removed stopword leaves a gap in the positions. A word of more than 65,535 bytes is left out in the same way, whatever the analyser, so that a picture written as letters does not keep the rest of a document out of the index. A program can write its own, with `analysis.Words` to find the words by the rules of Unicode, as the included analysers for languages do. An analyser must be safe to call from several goroutines and must not change its input.

- An analyser can give one place several words, such as "some" and "something" for "someThing". A phrase needs every word that the analyser finds in it, so such an analyser is also a `Phraser`, and says which words of a phrase to look for. It is still one analyser, with one name and version.
- **For other languages** there is `standard`. It finds words by the rules of Unicode, writes them in small letters, and leaves out very common English ones, such as "the". It takes off neither endings nor accents. It leaves out Thai, Lao, Khmer and Burmese, because those rules cannot find words that have no spaces between them. A text in one of these needs an analyser of your own. `whitespace` splits a text at spaces, and `plain` makes one word of all of it. Neither changes anything else.
- Included: those three, and 35 languages, each its own package: Arabic, Armenian, Basque, Catalan, Czech, Danish, Dutch, English, Esperanto, Estonian, Finnish, French, German, Greek, Hindi, Hungarian, Indonesian, Irish, Italian, Lithuanian, Nepali, Norwegian, Persian, Polish, Portuguese, Romanian, Russian, Serbian, Sesotho, Spanish, Swedish, Tamil, Turkish, Ukrainian and Yiddish.
- **One spelling.** Every analyser for a language takes words that look the same for the same word. An accent can be part of its letter or follow it. The apostrophe can be straight, curly (’) or the letter ʼ. Latin letters and digits can be the wide ones of Japanese and Chinese. What nobody sees, such as a soft hyphen, is left out. So "O’Neill" finds "O'Neill", and "２０２４" finds "2024".
- Where words begin and end, and what the small letter of a capital is, comes from tables of Unicode 17 inside Goardex, not from the version of Go. So a new Go does not change the words of an index.
- Standard, German, Spanish and Italian otherwise give the words that Bleve gives. They are ported from it, with its Apache 2.0 notice, and tested against it. There are three exceptions. Bleve goes by Unicode 8, from 2015, so it leaves out newer letters, such as Georgian capitals, and wide digits. It garbles a word with a capital that takes more bytes than its small letter, such as the Turkish İ. And a Korean tone mark on its own, after a symbol, is a word only to Bleve.
- English takes off endings by the rules of Snowball 3.1, which Hugo uses too. "watches" finds "watch", and "limited" finds "limits". A word gives the same with its accents as without them, and "watchmaker's" the same as "watchmaker". A word with anything but the letters a to z in it, such as "node.js", keeps its ending. Different words can become one, such as "operator" and "operation".
- The languages other than English, French, German, Spanish and Italian take off endings by the rules of Snowball 3.2, in code that Snowball's compiler writes. `TestLists` compares them with Snowball's own lists of words. A word of more than 500 bytes keeps its ending. They leave no word out, because very common words score next to nothing anyway. Accents go after the ending is off, so a word usually gives the same with them as without. It does not where the ending itself has one: Portuguese "informações" becomes "inform", and "informacoes" "informaco". In Danish, Estonian, Finnish, Norwegian and Swedish, letters such as å and ö stay, because they are letters of their own.
- These rules also say what an unfinished word can become. In a sample of each list, at most 4% of the beginnings of three letters or more miss the whole word. It is more where words change at their front too: Dutch, Yiddish, Sesotho, Persian, Indonesian and Arabic, with 7 to 21%.
- Three languages need more than that. In Turkish the small letter of I is ı, so "KIZLAR" finds "kız". Irish cuts off the letter before the hyphen in "t-athair" and "n-éan". Catalan leaves out the pronouns after a verb, as in "dóna-me'l".
- French differs from Bleve in three ways. A word gives the same with its accents as without them. Bleve looks at the accents of an ending before it removes them, and keeps those of words of up to four letters, so there "bijoutiere" does not find "bijoutière", nor "cle" "clé". The cost is that a few different words become one, such as "côte" and "côté". And a word written for both genders, such as "conseiller·ère" or "employé.e.s", gives the same as "conseiller" or "employé", so that either form finds it. Bleve keeps it whole, and only the same spelling finds it. And a word with a digit in it keeps its ending. In Bleve "100mm", "100ms" and "100m" are one word.
- The index records each analyser's name and version. Opening an index never fails because of an analyser. A text search on a field fails, with a clear error, if the program's analyser is not the recorded one. For that reason the included analysers never change the words they give, from 1.0 on. `analysis/testdata/1.0` has what each of them gives, and every version is tested against it. A better one would come beside the old one, under another name.

## Queries and filters

| Filters | Queries |
| --- | --- |
| Keyword is any of, or begins with any of | Match text: any word, all words, or at least n |
| Range, with each end open, inclusive or exclusive | Phrase, with optional distance |
| Has a value | Prefix and fuzzy |
| Key or number is any of, document is any of | Any, all, and all with optional extras |
| And, or, not | Any filter, with a fixed score |
| A bitmap from the caller | Everything, with a fixed score |
| Any query, ignoring its score | |
| Within a distance of a place, or in a box | |

Only text has a score of its own. To favour a keyword, a program gives its filter a fixed score or uses a ranking signal, so every preference is written down. In Bleve an exact keyword match also adds to the score, and more for a rare value. Programs that move from it may rely on that without knowing.

**Several languages.** A multilingual field declares a text once, with its languages. A search gives an order of languages, and looks at each document in the first of them that it has. So a search in French, then English, looks in the French title where there is one, and in the English title otherwise.

- The text of the search is in the first language. Words that this language leaves out are left out of the others too. Otherwise the "de" of "directeur de boutique", which is rare in English and so scores highly, would find "Chef de Partie". If nothing is left, the others look for every word.
- A language that a field lacks is passed over. One search can therefore give the same languages to a field that is translated and to one that is not.
- An empty translation is a missing one.
- In the file, each language is a text field of its own, such as `title.fr`. Its words are counted and scored apart from the other languages'. `N` is still every document, so a word of a language that few documents have scores as a rare one.
- Looking at every language of a document at once is `Any` of the field in each.

**Edge cases**

- No query and no filter matches every document. A filter alone matches what it admits, with a text score of 0.
- `And()` of nothing is everything. `Or()`, `Any()` and `In()` of nothing are nothing. `Not` is relative to the index's live documents.
- Text that yields no words matches nothing.
- `In` for numbers and times reads the value of each document, as a range does, but only once for all the numbers. For 1,000 numbers and a million documents it takes 3 to 9 ms, where an `Or` of 1,000 ranges takes 1.7 s.
- A caller's bitmap belongs to one index. A document number of N or more is an error.
- `Prefix` of a keyword compares bytes, so "gen" is not the beginning of "Geneva". An empty one admits every document with a value. It reads only the values that begin like this.
- `Fuzzy` counts Unicode characters. An added, dropped or changed character is one mistake, and so are two neighbours that changed places. The limit is 1 or 2, and no more than one for every four characters.
- All the words that a word can be score as if they were one word, spelt right or not. There is no limit to how many. So a program does best to use `Fuzzy` only for words that no document has, as the `goardex` command does.
- A mistake in an ending can keep the analyser from taking it off: "settigns" does not become "set". So with an analyser that takes off endings, `Fuzzy` also analyses each word that one mistake in the letters a to z can have turned into this one. It does so for words of 4 to 32 characters.
- `Fuzzy` goes through the words in order. Once the beginning of a word has too many mistakes, it jumps to the next word that can be alike. For 670,209 words of source code, one mistake takes about 1 ms and two take 5 to 8 ms. Reading every word took 26 to 41 ms.
- `MatchPrefix` is for text that someone is still typing. All its words must be there, and the last can be the beginning of a word if the text ends right at it. There is no limit to how many words that finds. They score as if they were one word, which is in every document that has any of them.
- `MatchInside` finds words by any part of them, so "leph" finds "elephant". All the parts must be there. The words with the same part score as if they were one word. Goarbell refuses such a wish.
- `MatchInside` reads every word of the field, unless the field has `WithParts`. Then it reads only the blocks of words that can have the part. The results are the same. A part of one byte, such as "w", always reads every word, and one of two bytes gains less, because so many words have it.
- An analyser that takes off endings, as English and French do, says what an unfinished word can become. The index holds "engag" for "engagement", which does not begin with "engagem". This needs nothing new in the file, so old indexes can be searched this way too.
- If the text typed so far is a word that the analyser leaves out, such as "the" on the way to "theatre", it is left out here too.

## Text scores

Goardex scores text with BM25. For each word in each field:

```text
idf   = ln(1 + (N - df + 0.5) / (df + 0.5))
score = weight * idf * tf * (k1 + 1) / (tf + k1 * (1 - b + b * length / average))
```

`k1` is 1.2 and `b` is 0.75 unless changed, `k1` to a number from 0 to 1e100 and `b` from 0 to 1. `N` is the number of live documents and `df` how many contain the word in that field. `average` is the mean length over documents that have the field. Scores of different words and fields are added. A word repeated in the search counts each time.

Lengths are stored exactly. Statistics cover the whole index, not one segment and not only the documents a filter admits.

## Ranking

Without a ranking, the text score decides the order. With one, Goardex computes a number for each matching document from an expression of signals. It works through columns in blocks, and does not call a function for each document unless the caller supplies one.

| Signal | Value | If missing |
| --- | --- | --- |
| `Text()` | The text score as it is | 0 |
| `TextOverBest(floor)` | The text score divided by the best in this search, or by `floor` if that is larger | 0 |
| `Gauss`, `Exp`, `Linear` | Decay from an origin | 0, or the caller's value |
| `Similar(vector)`, `Like(doc)` | Cosine similarity, from -1 to 1 | 0 |
| `Closest(doc, levels)` | The value of the first level whose fields all equal the given document's | 0 |
| `Lookup` | A value for each value of a field | The caller's default |
| `Func` | Whatever the caller computes | |

**The best text score** is over every document that passes the query and the filter, before offset, limit or ranking. If it is 0, `TextOverBest` is 0. The result reports it.

**Combining.** `Sum` and `Product` work in the order written, in float64. Weights are never rescaled to add up to 1. A signal with weight 0 is skipped, so it cannot turn a result into NaN. An empty sum is 0 and an empty product is 1. A final score of NaN or infinity is an error that names the document.

**Decay.** With `x = max(0, distance - offset)`:

```text
Gauss   exp(ln(decay) * x² / scale²)
Exp     exp(ln(decay) * x / scale)
Linear  max(0, 1 - (1 - decay) * x / scale)
```

- `scale` is above 0 and `decay` is between 0 and 1. The value is `decay` when `x` equals `scale`. The default decay is 0.5, so `Exp` is a half-life.
- `distance` is absolute. With the one-sided option, values after the origin count as distance 0.
- The caller always gives the origin. Goardex never reads the clock.

**Your own function** receives the document number, its text score and the best text score. It runs on the caller's goroutine, so it can use its own data without locks. A recommender with personal weights, several preferred places or percentiles keeps that logic in its own code and still gets matching, totals and the best results from Goardex. Built-in signals are for formulas that many programs share.

**Explain** returns the same expression for one document, with the value of every part. The score is that of the search, to its last digit. It calls each `Func` once.

## Vectors

There are two separate operations.

- **Similarity as a signal** changes the order, never which documents match. A document without a vector stays, with 0.
- **Nearest** finds the closest n documents that pass a filter. It is a search with nothing but that signal, and a filter that leaves out documents without a vector. Otherwise these have 0, and stand before those that are less similar than that.

```go
res, err := s.Search(ctx, goardex.Request{
    Filter: embedding.Has(), // and others, with And
    Rank:   rank.Similar(embedding, vector),
    Limit:  20,
})
```

Both compare every admitted document exactly. A vector of zeros has similarity 0 to everything. A search vector with the wrong dimensions is an error. `Like(doc)` for a document without a vector is an error that the caller can test for, and then choose a fallback. Leaving a document out of its own results is the caller's filter, so the total stays right.

The arithmetic uses vector instructions on arm64 and amd64, and plain Go elsewhere. Their last digits differ, because the additions happen in a different order. Tests allow a difference of 0.000001 in a similarity and no more.

The format has room for an approximate index later, for collections many times larger.

## Places

**By name.** Keyword filters and `Closest` cover cities, regions and countries. The levels are the caller's.

**By coordinates**: see [Points](#points).

## Order, totals and counts

- Results sort by score, or by a list of fields. The score can be in the list too, so that a field orders equal scores: newest first, for example. The last tie-break is the key, ascending, or the document number if there is no key. With a key, the same documents therefore give the same order, whatever the order of adding or the number of segments. To show a long list part by part, use the same `Index` for all of it, because the next can have other documents.
- Totals are exact. They come from the sets, not from scoring.
- A search for the best few by score passes over matches that cannot be among them, and gives the same results as scoring every match, to the last digit. It does so for `Match` and for `Any` of several, by score or with a Rank of text, decays and lookups with no negative values. Every other search scores every match. `NoTotal` is for a caller that needs no total, and saves the counting.
- Counts by keyword value or number range are in [Counts](#counts).

## Go API

Fields are typed values, declared once and shared by the program that builds and the program that searches. Searching a number field for text does not compile. The first examples below are in [example_test.go](example_test.go), whose examples run as tests.

```go
var (
    inEnglish = goardex.Language{Name: "en", Analyzer: english.Analyzer}
    inFrench  = goardex.Language{Name: "fr", Analyzer: french.Analyzer}
)

var (
    slug      = goardex.Key("slug")
    title     = goardex.Multilingual("title", inEnglish, inFrench)
    brand     = goardex.Keyword("brand")
    city      = goardex.Keyword("city")
    region    = goardex.Keyword("region")
    country   = goardex.Keyword("country")
    tier      = goardex.Int64("tier")
    created   = goardex.Time("created")
    embedding = goardex.Vector("embedding", 512)
    card      = goardex.Stored("card")
)
```

**Building**

```go
b, err := goardex.NewBuilder(slug, title, brand, city, region,
    country, tier, created, embedding, card)
// handle err
for _, d := range docs {
    err := b.Add(
        slug.Value(d.Slug),
        title.Value(inEnglish, d.Title),
        title.Value(inFrench, d.TitleFR), // may be empty
        brand.Value(d.Brand),
        created.Value(d.Created),
        embedding.Value(d.Embedding),
        card.Value(d.Card),
        // and the rest
    )
    // handle err
}
_, err = b.WriteTo(file)
```

**Searching**

```go
ix, err := goardex.Open(data)
// handle err
err = ix.Check(slug, title, brand, created, embedding, card)
// handle err: the file does not have these fields, with these types
s := ix.NewSearcher()

recency := rank.Product(
    rank.Gauss(created, now, 7*24*time.Hour),
    rank.Lookup(tier, map[int64]float64{1: 1.25, 2: 1.10}, 1),
)

// With words.
res, err := s.Search(ctx, goardex.Request{
    // In French, and in English where there is no French title.
    Query:  title.Match("directeur de boutique", inFrench, inEnglish),
    Filter: goardex.And(brand.In("acme", "apex"), created.From(cutoff)),
    Rank:   rank.Sum(rank.TextOverBest(0).Weight(0.6), recency.Weight(0.4)),
    Limit:  48,
})

// While someone is typing.
query := title.MatchPrefix("store mana", inEnglish)
n, err := s.Count(ctx, query, goardex.Filter{})
if n == 0 {
    query = query.Fuzzy(2) // perhaps a typing error
}

// Similar documents.
doc, err := ix.Lookup("store-manager-paris")
// handle err: goardex.ErrNoDocument, or a damaged file
res, err = s.Search(ctx, goardex.Request{
    Filter: goardex.Not(goardex.Docs(doc)),
    Rank: rank.Sum(
        rank.Like(embedding, doc).Weight(0.5),
        rank.Closest(doc,
            rank.Level(1.0, country, city),
            rank.Level(0.5, country, region),
            rank.Level(0.2, country),
        ).Weight(0.3),
        recency.Weight(0.2),
    ),
    Limit: 6,
})

cards, err := card.Column(ix) // once, after opening
for _, hit := range res.Hits {
    raw, ok := cards.At(hit.Doc)
    // ...
}
```

**The file may differ from the program.** The compiler cannot see the file, so Goardex checks name, type, dimensions and analyser when a field is used. `Check` does this for many fields at the start. `ix.Has(field)` is for optional ones, so a program can read files from before and after a field was added. Neither looks at `WithPositions` and `WithParts`, so a program can declare those before its files have them. Without positions a phrase then gives `ErrNoPositions`, and without parts a search inside words is slower. `ix.Fields()` says which fields have them.

**Packages**

| Package | Contents |
| --- | --- |
| `goardex` | Fields, builder, index, search. Its only outside dependency is Goaring. |
| `goardex/rank` | Signals. It imports `goardex`; `goardex` never imports it. |
| `goardex/analysis/...` | The analyser interface and one package per language |
| `goardex/highlight` | Extracts |
| `goardex/syntax` | What people type into a search box, to a query. [SYNTAX.md](SYNTAX.md) is its guide. |
| `goardex/live` | Add, update and delete |
| `goardex/goarbell` | [Search in reverse](goarbell/SPEC.md) |
| `goardex/cmd/goardex`, `goardex/cmd/goarbell` | The commands |
| `goardex/internal/expr` | The signal type that `goardex` and `rank` share |

Queries, filters and signals are values. `Weight` returns a changed copy. Errors work with `errors.Is`: wrong format, newer format, damaged file, unknown field, wrong field type, different analyser, no vector. There is no global registry and no logging.

**Listing the fields.** `ix.Fields()` gives each field's name, type, analyser, number of documents and size in the file.

## The Goardex command

`cmd/goardex` is for anyone with pages to search, whatever made them. It is a program around the library, and uses only what every Go program can.

| Command | What it does |
| --- | --- |
| `goardex public/` | Searches a folder of HTML or Markdown in the browser, as you type. `goardex open public/` is the same. |
| `goardex build -o site.goardex public/` | Makes an index from folders, or from JSON files |
| `goardex serve site.goardex` | Answers searches over HTTP |
| `goardex search site.goardex some words` | Searches in the terminal. It shows 10 results unless `-limit` says otherwise. `-explain` shows where scores come from, and `-json` prints what `serve` would answer. |
| `goardex check site.goardex` | Runs `Verify`. The exit code is 1 if a file is damaged. |
| `goardex info site.goardex` | Lists the fields, their documents and their sizes |
| `goardex help`, `goardex version` | |

The exit code is 0 if all went well, 1 if something failed and 2 for wrong arguments, such as a filter without a colon. `check` and `info` read any index. `serve` and `search` read only those that `build` made.

`build` writes a file beside the old index, and puts it in its place only when it is complete. If something goes wrong, or somebody stops it with Ctrl-C, the old index stays as it was. The new one can be read by those who could read the old one.

**A folder** can hold a finished site, from Hugo or anything else that writes HTML, or notes in Markdown.

- Of an HTML page, the text is what is in `main`, or in all of the page if there is none, or no text in it. Menus, footers, scripts, and parts with `hidden` or `aria-hidden="true"` are left out. What `hidden="until-found"` hides is there, as browsers find that too. The command does not read style sheets, so it also finds what those hide. The title is the first `h1` in `main`, then `og:title`, then `title`, then an `h1` before `main`. The language comes from `html lang`, and the description from its `meta` element.
- Of a Markdown page, the title, the description and the language (`lang` or `language`) come from the settings at its top, in YAML or TOML, or the title from the first heading. Code is text as it is written. Drafts are left out.
- A page without a title is called after its file, or after its folder if the file is `index` or `_index`.
- These are not read: hidden files, `node_modules`, `404.html`, pages that only redirect, pages with `<meta name="goardex" content="none">`, pages whose `robots` element says `noindex` (unless all of them do, as on a site that is being tried out), Markdown files that repeat an HTML page, and the later parts of Hugo's lists (`page/2/`).
- A page's address is its path in the folder. `watches/index.html` is `/watches/`.
- Tags, categories and other taxonomies of a Hugo site become facets. Hugo writes a feed for each value, such as `tags/steel/index.xml`, which lists its pages, and `tags/index.xml`, which lists the values. If there is no such list, a value has the title of its page. The pages of the taxonomies themselves are left out, as they only list others.
- Any page can also say its facets, as in `<meta name="goardex:brand" content="Rolex">`. If any page does, the feeds are not used. A Hugo site needs this if it turns its feeds off, limits their length or translates the addresses of its taxonomies, because a feed gives the name in the address (`agences`) and not the one in the front matter (`agencies`). `goardex help open` has the lines for a template.
- A page can carry anything that a search box shows, such as a picture, in `<script type="application/json" id="goardex-meta">{"thumb": "/diver.webp"}</script>`. Results have it as `meta`.
- If a site has Hugo's own search, its settings are used, and there is nothing to add to its templates. See below.
- `goardex build -base /shop` puts `/shop` before every address, for a site that is not at the root of its domain. It leaves alone those that name their site, such as `https://example.com/`.

**Hugo's search settings.** Hugo writes an index for its own search if `hugo.toml` says `[search] enable = true`, in `_search/` or the folder that `path` names. `meta.json` there says what came of the settings, and the command takes this from it:

| Setting | What the command does |
| --- | --- |
| `includes`, `excludes` | Finds the pages that Hugo's search has, and says how many it left out. Those are also files that Hugo only copied, such as HTML in `static/`, and pages without any text. |
| `facets` | Has the same facets, with the same names and values, such as `params.tags`. If Hugo's search has none, they come from the feeds. |
| `fields` | Changes the weights of the title, description and content as much as the site changed Hugo's, and does not search one that is left out, except in answer to `title:diver`. If all three are left out, the weights stay as they are. The other fields are not used, such as `headings`, `keywords` and params. The words of a heading are in the content. |
| `layouts/_build/search-meta.html` | Has what it returns as `meta` |
| `baseURL`, `permalinks` | Puts what the live site has before the addresses, such as `/shop`, unless `-base` says something else. `hierarchy` has the sections of the content, even if the address does not. |

- What a page says itself comes first: `goardex:` lines for the facets that they name, `goardex-meta`, `noindex`, and `none`.
- The titles, descriptions and texts come from the finished pages. Sections of a page (`fragments`) are not found on their own.
- Hugo calls its search experimental, and can change the file. The command knows version 1, which Hugo 0.173 writes. If the file has another version or is damaged, the command says so and reads the pages of that site as if the file were not there.
- If you turn off Hugo's search later, delete `public/` once, or the old settings stay in it.

**The search page** of `goardex public/` is at port 8080, or another that is free, and only this machine can reach it. It shows the part of each page that has the words, and marks them. The facets are there to filter by. Enter opens the first result, once there is an answer to all that was typed. The index is in memory, and nothing is written to the folder. It looks for changes twice a second and reads the folder again, so a page can be searched as soon as it is saved. In a folder with tens of thousands of files it looks less often, to spend at most a tenth of its time on that. If the folder goes away, the old index stays until it is back.

**The JSON** is a list of pages. Only `url` and `title` are required, and an unknown name is an error, so that a misspelt one doesn't leave text out.

```json
[
  {
    "url": "/watches/diver/",
    "title": "A diver from 1969",
    "description": "Shown under the title in the results.",
    "content": "The text of the page, without HTML.",
    "language": "en",
    "facets": {"brand": ["Rolex"], "tags": ["diving", "steel"]},
    "meta": {"thumb": "/diver.webp"}
  }
]
```

- Pages keep their order in the file wherever nothing else decides it.
- Each page is in one language, English unless it says so. The language can have a region, such as `pt-BR`.
- `site` is where the site that a page is in begins, such as `/v1/`. It is only for an index with several, see below.
- `numbers` are for `goarbell`, which reads the same files. This command does not use them.
- The names of facets are in lower case in the index, as in Hugo.

**A search** follows [the syntax](SYNTAX.md): `"diving watch" -quartz brand:Rolex`. The fields are the facets, whose values can be in small letters, and `title`. In a terminal, put the whole search between single quotes, and `--` before it if it begins with a minus: `goardex search site.goardex -- '-quartz "diving watch"'`.

It finds the pages that have every word, in the title, the description or the content. These weigh 5, 0.5 and 1, unless Hugo's settings change that. A word that is in the page's address too adds to its score with a weight of 2, and so do two neighbouring words that a title has as one, with a weight of 5: "stateful set" finds StatefulSet first. Neither changes which pages are found. The last word can be the beginning of one, so that a page can search while someone types: "diving wat" finds a diving watch. Pages with the very word gain from it, but the last word weighs no more than the others. A space after the word ends it. Each language finds the words in its own way, in its own pages.

**Words** go through the analyser of the page's language, or one that only takes off capitals and accents if there is none. The command adds three things to that, which analysers in the library do not do:

- The parts of a name are words, so "yaml" finds `compose.yaml`, and "connections" `max_connections`. A search for the whole name needs every part, and puts pages with the parts side by side first. Numbers and versions such as `3.5` and `v1.2` stay whole.
- Chinese, Japanese, Korean, Thai, Lao, Khmer and Burmese are taken two letters at a time, because most of them have no spaces between words. Typing errors are not forgiven there, as any other letter makes another word.
- A word whose ending goes by its accents is found without them too: "informacoes" finds "informações".

An index says which analysers made it, and the command searches it with those. So one from before a language had an analyser still works, as it did. If this version of the command does not have the analyser, it says that the index must be built again.

**Regions, versions and roles.** Hugo can make several sites from the same content, and a visitor of one wants no results from another.

- A search in `pt` finds pages in `pt-BR` and `pt-PT` too, and one in `pt-BR` only those. If the site has no `pt-BR`, it finds those in `pt`. With `site`, the languages of that site decide.
- Pages say which site they are in with `<meta name="goardex-site" content="{{ site.Home.RelPermalink }}">`. If a site has Hugo's own search index, in `_search/`, it needs no such line. A page that says nothing is in the site closest above it. A search with `site=/v1/` finds only the pages of that site.
- This is to show visitors the right pages, not to keep pages from anybody. Whoever can reach the server can leave out `site` or `language`, and then finds every page in the index. Pages that only some may see need an index and a server of their own, or a program between them and the server that decides for each request.

Phrases need the positions of the words. On three sites of 41 to 2,354 pages, they make the index from 23 to 67% larger. An index from before there were phrases must be built again, and the command says so. One from before addresses were in it can still be searched, without them.

**The server** answers `GET /api/search`.

| Parameter | Meaning |
| --- | --- |
| `query` | What was typed, in [the syntax](SYNTAX.md). Without this parameter the answer lists every page. If it is empty and there is no filter, nothing is found. |
| `limit`, `offset` | Which results. `limit` is 20 unless given, and at most 100. |
| `filter` | A facet and a value, such as `brand:Rolex`. It can be repeated. A page needs one of the values for each facet. The value has to be as the page has it: `brand:rolex` finds Rolex in `query`, and not here. |
| `filters` | The same as JSON, in the form that Hugo's client takes, such as `{"brand": "Rolex", "tags": [["old", "new"], ["steel"]]}`: Rolex, and old or new, and steel |
| `language` | Only the pages in this language, such as `pt` or `pt-BR` |
| `site` | Only the pages of the site that begins at this address, such as `/v1/`. It is an error if no page is in one there. |

What follows the question mark in the address can have at most 4,000 bytes, as it is sent, where "é" is `%C3%A9`, six bytes. Any other parameter is ignored. So `queri=watch`, without a `query`, lists every page.

```json
{
  "total": 1,
  "results": [
    {
      "id": 0,
      "url": "/watches/diver/",
      "hierarchy": ["Watches", "A diver from 1969"],
      "title": "A diver from 1969",
      "snippet": "Shown under the title in the results.",
      "score": 21.76,
      "meta": {"thumb": "/diver.webp"},
      "facets": {"brand": ["Rolex"], "tags": ["diving", "steel"]}
    }
  ],
  "facets": {"brand": {"Rolex": 1}, "tags": {"diving": 1, "steel": 1}},
  "index": "d191916410ebda2ceb3c1ffd6c92e3e7"
}
```

- `hierarchy` has the titles of the pages above this one, by address, and then its own. It leaves out home pages. If the site has Hugo's search, it is as there. `snippet` is the page's description, or the beginning of its content, up to 160 characters. `id` is the page's number in this index, and another index can give it to another page.
- `index` is a name for this index, which another one does not have. If it changes between two parts of a long list, ask for the list again. `goardex info` prints it.
- If no more than 3 pages are found, a word that no page has can have typing errors: one for every four letters, and 2 at the most. The words with the fewest mistakes are used. The same goes for a word that a page has, if at least 100 times as many have similar ones, because the page can have the same mistake. It stays the first result. Then `misspelt` lists the words that are taken for errors, as in `"misspelt": ["dvier"]`, but not those that no word is similar to. Phrases and values of facets are never corrected. This is only for searches of up to 10 words, because looking for similar ones takes longer.
- `facets` at the end counts all matches, after every filter. It is missing if no page has facets.
- A request that makes no sense gets status 400, and a failed search 500, with `{"error": "…"}`. So does one with a parameter twice, other than `filter`.
- Answers say `Cache-Control: no-store`, because the next index can have another.
- It listens on this machine only, at port 8080. `-port` chooses another port, and `-listen` an address that other machines can reach. Pages of another site can search if `-allow-origin` names it.
- `GET /api/search.js` is the client below.
- `GET /health` answers `{"status": "ok", "pages": 7, "index": "d191…"}` with status 200 while the server is up, for Docker and load balancers. The log leaves it out. After SIGHUP, `index` says when the new index is there.
- It reads all of the index before it uses it, as `check` does, so a damaged one is never served.
- On SIGHUP it reads the index again, without missing a search. If the new index cannot be read or is damaged, it keeps the old one and logs an error. Both are in memory for a moment. Windows has no SIGHUP, so there a new index means a restart.
- It leaves HTTPS, compression and rate limits to a proxy in front of it, such as Caddy or nginx.
- There is no option to run in the background, because systemd and Docker do that better. It finishes the requests it has before it stops, but does not wait longer than 10 seconds for them.

**The client for Hugo** lets a search box made for Hugo's own search use Goardex. It is a JavaScript module at `/api/search.js`, from both `goardex serve` and `goardex public/`, with the functions of `site.SearchClient` in **Hugo 0.173**: `createSearch`, and then `init`, `search`, `list` and `filters`, with the same options and results. In a template, the address of Hugo's client changes to this one:

```go-html-template
<input type="search" data-search-client="/api/search.js?language={{ site.Language.Lang }}">
```

If the site has versions or roles, `&site={{ site.Home.RelPermalink }}` keeps them apart.

- It asks the server that it came from. `createSearch({base: "https://search.example.com/api/"})` names another.
- The box in Hugo's documentation works with it unchanged.
- Results are whole pages. Hugo can also find the sections of a page (`fragments`), and Goardex cannot yet, so `anchor` is always empty and each group has one hit.
- Goardex reads the finished page, and Hugo its content and front matter. So Goardex also finds what templates write, and gives the title that the page shows.
- Both forgive typing errors. Hugo forgives one, after the first letter, and Goardex two in a word of 8 letters or more, anywhere. The scores differ too, and so can the order.
- Both find quoted phrases. The rest of [the syntax](SYNTAX.md), such as `-quartz` and `brand:Rolex`, is only Goardex's, and Hugo looks for the words in it.
- Hugo searches the names of the sections that a page is in. Goardex does not. In French, German, Italian and Spanish, Goardex leaves out very common words, so "été" alone finds nothing.
- `TestHugo` builds a small site with Hugo and compares the two. `HUGO=$(which hugo) go test -v -run TestHugo ./cmd/goardex` runs it with another version.
- `normalize`, `tokenize` and `fetchJSON`, which Hugo's documentation does not list, are missing.
- Hugo calls its search experimental, so a later version may differ. It has not agreed to any of this.

**The log** goes to standard error: a short line for each search on a terminal, and JSON elsewhere. `-log` chooses one. Words that people search for can be personal, so the JSON leaves them out unless `-log-queries` is given. The filters, the language and the site are always there. No log says who searched. A search of 100 ms or more is marked as slow, and `-quiet` keeps only slow and failed ones.

## Memory and ownership

- `Open(data)` borrows `data`. The caller must not change it while the index is in use.
- Vectors stored in 32 bits, and stored bytes, point into `data` when read. A vector stored in 16 bits is copied out. They are read-only, and slices cannot be extended into what follows them. Strings are copied out one at a time, because the file shortens words that begin alike.
- If `data` is ordinary Go memory, nothing can go wrong with lifetimes: whatever points into it keeps it alive. `Index` therefore has no `Close`.
- If `data` is a mapped file, the caller must keep it mapped until nothing read from it is in use, or copy what must last. `Open` never maps a file. Package `live` can, and its `Mapped` has a `Close` for this reason.
- The first `Column` of a key or keyword field reads every word of the field once, to check it, and keeps none. Later generations that have the same file need not check it again. Each string is then read out of the file when it is asked for, in about 0.1 to 0.3 µs. A program that reads the same strings very often can keep them itself.
- `Add` copies what it keeps.
- An `Index` is safe to share between goroutines. A `Searcher` is for one at a time, and its results last until its next search. `ix.Search` borrows a searcher and returns results the caller keeps.
- A search runs on the caller's goroutine and checks its context between blocks. So does building. A program can read and prepare documents on several goroutines, and give them to the `Builder` on one.

## File format

One file holds one segment. [FORMAT.md](FORMAT.md) gives the exact layout. It fixes:

- Magic bytes, format version, little-endian integers and their widths, and alignment for bitmaps, columns and vectors. If `data` is not aligned, or the machine is big-endian, Goardex copies those parts.
- A list of sections. Each has a type, a length, a checksum and a mark that says whether it is required. A reader skips optional sections it does not know and refuses required ones by name.
- Limits, with every sum checked for overflow before it is used to slice or allocate.

| Section | Contents |
| --- | --- |
| Fields | Names, types, options, analysers |
| Words | Sorted, for each field, sharing common beginnings |
| Matches | For each word, its documents and its count in each. A word in one document stores that number beside the word. |
| Lengths | Words in each document, for each text field |
| Positions | Only where asked for |
| Peaks | The most a common word can add to a score, for each 64 of its documents. Optional. |
| Parts | For each three bytes that a word can have side by side, the blocks of words with them. Only where asked for, and optional. |
| Columns | Values by document, with offsets where there may be several, and a bitmap of documents that have one |
| Vectors | Values in 32 or 16 bits, scales and lengths |
| Stored | Offsets, then bytes |

**Checking.** Three promises, kept separate:

1. `Open` checks the header, sections and offsets.
2. A word's documents and counts are checked when a search reads them. Damage gives an error from the search, never a crash or a read outside `data`.
3. `Verify` reads everything and compares checksums. Only this can find a changed value that still looks valid.

**Several files.** A builder may write some sections to a second file, for example large stored values that load later. Both files carry the same identity, computed from the contents of both, so even a build without keys cannot be mixed with another. Goardex refuses to join files whose identities differ.

**The same input gives the same bytes.** Different files can still hold the same documents, such as one full build and a folder after many changes. They give the same results, with one exception: vectors that Goardex keeps in 16 bits come back rounded, by up to one part in two million, and whether it does depends on the other vectors in the file. Similarities can differ by as much.

**Later versions.** Every version from 1.0 on reads the files that 1.0 writes, and finds the same documents in them. An older version reads the files of a newer one too, unless they use something that it does not have. Then `Open` returns `ErrVersion`. [FORMAT.md](FORMAT.md#later-versions) has the rules. An index that the `goardex` command built is an ordinary file, but the command itself may ask you to build it again after an update, because it can come to need other fields.

## Counts, phrases, points and extracts

What each adds:

| Feature | What it adds to the file | Building | Searching |
| --- | --- | --- | --- |
| Counts | Nothing | Nothing | Seven lists of filters beside the results usually add 0.03 ms. One list usually adds 0.004 ms. |
| Phrases | 1.7 bytes for each word of the fields that ask for it. For every text of the test documents, 12.7 MB on 69.6 MB, or 9.0 MB on 32.0 MB with zstd. For titles alone, 0.1 MB. | 0.2 s on 1.8 s to keep them, and 14 MB of memory, for every text. For titles alone, too little to measure. | Usually 0.01 to 0.03 ms more than finding all the words, and 0.35 ms at worst |
| Words | Nothing | Nothing | 13 ns for each document that has the word, or 36 ns with its positions, on one core of a cloud server |
| Points | 8 bytes for each document | 0.16 s for 1,000,000 | 2.3 ms to look for places within 50 km among 1,000,000 documents, and 0.1 ms if another filter leaves 10,000 of them. 65 ns for each result that is put in order of distance, or ranked by it. |
| Extracts | Nothing | Nothing | For a text of 1,400 bytes 0.014 ms, or 0.095 ms with an analyser that takes off endings. Only for the results that are shown. |

The others are on an M1 Max with one core, on about 22,000 real documents with 7.6 million words, or on made-up points. The searches are a few dozen real ones of several words.

**Who does not use a feature does not pay for it.** Without positions, a text field has none in the file, and a builder does one comparison more for each word. A search without counts skips them with one comparison. An index in one file is searched as one part.

### Counts

One search gives the results and the numbers beside every filter:

```go
var (
    forSale = goardex.Bool("for_sale")
    price   = goardex.Int64("price")
)

res, err := s.Search(ctx, goardex.Request{
    Query:  title.Match("watch", inEnglish),
    Filter: forSale.Is(true),
    Refine: []goardex.Filter{
        brand.In("rolex"),
        goardex.Or(city.In("geneva"), region.In("geneva")),
    },
    Tally: []goardex.Tally{brand.Tally(20), city.Tally(20), price.Tally(0, 1000, 5000)},
    Limit: 24,
})
// handle err
fmt.Println(
    res.Total,              // watches by Rolex in Geneva
    res.Tallies[0].Values,  // []goardex.Count: brands of watches in Geneva
    res.Tallies[1].Values,  // cities with watches by Rolex
    res.Tallies[2].Ranges,  // Rolex watches in Geneva under 1000, up to 5000, and from there
    res.Tallies[0].Missing, // watches in Geneva without a brand
)
```

- **`Refine` is what somebody has chosen**, one entry for each list of filters. A result must pass all of them, as it must pass `Filter`.
- **Each tally respects every choice but its own.** It leaves out the entries that ask about its field, alone or among others. So with Rolex chosen, the number beside Omega is what choosing Omega instead would find, and every number changes when a city is chosen. `Query` and `Filter` always hold, so a limit that is nobody's choice belongs in `Filter`.
- **What is chosen is always listed**, even with 0 or below the first 20. This goes for the values that `In` names in the entries left out.
- Counts are exact, and count each document once for each value or range.
- Values are in order of count, then of value. `Tally(0)` gives all of them that have any. Ranges are in the order given: from each number up to the next, without that one, and the last has no end.
- `Not` of a value is a choice about its field too, but does not list the value.
- A `Limit` of 0 gives the counts alone, to show how many results a choice would have before anybody makes it.
- Counts do not change the results, their order or their scores.
- `KeywordField.Counts` stays. It counts the whole index, and needs no search.

It goes through the matches and reads each one's value. If nearly everything matches, combining the sets of the values can be quicker: 0.01 ms in place of 0.1 ms, for 72 values and 22,376 documents. Goardex chooses, with the same result. Tallies that leave out the same entries share one set of documents.

The times in the table are for real searches of 22,018 documents, most of them by filters only, with the first 20 values of each list. The search itself usually takes 0.008 ms. With all seven lists, 99 in 100 take less than 0.27 ms, and the slowest took 1.1 ms.

### Phrases

```go
name := goardex.Text("name", english.Analyzer).WithPositions()
name.Phrase("diving watch")        // these words, side by side
name.Phrase("watch strap").Near(3) // in this order, with up to 3 more words among them

title := goardex.Multilingual("title", inEnglish, inFrench).WithPositions()
title.Phrase("chef de produit", inFrench, inEnglish)
```

- The words go through the analyser, so "diving watches" finds "diving watch".
- A word that the analyser leaves out keeps its place. "Directeur de boutique" finds "directeur de boutique" and "directeur la boutique", but not "directeur boutique". That is the price of leaving words out.
- `Near` keeps the order of the words. Its limit is 1,000, so a phrase never crosses from one value to the next. If the analyser leaves out many words in a row, such as 24 times "the", there is less room: those, the next word and the words among them come to at most 1,023.
- A phrase of one word is that word. One of no words matches nothing.
- **Score.** The phrase counts as a word: `tf` is how often the document has it, and `idf` is the sum of its words' `idf`. Nobody has to count the documents with a phrase first.
- **To favour a phrase and not require it:** `title.Match(q).Optional(title.Phrase(q))`. Such a search scores every match, as any with `Optional` does.
- `Fuzzy` leaves phrases as they are.
- A field whose file has no positions gives an error, `ErrNoPositions`, for a phrase and for nothing else. So a program can declare `WithPositions` before the file has them.

It finds the documents with every word first, as `MatchAll` does, and then reads the positions of those. It reads each word's record in order, and jumps over at least 128 documents at a time.

The times in the table are for 23 real searches of two words or more, in fields of the same 22,376 documents. In titles a phrase usually takes 0.02 ms, and in descriptions 0.04 ms. `Near` makes no difference. `Match` with an optional phrase usually takes 0.11 ms in descriptions, and 0.37 ms at worst.

### Words

```go
words, err := body.Words(ix) // once, after opening
// handle err
average := float64(words.Total()) / float64(words.Docs())

found, err := words.Find("watch")
// handle err
for found.Next() {
    doc, count := found.Doc(), found.Count()
    length := words.Length(doc)
    places, err := found.Positions() // 0 is the first word of the text
    // ...
}

list, err := words.Counts("wat") // the words that begin with it, and how many documents have each
```

- It is for a program that scores documents in a way of its own, or checks something that no query here asks. Without it, such a program has to keep every document's words a second time in a `Stored` field. `Search` does not need it, and passes over documents that this reads.
- `Find` takes a word as the analyser gives it. It does not analyse it.
- Documents come in the order of their numbers. Deleted ones are left out of everything, so `Docs`, `Total` and `Counts` are exact in an index of several segments too. So are the scores of a program that uses them for BM25.
- `Positions` gives `ErrNoPositions` if the file does not have them. They are not read, or checked, for a document unless it is called.
- A `Words` is safe to share between goroutines. What `Find` returns is for one at a time.
- `Next` goes to the next document and cannot jump ahead. That can be added.

The times are for eight searches of one or two words among 20,869 files, in four indexes. They are for 280 to 3,400 documents each, and leave out nothing: opening the field, finding the word, and reading counts, lengths and positions.

### Points

```go
at := goardex.Point("at")

geneva := goardex.LatLon{Lat: 46.2044, Lon: 6.1432}
at.Value(geneva)
at.Within(50_000, geneva)                  // metres
at.Box(southWest, northEast)
goardex.Request{Sort: []goardex.Order{at.Nearest(geneva)}}
rank.Gauss(at, geneva, 30_000)             // metres; Exp and Linear too
at.Column(ix)                              // to show the place
geneva.Distance(place)                     // in metres, measured as a search does
```

- Degrees, latitude first. Latitude outside ±90 is an error, and longitude is brought into the range -180 up to 180. The file keeps ten-millionths of a degree, which is 1.1 cm at most.
- Distance is the haversine formula on a sphere of radius 6,371,008.8 m. Limits are inclusive, and are compared with the numbers that the file keeps.
- A box whose west edge is east of its east edge crosses the 180° meridian. A circle that contains a pole covers every longitude there. A box whose south is above its north is an error.
- `Nearest` puts documents without a point last.
- A decay from a place has no `OneSided`, and a search that asks for it returns an error.
- There is no index of places. A search compares latitude and longitude with the box around the circle, and works out the distance only inside it. It looks only at what the query and the rest of the filter have left, as ranges do. `And` can have them in any order. An index of cells could come later as an optional section.

### Extracts

```go
h := highlight.New(request.Query)
heading := h.Mark(title.In(inEnglish), name)
for _, piece := range h.Extract(body.In(inEnglish), text, highlight.Length(200)) {
    // piece.Text, and piece.Match if it is one of the words
}
```

- The program supplies the text, from wherever it keeps it. It is analysed again, by the field's analyser, so an extract marks what the search looks for: other endings, beginnings of words, and typing errors that are forgiven. Of a phrase it marks only words that are in one. The words of a `MatchAll` are marked where they are, also in a text that does not have them all, because another value of the field can have the others.
- Filters, and what a query excludes, are not marked.
- `Extract` chooses the part with the most different words, and one with a phrase before one that only has its words. It cuts between words, and returns a text that is short enough as it is. If the text has none of them, it returns the beginning. `Mark` returns the whole text, for a title.
- With `Match`, a text has something marked just when the search finds it by that field. A random test compares the two.
- What to look for in a field is worked out once, by `New`. Forgiving typing errors with an analyser that takes off endings makes that 1 ms, and otherwise it is a few microseconds.
- It returns pieces, never HTML. The caller escapes them.
- The search page of the `goardex` command uses it.

Keeping the place of each word in the file instead would add more than positions do, to save 0.01 ms for each result.

### In Goarbell

[Goarbell](goarbell/SPEC.md) asks the opposite question: which of many saved filters admit a new item. It takes [nearly all of the same filters](goarbell/SPEC.md#wishes), and phrases and points are among them. Neither needs a file with positions, because the item is in memory.

- **A phrase** is all of its words, and their order. Goarbell finds the wishes whose words are all in the item. It then checks the order, one by one, for the wishes that are left, as it does for ranges. A wish stores its phrase as a list of words and distances. The item's words keep their positions while it is matched. The code that compares positions is shared.
- **A circle or box** is checked in the same place and way. A wish stores its box, and for a circle the centre and radius. If many wishes ask about nothing else, and that is too slow for somebody, wishes can be found by the cells of a grid later.
- `Not` of either works as for other filters: an item without the field passes.
- They are three more questions in Goarbell's file, beside its sets, ranges and "any value".
- Counts, extracts and `Near` as a score have no meaning there. `Near` as a filter does.
- The random test that compares the two libraries covers both.

## Add, update and delete

Package `live` manages a folder. It has **segments**, each an ordinary Goardex file, and a **generation**, a small file that lists the segments and their deleted documents. Each commit makes a new generation, and writes only what changed. A generation takes effect when its file is renamed into place, after everything it names is safely on disk.

```go
w, err := live.Open("index", fields...) // makes the folder if there is none, and locks it
err = w.Set(values...)                   // adds a document, or replaces the one with its key
found, err := w.Remove(key)
err = w.Commit()

ix, err := live.Read("index")            // a *goardex.Index, as of the last commit
```

- **`Read` gives an ordinary `Index`**, over all the segments. Searches, columns and everything else work on it as on one file. It never changes. A program that wants the next one reads again and swaps a pointer.
- An index needs a key to be changed. `Set` writes the new document and marks the old one deleted in the same generation, so nobody can see both or neither.
- One writer at a time, held by a lock that ends with its program. Readers need none, and keep the generation they opened. A writer stays with its folder if that gets another name, or if the program changes its working directory.
- A writer keeps the index in memory, and the changes until they are committed. One from `live.OpenMapped` keeps only the changes.
- **`live.Map` leaves the index on disk.** The system reads the parts that a search needs, keeps them while it has room, and shares them between programs. The result is an `Index` with a `Close`, because Go cannot tell when nothing points into a file any more. Using it after `Close` stops the program, so `Read`, which has no such trap, stays the simple choice.
- `w.Map()` gives the last commit in the same way. Any goroutine can call it at any time, so a server calls it for each search and closes it after. A file stays mapped until the writer and every `Mapped` have let go of it, whatever is committed or removed meanwhile.
- Files are mapped on macOS, Linux and the BSDs. Elsewhere, Windows included, they are read into memory, and everything else is the same.
- A writer needs a lock from the system. There is one on macOS, Linux, the BSDs, illumos and Windows. On others `Open` returns `errors.ErrUnsupported`, and a program can only read a folder that another machine made. The folder should be on a disk of the machine itself, because over a network a lock may not keep others out, and a file that was written may not be safe yet.
- When a commit returns, the change survives a power cut. Windows cannot promise that for the very last commit: the folder can then be as the one before left it, but never in between. There is no separate log. If a commit fails, nothing has changed and it can be tried again. Only when its very last step fails can nobody tell. The writer is closed then, and opening the folder again shows which it was.
- Files that the newest generation does not name are removed by the next commit, also by one without changes. Until then a deleted document is still in them, and longer where a file has others that count: `Merge` and one more `Commit` leave none. Other files in the folder stay. If a reader finds that one has gone, it starts again with the newest generation.
- `N`, `df` and lengths count live documents only, over all segments. So scores, order and totals are those of one full build of the same documents. Only similarities can differ, by the little that vectors in 16 bits are rounded.
- A document's number is its place in its segment, after the documents of the segments before. Deleted ones leave gaps, and the numbers mean nothing in the next generation.
- **Merging.** Many small segments make searches slow, so a commit joins segments of similar size once there are 8 of them, on the caller's goroutine. It also writes a segment again when more than half of it is deleted. A document is written again each time its segment is joined, about once for each eightfold growth of the index. `w.Merge(ctx)` joins everything into one file, without deleted documents, which any program can open alone. It needs no analyser and no original text. The new file gets checksums of its own, so a commit compares those of the old ones first, and fails if a file is damaged.
- **What is hard.** Three things that are simple in one file need care in several. The number of a keyword differs between segments, so sorting and `Closest` compare the strings. Every segment's `df` must be known before any is scored. And [Peaks](FORMAT.md#peaks) must allow for another average length, and for a word's best documents being deleted.

**What it costs.** A commit of 10 changes takes 20 ms, most of it to make them safe on disk, and 70 ms when it joins segments. Joining everything takes 0.4 s, where a full build takes 1.6 s. With 4 segments words take 1.6 times as long as with one, and with 7 segments 2.1 times: 0.5 ms. Similar documents take 1.1 times as long. Counts take 5 and 7 times as long, up to 1.4 ms, since values are joined by their text. This is on the same machine and documents as [above](#counts-phrases-points-and-extracts).

**Tests**

- A folder after random changes gives the same results as a full build of the live documents, for every search of the slow scan in the tests.
- After `Merge`, the file is the same, byte for byte, as a full build of the live documents in the same order. Vectors that Goardex keeps in 16 bits are copied as they are, because what rounding took off them is gone. So if a full build keeps others in 32 bits, or those numbers whole, the files differ.
- Tests stop the program at a random write, sync, rename or removal, and then cut the power: of what was not safe on disk, each change is kept or lost by chance. The folder must open with the last commit or the one before.
- Tests move the folder, change the list of fields, cancel a merge at its last step and damage a file before it is joined.
- A folder that spoils each mapped file once it is let go shows any use after that, and that none is left open, with steps that fail by chance.

## Performance

[BENCHMARKS.md](BENCHMARKS.md) has the speeds, against other libraries and with the rules.

A warm `Searcher` allocates next to nothing, unless a ranking has a `Func`. `Open` leaves each set of documents until a search reads it, because checking them all would take most of its time.

## Testing

- **A slow, obvious scan** lives in the tests. Every search of a saved and reopened file must equal its answer: matches, scores, order, totals, counts and deletions. Documents and queries are random.
- **Against Bleve**: words from every ported analyser in `internal/compat`, and matches in `internal/compare`.
- **Damaged files**: Go's fuzzer changes files, then opens them, searches and reads every field. Each rule of the file format also has a test that breaks it alone, and checks the error.
- **Every Go statement is run by a test.** GitHub adds up what ran on Linux on ARM and x86-64, and with plain Go code, and fails if a statement ran in none. Three things are not in that sum. Assembly is compared with plain Go instead. The code that Snowball's compiler writes is compared with Snowball's lists of words. And what is only for Windows is tested there, but not counted.
- The tests also run on a 32-bit processor and on s390x, which puts the first byte of a number last.
- Results are equal for one segment and many.
- The examples of the Go reference run as tests.
- Files from every release are kept and must always open.
