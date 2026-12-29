# Benchmarks

How fast Goardex is, against what, and how it was measured. The figures against Tantivy and Lucene
are from version 1.0, on 29 December 2026, apart from two that say otherwise. Those against the
legacy library are from a few days before it.

## Against Tantivy and Lucene

The words of 1,563,936 Wikipedia articles, searched as an application does it: in the title and the
text, with filters, dates and totals. Times are in milliseconds, for the middle one of 400 searches,
and then for the one that 95% of them are no slower than. Lower is better.

| | Goardex | Tantivy | Lucene | Slow: Goardex | Tantivy | Lucene |
| --- | --: | --: | --: | --: | --: | --: |
| Best 10, any word | **0.44** | 0.80 | 0.64 | 1.68 | 4.07 | 1.73 |
| Best 10, any word, with the total | **0.49** | 4.16 | 9.06 | **1.78** | 8.15 | 18.6 |
| Best 10, every word, with the total | **0.27** | 0.34 | 0.48 | **3.64** | 5.41 | 6.90 |
| With a broad filter | **0.83** | 18.4 | 31.9 | **2.31** | 25.1 | 72.3 |
| With a narrow filter | **0.64** | 2.45 | 0.92 | **1.63** | 6.31 | 2.99 |
| Last 90 days only | **1.56** | 12.4 | 15.5 | **2.63** | 18.0 | 26.5 |
| Newer ranks higher | **1.14** | 12.0 | 43.8 | **3.86** | 17.2 | 96.3 |
| Newest first | **0.84** | 10.9 | 9.21 | **0.93** | 11.0 | 9.25 |
| Count matches | **0.11** | 1.47 | 0.72 | **0.21** | 3.81 | 1.52 |
| List every match | **0.45** | 2.34 | 3.10 | **0.64** | 4.77 | 4.25 |
| List with a filter | **0.11** | 1.54 | 0.58 | **0.23** | 3.94 | 1.81 |

Among the slow searches for the best 10 with any word, Goardex and Lucene are level: 3% apart.

These searches are runs of 2 to 8 words from the articles. They were drawn on 23 December, and
Goardex has become faster since, with the gains measured on them too. So they are no longer searches
that it has never seen. On the 361 searches that were used for tuning from the start, Goardex also
leads every test, typical and slow.

What it takes in return:

| | Goardex | Tantivy | Lucene |
| --- | --: | --: | --: |
| Index on disk | 787 MB | 464 MB | **399 MB** |
| The same, compressed to send* | 408 MB | 347 MB | **337 MB** |
| Most memory while searching* | 515 MB | **334 MB** | 440 MB |
| Open the index, to the first answer | 9 ms | **2 ms** | 302 ms |
| Build the index, on one core | **38 s** | 52 s | 82 s |
| Most memory while building | 2.5 GB | **1.4 GB** | 3.2 GB |

\* Measured on 24 December, before version 1.0, and not again since.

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

The machine is an AWS m7i.2xlarge with an Intel Xeon 8488C. Versions: Goardex 1.0.0
with Goaring 1.0.0, Tantivy 0.27.0 and Lucene 10.6.1. Phrases and changes to an index are newer than
the tests, so neither is compared.

## Against the legacy Go library

[Bleve](https://github.com/blevesearch/bleve) 2.6.3, on the same machine, articles and tests, with
the 361 searches that were used for tuning. Legacy was not in the race of 29 December, so both
columns are older: Goardex's are from 24 December, before version 1.0, and it has become faster
since. The two were not timed in the same round. Median and slowest 5%, in milliseconds:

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
