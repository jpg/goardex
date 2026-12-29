# Rules of the race

These rules were written before anything was timed under them. A change goes in the log
at the end, with its reason.

This is search as applications do it: words in two fields, filters, recency, exact totals.
The public Search Benchmark, the Game covers plain word search, and is run separately.

## Libraries

| Library | Version | Language |
|---|---|---|
| Goardex | the commit under test | Go |
| Legacy, which is Bleve | 2.6.3 | Go |
| Tantivy | 0.27.0 | Rust |
| Lucene | 10.6.1 | Java |

Every test uses the fastest call that a library's
documentation offers for the job. [CALLS.md](CALLS.md) lists them side by side, so that
their authors can correct them. A test that a library has no call for is given the best
substitute that a user would write, and the table says so.

## Data

Wikipedia's own search dumps of 20 December 2026 (CC BY-SA): all of Simple English, and
the first four parts of English.

- `prepare` turns each article into words once, and every library gets the same words: runs
  of letters, marks and digits, in lower case, up to 255 bytes. No word is left out for being
  common, and there is no stemming.
- Fields: title, text, categories, wiki (`simple` or `en`), and the time of the last edit.
- The articles are put in a fixed random order, so that no library gains from neighbours
  that are alike.
- The searches used while tuning come from the queries of Search Benchmark, the Game, each
  with a category that 0.1% to 2% of the articles have, chosen with a fixed seed. Another 400,
  in [searches/new.tsv](searches/new.tsv), are runs of 2 to 8 words from the articles. They were
  drawn on 23 December 2026. Goardex was made faster after that, with the gains measured on them too.

Each library makes one index with one segment, holding no positions and no article text.

## Tests

"Any" is any word of the search, in the title or the text. "All" is every word, in one of
the two. A word in the title counts three times. Best means by BM25, with k1 1.2 and b 0.75.

| Test | What is asked |
|---|---|
| any10 | Any, best 10. The total is not wanted. |
| any10total | Any, best 10 and the exact total |
| all10total | All, best 10 and the exact total |
| wide | any10total, for one wiki |
| narrow | any10total, for one category |
| recent | any10total, edited in the last 90 days of the data |
| decay | any10total, where a score halves with every 365 days since the edit |
| newest | No words. Everything in one wiki but one category, newest 10 and the exact total |
| count | Any, the total alone |
| matches | Any, the number of every match, without scores |
| filtered | matches, for one category |

Not raced yet: similar documents (Tantivy has no vector search), counts by value, phrases, and
changes to an index.

Also measured: time to build from the prepared file, memory while building, size on disk,
and time from starting to open to the first answer in a new process, with the file already
in the system's cache.

## Answers

- The totals must agree for every search, or there are no results for that test.
- Best-10 lists are compared between Goardex, Tantivy and Lucene. Tantivy and Lucene round
  a document's length to one byte, and Goardex does not, so lists may differ a little. The
  report gives how many of the 10 agree. Legacy's BM25 is known to differ from Lucene's
  (blevesearch/bleve#2415), so its lists are not checked.

## Timing

- One search at a time, on one thread. The Go runtime gets one processor and Java its serial
  collector, so that garbage collection is paid for in the time measured.
- Queries are given as words. Making the library's own query from them is timed.
- Caches of whole queries or filters are off.
- Each program answers every search of a test in turn. The programs take turns, in a new
  order each round. There are 3 rounds to warm up, or 20 for Java, and then at least 10
  that count.
- A search's time is its median over the rounds. A test's result is the median and the 95th
  percentile of its searches. Tests are never averaged into one number.
- Runs on a laptop are for development. Only runs on a quiet machine of its own are results.

## Log

- 2026-12-23: first version.
- 2026-12-23: Legacy answers decay and matches in one round without a warm-up. On the Simple
  English articles alone, its median for decay was over 60 times the slowest other's, and seven
  rounds of matches did not finish in several minutes.
- 2026-12-23: added the test filtered. No timing of it was seen before that.
- 2026-12-24: Goardex reads its file mapped, as the others do.
- 2026-12-29: raced again with Goardex 1.0.0, without Legacy. The new searches are no longer
  described as drawn after the code was written, because the code has changed since.
