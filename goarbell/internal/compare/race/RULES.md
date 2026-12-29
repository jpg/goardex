# Rules of the race

These rules were written before anything was timed under them. A change goes in the log at the end, with its reason. They follow those of Goardex's race.

The question is always the same: here is one new item, so who wants it? The answer is the number of every wish that it meets.

## Programs

| Program | Version | Language | What it is |
|---|---|---|---|
| Goarbell | the commit under test | Go | |
| be_indexer | 2.0.0 | Go | A library that picks ads by their rules |
| Lucene Monitor | 10.6.1 | Java | The library that was Luwak |
| Elasticsearch | 9.6.0 | Java | A server, with its `percolate` query |
| Plain check | | Go | A loop over every wish, to show what an index is worth |

Lucene Monitor is the one we most want to beat. Every program uses the fastest call that its documentation offers for the job. [CALLS.md](CALLS.md) lists them side by side, so that their authors can correct them.

## Data

Nothing is from a real service. `prepare` makes everything from a fixed seed, and every program reads the same files.

**People and jobs** are made up. A job has one city of 1,000, one brand of 300, one contract of 6, one seniority of 6 and one department of 20. The first values of each are the most common. Four jobs in five say what they pay. People choose a city with a chance of 90%, a brand 40%, and each of the others 30%, with one to three values for each. One in ten names a brand to leave out.

**Articles** are Wikipedia's own search dumps of 20 December 2026 (CC BY-SA), as Goardex's race prepared them: runs of letters and digits, in lower case, up to 255 bytes. No stop words, no stemming. A wish has one to three different words from the title of one article, and half of the wishes also have one of its categories. An item is another article, with its title, text and categories.

| Test | Wishes | Items |
|---|---|---|
| choices | People, without pay | 400 jobs |
| pay | The same people. Half also name the least they would take, and accept a job that does not say. | The same jobs |
| words | Every word, in the title or the text, and the category if there is one | 400 articles |

Each test has 70,000 wishes, and 1,000,000. be_indexer sits out words, because it cannot ask for two values of one field at once.

Also measured: time to build from the prepared file, the most memory while building, size on disk, time from starting to open to the first answer in a new process with the file already in the system's cache, and memory after answering every item once.

Not raced yet: changing one wish of many.

## Answers

Every program must find the same wishes for every item, or there are no results for that test. The plain check says what is right.

## Timing

- One item at a time, on one thread. The Go runtime gets one processor and Java its serial collector, so that garbage collection is paid for in the time measured.
- Items are given as strings and numbers. Making the program's own item from them is timed. The time ends when the program's own set or list of wishes is complete.
- Elasticsearch is a server, so its time includes a request on the same machine, and it can use more than one thread for its own work. The table says so.
- Each program answers every item of a test in turn. The programs take turns, in a new order each round. There are 3 rounds to warm up, or 20 for Java, and then at least 10 that count. A program that needs more than 10 seconds for a round gets 3 to warm up and 5 that count.
- An item's time is its median over the rounds. A test's result is the median and the 95th percentile of its items. Tests are never averaged into one number.
- Runs on the Mac are for development. Only runs on a quiet machine of its own are results.

## Log

- 2026-12-25: first version.
- 2026-12-25: a round of Lucene Monitor can take most of a minute, so slow programs get fewer rounds, but more than the first version gave them. Each round still runs hundreds of thousands of queries, so Java's compiler has long finished.
- 2026-12-25: settings chosen on the first 40 items with 70,000 wishes. Lucene Monitor gets the presearcher with four passes, which was up to 20 times as fast as the default. Elasticsearch lists the wishes with an aggregation, which was 3 times as fast as hits.
