// SPDX-License-Identifier: Apache-2.0

//! Tantivy in the race. See goengines/main.go for the arguments and the answers.

use std::io::{BufRead, BufReader, BufWriter, Write};
use std::ops::Bound;
use std::time::Instant;

use tantivy::collector::{Collector, Count, SegmentCollector, TopDocs};
use tantivy::query::{BooleanQuery, BoostQuery, ConstScoreQuery, Occur, Query, RangeQuery, TermQuery};
use tantivy::schema::*;
use tantivy::tokenizer::{TextAnalyzer, WhitespaceTokenizer};
use tantivy::{DocId, Index, Order, Score, Searcher, SegmentOrdinal, SegmentReader, TantivyDocument, Term};

const ORIGIN: i64 = 1797811200000;
const RECENT: i64 = ORIGIN - 90 * 86400000;
const YEAR: f64 = 365.0 * 86400000.0;

#[derive(Clone, Copy)]
struct Fields {
    title: Field,
    text: Field,
    category: Field,
    wiki: Field,
    edited: Field,
}

fn schema() -> (Schema, Fields) {
    let mut b = Schema::builder();
    let words = TextOptions::default().set_indexing_options(
        TextFieldIndexing::default().set_tokenizer("words").set_index_option(IndexRecordOption::WithFreqs),
    );
    let f = Fields {
        title: b.add_text_field("title", words.clone()),
        text: b.add_text_field("text", words),
        category: b.add_text_field("category", STRING),
        wiki: b.add_text_field("wiki", STRING),
        edited: b.add_i64_field("edited", INDEXED | FAST),
    };
    (b.build(), f)
}

fn register(index: &Index) {
    index.tokenizers().register("words", TextAnalyzer::builder(WhitespaceTokenizer::default()).build());
}

fn build(docs: &str, out: &str) -> tantivy::Result<()> {
    std::fs::create_dir_all(out)?;
    let (schema, f) = schema();
    let index = Index::create_in_dir(out, schema)?;
    register(&index);
    // One writer thread, then one merge, so that there is one segment.
    let mut w = index.writer_with_num_threads::<TantivyDocument>(1, 2_000_000_000)?;
    for line in BufReader::with_capacity(1 << 20, std::fs::File::open(docs)?).lines() {
        let line = line?;
        let p: Vec<&str> = line.split('\t').collect();
        let mut d = TantivyDocument::default();
        d.add_i64(f.edited, p[0].parse().unwrap());
        d.add_text(f.wiki, p[1]);
        for c in p[2].split('|').filter(|c| !c.is_empty()) {
            d.add_text(f.category, c);
        }
        d.add_text(f.title, p[3]);
        d.add_text(f.text, p[4]);
        w.add_document(d)?;
    }
    w.commit()?;
    let ids = index.searchable_segment_ids()?;
    if ids.len() > 1 {
        w.merge(&ids).wait()?;
    }
    w.garbage_collect_files().wait()?;
    w.wait_merging_threads()?;
    Ok(())
}

/// Every match, in a list.
struct Matches;
struct SegmentMatches(Vec<DocId>);

impl Collector for Matches {
    type Fruit = Vec<DocId>;
    type Child = SegmentMatches;
    fn for_segment(&self, _: SegmentOrdinal, _: &SegmentReader) -> tantivy::Result<SegmentMatches> {
        Ok(SegmentMatches(Vec::new()))
    }
    fn requires_scoring(&self) -> bool {
        false
    }
    fn merge_fruits(&self, parts: Vec<Vec<DocId>>) -> tantivy::Result<Vec<DocId>> {
        Ok(parts.into_iter().next().unwrap_or_default())
    }
}

impl SegmentCollector for SegmentMatches {
    type Fruit = Vec<DocId>;
    fn collect(&mut self, doc: DocId, _: Score) {
        self.0.push(doc);
    }
    fn collect_block(&mut self, docs: &[DocId]) {
        self.0.extend_from_slice(docs);
    }
    fn harvest(self) -> Vec<DocId> {
        self.0
    }
}

fn term(field: Field, value: &str) -> Box<dyn Query> {
    Box::new(TermQuery::new(Term::from_field_text(field, value), IndexRecordOption::Basic))
}

fn word(field: Field, value: &str, boost: Score) -> Box<dyn Query> {
    let q = TermQuery::new(Term::from_field_text(field, value), IndexRecordOption::WithFreqs);
    if boost == 1.0 {
        Box::new(q)
    } else {
        Box::new(BoostQuery::new(Box::new(q), boost))
    }
}

fn answer(s: &Searcher, f: Fields, test: &str, words: &str, category: &str) -> (usize, Vec<(DocId, f64)>) {
    let mut q: Box<dyn Query> = match test {
        "newest" => Box::new(BooleanQuery::new(vec![
            (Occur::Must, term(f.wiki, "en")),
            (Occur::MustNot, term(f.category, category)),
        ])),
        "all10total" => {
            let all = |field, boost| -> Box<dyn Query> {
                Box::new(BooleanQuery::new(words.split(' ').map(|w| (Occur::Must, word(field, w, boost))).collect()))
            };
            Box::new(BooleanQuery::new(vec![(Occur::Should, all(f.title, 3.0)), (Occur::Should, all(f.text, 1.0))]))
        }
        _ => Box::new(BooleanQuery::new(
            words
                .split(' ')
                .flat_map(|w| [(Occur::Should, word(f.title, w, 3.0)), (Occur::Should, word(f.text, w, 1.0))])
                .collect(),
        )),
    };
    let filter: Option<Box<dyn Query>> = match test {
        "wide" => Some(term(f.wiki, "en")),
        "narrow" | "filtered" => Some(term(f.category, category)),
        "recent" => {
            Some(Box::new(RangeQuery::new(Bound::Included(Term::from_field_i64(f.edited, RECENT)), Bound::Unbounded)))
        }
        _ => None,
    };
    if let Some(filter) = filter {
        q = Box::new(BooleanQuery::new(vec![
            (Occur::Must, q),
            (Occur::Must, Box::new(ConstScoreQuery::new(filter, 0.0))),
        ]));
    }
    let top = TopDocs::with_limit(10);
    let scored = |hits: Vec<(Score, tantivy::DocAddress)>| hits.into_iter().map(|(s, d)| (d.doc_id, s as f64)).collect();
    match test {
        "any10" => (0, scored(s.search(&q, &top.order_by_score()).unwrap())),
        "decay" => {
            let tweak = top.tweak_score(move |r: &SegmentReader| {
                let edited = r.fast_fields().i64("edited").unwrap().first_or_default_col(0);
                move |doc: DocId, score: Score| -> f64 {
                    let age = (ORIGIN - edited.get_val(doc)).abs() as f64;
                    score as f64 * (-std::f64::consts::LN_2 * age / YEAR).exp()
                }
            });
            let (hits, n) = s.search(&q, &(tweak, Count)).unwrap();
            (n, hits.into_iter().map(|(s, d)| (d.doc_id, s)).collect())
        }
        "newest" => {
            let (hits, n) = s.search(&q, &(top.order_by_fast_field::<i64>("edited", Order::Desc), Count)).unwrap();
            (n, hits.into_iter().map(|(_, d)| (d.doc_id, 0.0)).collect())
        }
        "count" => (s.search(&q, &Count).unwrap(), vec![]),
        "matches" | "filtered" => {
            let docs = s.search(&q, &Matches).unwrap();
            let sum = docs.iter().fold(0u32, |a, &b| a.wrapping_add(b));
            (docs.len(), vec![(sum, 0.0)])
        }
        _ => {
            let (hits, n) = s.search(&q, &(top.order_by_score(), Count)).unwrap();
            (n, scored(hits))
        }
    }
}

fn main() -> tantivy::Result<()> {
    let a: Vec<String> = std::env::args().collect();
    if a[1] == "build" {
        let start = Instant::now();
        build(&a[2], &a[3])?;
        println!("built in {:.1} s", start.elapsed().as_secs_f64());
        return Ok(());
    }
    let index = Index::open_in_dir(&a[2])?;
    register(&index);
    let (_, f) = schema();
    let searcher = index.reader()?.searcher();
    assert_eq!(searcher.segment_readers().len(), 1);
    let raw = std::fs::read_to_string(&a[3])?;
    let searches: Vec<(&str, &str)> = raw.trim().lines().map(|l| l.split_once('\t').unwrap()).collect();
    let mut out = BufWriter::with_capacity(1 << 20, std::io::stdout());
    for line in std::io::stdin().lock().lines() {
        let line = line?;
        let (test, todo) = match line.strip_prefix("one ") {
            Some(t) => (t, &searches[..1]),
            None => (line.as_str(), &searches[..]),
        };
        for (words, category) in todo {
            let start = Instant::now();
            let (total, hits) = answer(&searcher, f, test, words, category);
            write!(out, "{}\t{}\t", start.elapsed().as_nanos(), total)?;
            for (d, s) in hits {
                write!(out, "{d}:{s:.4} ")?;
            }
            writeln!(out)?;
        }
        writeln!(out, "END")?;
        out.flush()?;
    }
    Ok(())
}
