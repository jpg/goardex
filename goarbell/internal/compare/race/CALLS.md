# Calls

What each program is asked. Corrections are welcome.

| | Goarbell | be_indexer | Lucene Monitor | Elasticsearch |
|---|---|---|---|---|
| Index | `Builder`, `WriteTo` | `BuildSegment` | `Monitor` with an index path, `register` in batches of 5,000 | One shard, bulk requests of 5,000, then a merge into one segment |
| Opened with | `Open` on the file read into memory | `OpenSegmentFile` (mapped), `NewEngine` | `Monitor`, which reads every query again | It is a server |
| One of some values | `Keyword.In` | `In` | `TermQuery`, several in a `BooleanQuery` | `terms` |
| Leave out | `Not` | `NotIn` | `MUST_NOT` | `must_not` |
| Pay, or not said | `Or(pay.From, Not(pay.Has()))` | Two conjunctions, of which one asks for `unpaid`, on an `ext_range` field | `LongPoint.newRangeQuery`, or the term `unpaid` | `range`, or no `exists` |
| Every word | `Text.Match` for each, whitespace | None: a conjunction can ask for a field once | `TermQuery` for each, `WhitespaceAnalyzer` | `term` for each, whitespace |
| Who wants it | `Match` into the same `Bitmap` | `RetrieveWithCollector` with one `DocIDCollector` | `match` with `SIMPLE_MATCHER` and `MultipassTermFilteredPresearcher(4)` | `percolate` as a filter, and a `terms` aggregation on the number, with `search.max_buckets` raised to a million |
