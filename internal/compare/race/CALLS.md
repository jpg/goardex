# Calls

What each library is asked, test by test. Corrections are welcome.

| | Goardex | Legacy | Tantivy | Lucene |
|---|---|---|---|---|
| Index | `Builder` | `bleve.NewBuilder` | `writer_with_num_threads(1, …)`, then `merge` if there is more than one segment | `IndexWriter`, then `forceMerge(1)` |
| Text field | `Text`, whitespace | whitespace, no term vectors or doc values | `WithFreqs`, whitespace | `DOCS_AND_FREQS`, `WhitespaceAnalyzer` |
| Category, wiki | `Keyword` | keyword | `STRING` | `StringField` |
| Edited | `Time` | numeric, with doc values | `i64`, indexed and fast | `LongField` |
| Opened with | `Open` on the mapped file | `bleve.Open` (mapped) | `Index::open_in_dir` (mapped) | `MMapDirectory` |
| Any | `Any(title.Match.Weight(3), text.Match)` | disjunction of two match queries | `BooleanQuery` of boosted term queries | `BooleanQuery` of boosted term queries |
| All | the same with `MatchAll` | match queries with `And` | one `BooleanQuery` for each field, in another | as Tantivy |
| any10 | `Search` with `NoTotal` | `Search` (it always counts) | `TopDocs::order_by_score` | `TopScoreDocCollectorManager`, threshold 10 |
| ...total | `Search` | `Search` | `(TopDocs, Count)` | the same, threshold `Integer.MAX_VALUE` |
| Filter | `Filter` | `BooleanQuery.AddFilter` | `Must` with a constant score of 0 | `Occur.FILTER` |
| recent | `edited.From` | `NumericRangeQuery` | `RangeQuery` | `LongField.newRangeQuery` |
| decay | `rank.Product(rank.Text(), rank.Exp)` | `CustomScoreQuery` | `TopDocs::tweak_score` | `FunctionScoreQuery` with a `DoubleValuesSource` |
| newest | `Sort: edited.Descending()` | `SortBy("-edited")` | `order_by_fast_field` | `TopFieldCollectorManager` |
| count | `Count` | size 0, `Score: "none"` | `Count` | `IndexSearcher.count` |
| matches, filtered | `Matches`, then every number | size of every match, `Score: "none"`; it has no call for a set | a `Collector` that fills a `Vec` | a `Collector` that fills an `int[]` |
