# Changelog

Versions follow [semantic versioning](https://semver.org).

## Unreleased

- `TextField.Words` reads what the index knows of a field's words: which documents have a word, how
  often and where, and how long each text is. It is for programs that score documents themselves.
  Indexes made with 1.0.0 work as they are.

## 1.0.0 (2026-12-29)

The first release.

- `goardex`: an index in one file, with fields for text, keywords, numbers, times, vectors, places
  and stored bytes. Searches for words and beginnings of words, with or without typing errors, for
  phrases and for parts of words. Filters, exact totals, counts for each filter, sorting, and
  `Explain`.
- `rank`: rankings made of text, age, distance, similarity, shared values and your own function.
- `analysis`: 35 languages with their endings, from Arabic to Yiddish, and three analysers for
  other texts. Words that look the same are the same word, whatever apostrophe or accent they use.
- `live`: add, replace and delete documents in a folder, with commits that survive a power cut.
- `highlight`: extracts, with the words that were found marked.
- `syntax`: what people type into a search box, such as `"diving watch" -quartz brand:Rolex`.
- `goarbell`: search in reverse. It keeps what many people want, and finds who wants a new item.
- The command `goardex`, which searches a folder of web pages or Markdown, and answers searches
  over HTTP. The command `goarbell` does the same for search in reverse.
