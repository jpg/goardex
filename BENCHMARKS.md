# Benchmarks

How fast Goardex is, against what, and how it was measured. Every figure here is from
December 2026, from builds a little before version 1.0. Searching has become faster since.

## Against Tantivy and Lucene

The words of 1,563,936 Wikipedia articles, searched as an application does it: in the title and the
text, with filters, dates and totals. Times are in milliseconds, for the middle one of 400 searches,
and then for the one that 95% of them are no slower than. Lower is better.

| | Goardex | Tantivy | Lucene | Slow: Goardex | Tantivy | Lucene |
| --- | --: | --: | --: | --: | --: | --: |
| Best 10, any word | **0.61** | 0.90 | 0.68 | 2.72 | 4.38 | **1.88** |
| Best 10, any word, with the total | **0.67** | 4.54 | 9.58 | **2.88** | 8.87 | 19.7 |
| Best 10, every word, with the total | **0.29** | 0.39 | 0.55 | **3.94** | 5.77 | 7.39 |
| With a broad filter | **1.02** | 19.4 | 33.7 | **3.88** | 26.6 | 77.8 |
| With a narrow filter | **0.71** | 2.54 | 0.92 | 3.53 | 6.45 | **3.25** |
| Last 90 days only | **3.48** | 13.3 | 16.4 | **5.92** | 19.3 | 28.8 |
| Newer ranks higher | **1.84** | 12.8 | 47.2 | **7.22** | 18.4 | 104 |
| Newest first | **2.15** | 11.7 | 10.0 | **2.22** | 11.8 | 10.1 |
| Count matches | **0.12** | 1.58 | 0.79 | **0.23** | 4.05 | 1.65 |
| List every match | **0.74** | 2.45 | 3.23 | **1.00** | 5.06 | 4.48 |
| List with a filter | **0.12** | 1.66 | 0.63 | **0.27** | 4.24 | 1.93 |

These searches are runs of 2 to 8 words from the articles, drawn after the code was written. On the
361 searches that were used while tuning it, Tantivy leads one test, the best 10 for any word, by
2%. Goardex leads the others.

What it takes in return:

| | Goardex | Tantivy | Lucene |
| --- | --: | --: | --: |
| Index on disk | 787 MB | 464 MB | **399 MB** |
| The same, compressed to send | 408 MB | 347 MB | **337 MB** |
| Most memory while searching | 515 MB | **334 MB** | 440 MB |
| Open the index, to the first answer | 10 ms | **2 ms** | 326 ms |
| Build the index, on one core | 71 s | **60 s** | 95 s |
| Most memory while building | 2.9 GB | **1.4 GB** | 3.3 GB |

### What each test asks

"Any" is any word of the search, in the title or the text. "Every" is all of them, in one of the
two. A word in the title counts three times. Best is by BM25, with `k1` 1.2 and `b` 0.75.

| Test | What is asked |
| --- | --- |
| Best 10 | The best 10 for any word. The total is not wanted. |
| With the total | Also how many articles match, exactly |
| With a broad filter | The best 10 and the total, in one of two wikis |
| With a narrow filter | The same, in one category that 0.1 to 2% of the articles have |
| Last 90 days only | The same, among those edited in the last 90 days of the data |
| Newer ranks higher | The same, with a score that halves with every year since the last edit |
| Newest first | No words. The newest 10 of one wiki without one category, and the total. The 400 searches name 189 categories. |
| Count matches | The total alone |
| List every match | The number of every match, without scores |
| List with a filter | The same, in one category |

### Rules

They were written before anything was timed. [The race](internal/compare/race) has them in full, with
the exact call to each library, the searches, and how to run it.

- Each library gets the fastest call that its documentation offers for the job.
- All get the same words: runs of letters, with their accents, and digits, in small letters. None is
  left out for being common, and none loses its ending. The articles are Wikipedia's own search dumps of 20 December 2026 (CC BY-SA): all of
  Simple English, and the first four parts of English. They are in a fixed random order.
- Each makes one index in one segment, without the places of words and without the articles' text.
- The totals have to agree for every search. The best 10 can differ a little, because Tantivy and
  Lucene round the length of an article to one byte, and Goardex does not.
- One search runs at a time, on one thread, with the index in memory. The Go runtime has one
  processor and Java its serial collector, so that collecting garbage is part of the time.
- Making a query from the words is timed. Caches of whole queries and filters are off.
- The programs take turns, in a new order each round. There are 3 rounds to warm up, 20 for Java,
  and then at least 10 that count. A search's time is its median over those.

The machine is an AWS m7i.2xlarge with an Intel Xeon 8488C. Versions: Goardex as of 24 December
2026, before version 1.0, Tantivy 0.27.0 and Lucene 10.6.1. Phrases and changes to an index are
newer than the tests, so neither is compared.

## Against the legacy Go library

[Bleve](https://github.com/blevesearch/bleve) 2.6.3, on the same machine, articles and tests, with
the 361 searches that were used for tuning. The two were not timed in the same round. Median and
slowest 5%, in milliseconds:

| | Goardex | Legacy | Slow: Goardex | Legacy |
| --- | --: | --: | --: | --: |
| Best 10, any word | **0.13** | 4.24 | **0.57** | 98.5 |
| Best 10, any word, with the total | **0.15** | 4.23 | **0.64** | 98.5 |
| Best 10, every word, with the total | **0.09** | 0.63 | **0.44** | 11.9 |
| With a broad filter | **0.25** | 8.12 | **0.86** | 182 |
| With a narrow filter | **0.10** | 5.83 | **0.85** | 129 |
| Last 90 days only | **0.79** | 12.3 | **3.67** | 152 |
| Newer ranks higher | **0.37** | 192 | **1.44** | 959 |
| Newest first | **2.16** | 807 | **2.22** | 816 |
| Count matches | **0.04** | 1.87 | **0.12** | 31.7 |
| List every match | **0.08** | 24.6 | **0.80** | 683 |
| List with a filter | **0.05** | 4.15 | **0.11** | 57.4 |
| Index on disk | **787 MB** | 1,458 MB | | |
| Build the index, on one core | **71 s** | 483 s | | |
| Most memory while building | 2.9 GB | **2.2 GB** | | |

Legacy has no call that gives matches as a set, so for the two lists it returns every match as a
result. Newer ranks higher and List every match had one round without a warm-up there, because they
take so long.

`internal/compare` has smaller tests of what programs did with the legacy library before, on made-up
documents. They include the cases where legacy is faster: saving documents one at a time, and two
typing errors in a word. Any machine can run them:

```sh
cd internal/compare && go test -run '^$' -bench .
```

## Goarbell

[Its spec](goarbell/SPEC.md#performance) has the times, and
[the site](https://goaring.com/goarbell/speed/) shows them.
`go test -run '^$' -bench . ./goarbell` repeats them, except those for words, phrases and places.
