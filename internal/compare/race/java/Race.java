// SPDX-License-Identifier: Apache-2.0

import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.util.*;
import org.apache.lucene.analysis.core.WhitespaceAnalyzer;
import org.apache.lucene.document.*;
import org.apache.lucene.index.*;
import org.apache.lucene.queries.function.FunctionScoreQuery;
import org.apache.lucene.search.*;
import org.apache.lucene.store.MMapDirectory;

/** Lucene in the race. See goengines/main.go for the arguments and the answers. */
public class Race {
  static final long ORIGIN = 1797811200000L, RECENT = ORIGIN - 90 * 86400000L;
  static final double YEAR = 365.0 * 86400000.0;

  static void build(String docs, String out) throws IOException {
    FieldType words = new FieldType();
    words.setTokenized(true);
    words.setIndexOptions(IndexOptions.DOCS_AND_FREQS);
    words.freeze();
    IndexWriterConfig c = new IndexWriterConfig(new WhitespaceAnalyzer()).setRAMBufferSizeMB(1900);
    try (MMapDirectory dir = new MMapDirectory(Path.of(out));
        IndexWriter w = new IndexWriter(dir, c);
        BufferedReader r = new BufferedReader(
            new InputStreamReader(new FileInputStream(docs), StandardCharsets.UTF_8), 1 << 20)) {
      for (String line; (line = r.readLine()) != null; ) {
        String[] p = line.split("\t", -1);
        Document d = new Document();
        d.add(new LongField("edited", Long.parseLong(p[0]), Field.Store.NO));
        d.add(new StringField("wiki", p[1], Field.Store.NO));
        for (String cat : p[2].split("\\|")) if (!cat.isEmpty()) d.add(new StringField("category", cat, Field.Store.NO));
        d.add(new Field("title", p[3], words));
        d.add(new Field("text", p[4], words));
        w.addDocument(d);
      }
      w.forceMerge(1);
    }
  }

  static Query word(String field, String w, float boost) {
    Query q = new TermQuery(new Term(field, w));
    return boost == 1 ? q : new BoostQuery(q, boost);
  }

  static Query all(String field, String[] words, float boost) {
    BooleanQuery.Builder b = new BooleanQuery.Builder();
    for (String w : words) b.add(word(field, w, boost), BooleanClause.Occur.MUST);
    return b.build();
  }

  /** The score, halved with every year since the edit. */
  static final class Decay extends DoubleValuesSource {
    public DoubleValues getValues(LeafReaderContext ctx, DoubleValues scores) throws IOException {
      NumericDocValues edited = DocValues.unwrapSingleton(DocValues.getSortedNumeric(ctx.reader(), "edited"));
      return new DoubleValues() {
        public double doubleValue() throws IOException {
          return scores.doubleValue() * Math.exp(-Math.log(2) * Math.abs(ORIGIN - edited.longValue()) / YEAR);
        }
        public boolean advanceExact(int doc) throws IOException {
          return edited.advanceExact(doc) && scores.advanceExact(doc);
        }
      };
    }
    public boolean needsScores() { return true; }
    public DoubleValuesSource rewrite(IndexSearcher s) { return this; }
    public int hashCode() { return 1; }
    public boolean equals(Object o) { return o instanceof Decay; }
    public String toString() { return "decay"; }
    public boolean isCacheable(LeafReaderContext ctx) { return true; }
  }

  /** Every match, in a list. */
  static final class Matches implements Collector, LeafCollector {
    int[] docs = new int[1024];
    int n;
    public LeafCollector getLeafCollector(LeafReaderContext ctx) { return this; }
    public ScoreMode scoreMode() { return ScoreMode.COMPLETE_NO_SCORES; }
    public void setScorer(Scorable s) {}
    public void collect(int doc) {
      if (n == docs.length) docs = Arrays.copyOf(docs, 2 * n);
      docs[n++] = doc;
    }
  }

  static long total;

  static Object answer(IndexSearcher s, String test, String text, String category) throws IOException {
    String[] words = text.split(" ");
    BooleanQuery.Builder b = new BooleanQuery.Builder();
    if (test.equals("newest")) {
      b.add(new TermQuery(new Term("wiki", "en")), BooleanClause.Occur.FILTER);
      b.add(new TermQuery(new Term("category", category)), BooleanClause.Occur.MUST_NOT);
    } else if (test.equals("all10total")) {
      b.add(all("title", words, 3), BooleanClause.Occur.SHOULD);
      b.add(all("text", words, 1), BooleanClause.Occur.SHOULD);
    } else {
      for (String w : words) {
        b.add(word("title", w, 3), BooleanClause.Occur.SHOULD);
        b.add(word("text", w, 1), BooleanClause.Occur.SHOULD);
      }
    }
    Query q = b.build();
    Query filter = switch (test) {
      case "wide" -> new TermQuery(new Term("wiki", "en"));
      case "narrow", "filtered" -> new TermQuery(new Term("category", category));
      case "recent" -> LongField.newRangeQuery("edited", RECENT, Long.MAX_VALUE);
      default -> null;
    };
    if (filter != null) {
      q = new BooleanQuery.Builder().add(q, BooleanClause.Occur.MUST).add(filter, BooleanClause.Occur.FILTER).build();
    }
    if (test.equals("decay")) q = new FunctionScoreQuery(q, new Decay());
    switch (test) {
      case "count":
        total = s.count(q);
        return null;
      case "matches":
      case "filtered":
        Matches m = new Matches();
        s.search(q, m);
        total = m.n;
        int sum = 0;
        for (int i = 0; i < m.n; i++) sum += m.docs[i];
        return sum;
    }
    TopDocs top;
    if (test.equals("newest")) {
      Sort sort = new Sort(LongField.newSortField("edited", true, SortedNumericSelector.Type.MAX));
      top = s.search(q, new TopFieldCollectorManager(sort, 10, null, Integer.MAX_VALUE));
    } else {
      top = s.search(q, new TopScoreDocCollectorManager(10, null, test.equals("any10") ? 10 : Integer.MAX_VALUE));
    }
    total = test.equals("any10") ? 0 : top.totalHits.value();
    return top.scoreDocs;
  }

  static String show(Object answer) {
    if (answer == null) return "";
    if (answer instanceof Integer sum) return Integer.toUnsignedString(sum) + ":0 ";
    StringBuilder o = new StringBuilder();
    for (ScoreDoc d : (ScoreDoc[]) answer) o.append(d.doc).append(':').append(d.score).append(' ');
    return o.toString();
  }

  public static void main(String[] a) throws IOException {
    if (a[0].equals("build")) {
      long start = System.nanoTime();
      build(a[1], a[2]);
      System.out.printf("built in %.1f s%n", (System.nanoTime() - start) / 1e9);
      return;
    }
    IndexSearcher.setDefaultQueryCache(null);
    DirectoryReader reader = DirectoryReader.open(new MMapDirectory(Path.of(a[1])));
    if (reader.leaves().size() != 1) throw new IllegalStateException("segments: " + reader.leaves().size());
    IndexSearcher s = new IndexSearcher(reader);
    List<String[]> searches = new ArrayList<>();
    for (String line : Files.readAllLines(Path.of(a[2]))) searches.add(line.split("\t"));
    PrintWriter out = new PrintWriter(new BufferedWriter(new OutputStreamWriter(System.out), 1 << 20));
    BufferedReader in = new BufferedReader(new InputStreamReader(System.in));
    for (String test; (test = in.readLine()) != null; ) {
      List<String[]> todo = searches;
      if (test.startsWith("one ")) {
        test = test.substring(4);
        todo = searches.subList(0, 1);
      }
      for (String[] q : todo) {
        long start = System.nanoTime();
        Object hits = answer(s, test, q[0], q[1]);
        long took = System.nanoTime() - start;
        out.println(took + "\t" + total + "\t" + show(hits));
      }
      out.println("END");
      out.flush();
    }
  }
}
