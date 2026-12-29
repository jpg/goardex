# The search syntax

What people can type into a search box that uses Goardex, and how to give your own program the same. The [`goardex` command](SPEC.md#the-goardex-command) and its search page have all of it. In a Go program it is the package [`syntax`](syntax/syntax.go).

## What you can type

| Type | To find |
| --- | --- |
| `diving watch` | Pages with both words, anywhere and in any order |
| `"diving watch"` | The words side by side, in this order |
| `watch -quartz` | Pages with "watch" and without "quartz" |
| `steel OR gold` | Pages with either word, or both |
| `div*` | Words that begin like this, such as "diver" and "diving" |
| `brand:Rolex` | Pages with this brand |
| `title:diver` | Pages with the word in their title |

They go together. This finds diving watches by Rolex or Patek Philippe, but none in rose gold:

```text
"diving watch" brand:Rolex OR brand:"Patek Philippe" -"rose gold"
```

Nothing that you type is an error. What doesn't follow these rules is words to look for.

### Words

- Every word must be there. Capitals make no difference.
- A word finds its other forms too, in the languages that Goardex knows: "watches" finds "watch". Quotes don't turn that off, so `"diving watches"` finds "diving watch".
- Very common words in English, French, German, Spanish and Italian, such as "the" or "de", are not looked for if there is anything else.
- While you type, the last word can be the beginning of a longer one: `diving wat` finds diving watches. A space after it says that the word is finished.

### Phrases

- Put the words between quotes. Curly quotes, `„these“` and `«these»` do as well, because phones and word processors make them.
- Until you close the quotes, the words are looked for as if there were none, so there are results to see while you type.
- A very common word keeps its place in a phrase, but any word can be there. `"watch for diving"` also finds "watch without diving".
- A quote inside a word means nothing, as in `42"`.

### Leaving things out

- Put a minus right before a word, a phrase or a field: `-quartz`, `-"rose gold"`, `-brand:Rolex`.
- There must be a space before the minus and none after it. "wrist-watch" is an ordinary word.
- Two minuses are not one. `--port` looks for "port", which helps in the documentation of software.
- A search can have nothing else. `-quartz` finds every page without "quartz".
- What you leave out is never taken for the beginning of a word. `-qua` leaves out only "qua", and `-qua*` all that begins like that.

### One or the other

- `OR` must be in capitals, with a space on each side. `|` means the same: `steel | gold`.
- It joins only what is right beside it. `steel OR gold watch` finds watches in steel or in gold, and there can be more than two, as in `steel OR gold OR titanium`.
- There are no brackets.
- If everything is in capitals, `OR` is a word like the others. "or" is gold in French, and `BAGUE OR ROSE` looks for a ring in rose gold. `|` still works there.

### Beginnings of words

- The star goes at the end of a word: `div*`. Elsewhere it means nothing.
- A phrase cannot end in a star.

### Fields

- Write the name of a field, a colon and a value, without spaces around the colon: `brand:Rolex`.
- A value with a space in it needs quotes: `brand:"Patek Philippe"`.
- Which fields there are depends on the site. In the `goardex` command they are `title` and the site's facets, such as tags and brands.
- Capitals make no difference, in the name or in the value.
- Like a word, the last value can be unfinished: `brand:pat` finds Patek Philippe. So can one with a star, `brand:pat*`.
- `title:diver` is about one word. For more, repeat it or use quotes: `title:"diving watch"`.
- Any other name is part of the word. So `12:30` and `https://example.com` need no care.

## In a Go program

`syntax.Parse` splits a text into parts, and `Query` joins what your program looks for in each. Your function decides where to look and what counts for how much:

```go
var (
    title = goardex.Text("title", english.Analyzer).WithPositions() // for phrases
    brand = goardex.Keyword("brand")
)

search := syntax.Parse(`"diving watch" -quartz brand:Rolex`, "brand")
query := search.Query(func(p syntax.Part) goardex.Query {
    switch {
    case p.Field == "brand":
        return brand.In(p.Text).Score(0)
    case p.Quoted && !p.Open: // until the quotes are closed, look for the words
        return title.Phrase(p.Text)
    case p.Open || p.Begins:
        return title.MatchPrefix(p.Text)
    }
    return title.MatchAll(p.Text)
})
res, err := ix.Search(ctx, goardex.Request{Query: query, Limit: 10})
```

The names after the text are the fields that people can use. Without any, a colon is part of a word.

A `Part` says what was typed:

| Part | Means |
| --- | --- |
| `Text` | What to look for, without quotes, minus, star and field. It is never empty. |
| `Field` | The name before the colon, spelt as you gave it, or empty |
| `Quoted` | It was in quotes |
| `Begins` | It had a star after it |
| `Open` | The text ends here, so whoever typed it may not have finished: a word without a space after it, or quotes that are still open |
| `Not` | It had a minus. `Query` leaves out what your function finds, so the function can treat it as any other. It is never `Open`. |

`Query` does the rest:

- Every part must be there, or one of those that `OR` joins, and the scores add up.
- A part that comes to no words, such as "the" in English, asks for nothing, and so does "-the". If the search has nothing else, or only parts to leave out, it finds nothing.
- Without any parts, it matches everything. A group without any is passed over, so a program can take parts out, such as a brand to filter by. To find nothing in an empty box, look at `len(search)` first.

**Several fields.** Each part is one word or one phrase, so join the fields for each part. "steel diver" then also finds a page with one word in its title and the other in its text:

```go
return goardex.Any(title.MatchAll(p.Text).Weight(5), content.MatchAll(p.Text))
```

**Several languages.** The same function works with a `MultilingualField`, as in `title.MatchAll(p.Text, inFrench, inEnglish)`.

**Keywords are exact.** `brand.In("rolex")` does not find Rolex. If people type the values, keep them in small letters in a field of their own, and use `strings.ToLower` on what they type. `brand.Prefix(…)` finds the values that begin alike, for `p.Begins` and `p.Open`.

**Numbers and dates** have no syntax of their own, but a field can mean anything. For `year:1969`:

```go
case p.Field == "year":
    n, err := strconv.ParseInt(p.Text, 10, 64)
    if err != nil {
        return goardex.Any() // finds nothing
    }
    return year.Range(goardex.Including(n), goardex.Including(n)).Score(0)
```

**Your own rules.** `Search` is a list of groups, and each group a list of parts that `OR` joins. A program can change them, or make its own query from them, for example to ask for only some of the words.

**Long texts.** Parsing takes time in proportion to the text, but every word is one more to look for. Limit the length of what you accept from strangers. The `goardex` server takes at most 4,000 bytes, for all that follows the question mark in the address.
