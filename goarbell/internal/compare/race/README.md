# The race

How Goarbell compares with other programs that do its job. [RULES.md](RULES.md) says what is compared and how, and [CALLS.md](CALLS.md) what each program is asked.

## First timings

From 25 December 2026, on an Apple M1 Max that was also doing other things. By the rules these are for development, and are not results. All the programs found the same wishes for every item.

Time to find who wants one item, in microseconds: median, and 95th percentile.

| Test | Goarbell | be_indexer | Lucene Monitor | Elasticsearch | Plain check |
|---|--:|--:|--:|--:|--:|
| choices, 70,000 wishes | 37 / 45 | 683 / 1,647 | 4,890 / 15,311 | 7,278 / 21,166 | 1,291 / 1,323 |
| pay, 70,000 | 69 / 108 | 1,403 / 2,684 | 6,722 / 23,640 | 20,950 / 55,214 | 1,297 / 1,334 |
| words, 70,000 | 60 / 349 | | 1,209 / 4,659 | 1,663 / 5,141 | 1,527 / 2,257 |
| choices, 1,000,000 | 186 / 225 | 10,118 / 24,070 | 90,800 / 261,631 | 97,798 / 287,677 | 20,686 / 21,423 |
| pay, 1,000,000 | 609 / 939 | 19,594 / 38,152 | 122,315 / 391,214 | 284,093 / 745,480 | 20,765 / 21,116 |
| words, 1,000,000 | 359 / 953 | | 23,157 / 69,803 | 9,806 / 30,379 | 22,913 / 32,295 |

Everything else, for 1,000,000 wishes with pay:

| | Goarbell | be_indexer | Lucene Monitor | Elasticsearch | Plain check |
|---|--:|--:|--:|--:|--:|
| Time to build | 4.5 s | 5.7 s | 220 s | 32 s | |
| Most memory while building | 697 MB | 2,684 MB | 4,556 MB | | |
| Size on disk | 23 MB | 71 MB | 145 MB | 227 MB | 79 MB |
| First answer in a new process | 113 ms | 64 ms | 7,243 ms | | 1,642 ms |
| Memory in use, after a collection | 58 MB | 0.3 MB | 2,526 MB | 2,941 MB | 342 MB |
| Resident memory | 173 MB | 80 MB | 4,297 MB | | 679 MB |

How to read these:

- **Many wishes match.** A job here suits 3% to 5% of the people, which is 33,525 of 1,000,000 with pay. Lucene Monitor and Elasticsearch first pick candidates and then run each one's query, so every match costs them something. They are made for wishes that few items meet. In words, where fewer match, they come closer. Goarbell never looks at wishes one by one, except for ranges.
- **Lucene Monitor and Elasticsearch do more.** They take any Lucene query, phrases and distances included. Elasticsearch is also a server that copies and shares its data.
- **Elasticsearch** has a request in every time. The smallest it can answer took about 500 microseconds here, which is almost a third of its time for words with 70,000 wishes. It can use more than one thread. Its memory is that of the whole server, and the most it used while building is not known.
- **be_indexer** opens faster and holds less, because it leaves its file mapped. Goarbell reads the file into memory and checks all of it. be_indexer walks through the lists of everyone who named each value, so common values cost it more. The first values here are very common, which suits sets better than lists.
- **Lucene Monitor** had 4 GB of memory to use, and took it, so its memory says little about what it needs.

## Running it

docs.tsv comes from the `prepare` command of Goardex's race.

```sh
W=~/goarbell-race
mkdir -p $W/data $W/bin
go build -o $W/bin/prepare ./prepare && $W/bin/prepare docs.tsv $W/data
go build -o $W/bin/goengines ./goengines
# For Lucene Monitor, its jars in $W/lib and the class in $W/bin/java, and JAVA with the path of java.
# For Elasticsearch, a server on port 9200, and ELASTIC=1.
harness/race.py $W build
harness/race.py $W check
harness/race.py $W first 5
harness/race.py $W time 10
```
