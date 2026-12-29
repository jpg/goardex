# The race

How Goardex compares with Tantivy, Lucene and the legacy Go library. [RULES.md](RULES.md) says what is compared and how, [CALLS.md](CALLS.md) what each library is asked, and [BENCHMARKS.md](../../../BENCHMARKS.md) has the results. Corrections are welcome, above all to the calls.

## Running it

It needs about 12 GB of disk, 16 GB of memory, Go, Rust, Python 3 and a recent JDK.

1. Make a folder for it, `W`, with `data`, `lib` and `bin` in it.
2. Put these in `W/data`: `simplewiki_content` and the first four parts of `enwiki_content`, from [Wikipedia's search dumps](https://dumps.wikimedia.org/other/cirrus_search_index/), and `queries.txt` from [Search Benchmark, the Game](https://github.com/quickwit-oss/search-benchmark-game).
3. Put the jars of Lucene 10.6.1 in `W/lib`: `lucene-core`, `lucene-queries` and `lucene-analysis-common`. Put a JDK in `W/tools/jdk`.
4. Build the programs and the indexes, and run it:

```sh
go build -o $W/bin/prepare ./prepare
go build -o $W/bin/goengines ./goengines
cargo build --release --manifest-path rust/Cargo.toml --target-dir $W/target
javac -cp "$W/lib/*" -d $W/bin/java java/Race.java
$W/bin/prepare $W/data/queries.txt $W/data $W/data/*.json.bz2
./build.sh $W
harness/race.py $W check    # do they all find the same?
harness/race.py $W time 10 && mv $W/result.json $W/tuning.json
SEARCHES=searches/new.tsv harness/race.py $W check
SEARCHES=searches/new.tsv harness/race.py $W time 10
harness/race.py $W first 5  # from starting a program to its first answer
```

`check` fails if a total differs. `time` does not look at the answers, so do both for each file of
searches.
