# Trying frozen keyword filters

This branch asks whether a search can benefit from preparing its keyword lists once, and from
keeping the matches in a plain bitset until the ranker needs the document numbers. Both choices
are optional. The index on disk and the ordinary Goardex API are unchanged.

The experiment uses [Goaring's Frozen prototype](https://github.com/jpg/goaring/pull/4). The
alternate module file pins its commit. The build tag keeps the experiment out of ordinary builds.

```sh
go test -modfile=frozen.mod -tags goardex_frozen ./...
GOMAXPROCS=1 go test -modfile=frozen.mod -tags goardex_frozen -run '^$' \
  -bench '^BenchmarkFilterPlans$' -benchmem -benchtime=500ms -count=3 .
```

## Use

```go
prepared, err := ix.PrepareFilters(goardex.FrozenMasks)
if err != nil {
    return err
}
searcher := prepared.NewSearcher()
results, err := searcher.Search(ctx, request)
```

Keep the index bytes alive and unchanged. Share the prepared lists across goroutines. Give each
goroutine its own searcher and consume its results before calling Search again.

| Plan | Keyword inputs | Intermediates |
| --- | --- | --- |
| Ordinary `ix.NewSearcher()` | Look up and open on demand | Roaring |
| `CachedBitmaps` | Checked Bitmaps by term | Roaring |
| `FrozenPostings` | Checked Frozen sets by term | Roaring |
| `BitsetResults` | Look up and open on demand | Plain bitsets |
| `FrozenBitsets` | Checked Frozen sets by term | Plain bitsets |
| `FrozenMasks` | Frozen sets plus precomputed words for lists of 256 or more documents | Plain bitsets |

The caches cover keyword lists with at least two documents. Singletons stay in the dictionary.
Preparation checks the term order, list encoding, number of documents and largest document number.
It can surface damage earlier than a search would. As usual, call Verify to check the entire file.

The Frozen plan with Roaring intermediates uses Frozen.And and Frozen.Or for pairs of frozen
inputs. Mixed inputs and the ordinary scorer use Bitmap views. The bitset plans read posting
lists into reusable words, combine children there, and enumerate the surviving bits in order into
the existing ranking batches. FrozenBitsets can probe a large list directly when at most 64
candidates remain. FrozenMasks trades extra memory at open time for avoiding repeated expansion.

## Limits

This is a Search experiment for a single file of at most 65,536 documents, with an empty text
query or a flat union of ordinary word matches. It supports exact terms, document numbers,
field presence, ranges, and their Boolean combinations. Other searches, including tallies and
refinements, use the existing implementation. A temporary bitset needs at most 8 KiB. Siblings
reuse temporary storage, so nesting depth matters. Original text postings still supply term
frequencies to the BM25 scorer.

The benchmark measures a batch of three searches on 22,500 synthetic documents. It includes a
narrow filter, a broad complement and a filtered text query. It reports median and 95th percentile
time for a batch after setup. Keyword distribution, the number of results to score and the costs
outside the search engine can all change the answer.
