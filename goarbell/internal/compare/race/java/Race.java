// SPDX-License-Identifier: Apache-2.0

import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.*;
import java.util.*;
import java.util.zip.CRC32;
import org.apache.lucene.analysis.core.WhitespaceAnalyzer;
import org.apache.lucene.document.*;
import org.apache.lucene.index.Term;
import org.apache.lucene.monitor.*;
import org.apache.lucene.search.*;

/** Lucene Monitor in the race. See goengines/main.go for the arguments and the answers. */
public class Race {
  /** The JSON of the race's files: an object of strings, whole numbers and lists of strings. */
  static Map<String, List<String>> parse(String line) {
    Map<String, List<String>> out = new HashMap<>();
    int[] at = {1};
    while (line.charAt(at[0]) != '}') {
      if (line.charAt(at[0]) == ',') at[0]++;
      String name = string(line, at);
      at[0]++; // the colon
      List<String> values = new ArrayList<>();
      char c = line.charAt(at[0]);
      if (c == '[') {
        while (line.charAt(at[0]) != ']') {
          at[0]++; // the bracket or a comma
          values.add(string(line, at));
        }
        at[0]++;
      } else if (c == '"') {
        values.add(string(line, at));
      } else {
        int start = at[0];
        while (Character.isDigit(line.charAt(at[0]))) at[0]++;
        values.add(line.substring(start, at[0]));
      }
      out.put(name, values);
    }
    return out;
  }

  static String string(String s, int[] at) {
    StringBuilder b = new StringBuilder();
    for (at[0]++; ; at[0]++) {
      char c = s.charAt(at[0]);
      if (c == '"') break;
      if (c == '\\') {
        c = s.charAt(++at[0]);
        if (c == 'u') {
          c = (char) Integer.parseInt(s.substring(at[0] + 1, at[0] + 5), 16);
          at[0] += 4;
        }
      }
      b.append(c);
    }
    at[0]++;
    return b.toString();
  }

  static Query any(String field, List<String> values) {
    if (values.size() == 1) return new TermQuery(new Term(field, values.get(0)));
    BooleanQuery.Builder b = new BooleanQuery.Builder();
    for (String v : values) b.add(new TermQuery(new Term(field, v)), BooleanClause.Occur.SHOULD);
    return b.build();
  }

  static final String[] CHOICES = {"city", "brand", "contract", "seniority", "department", "category"};

  static Query query(String line) {
    Map<String, List<String>> w = parse(line);
    BooleanQuery.Builder b = new BooleanQuery.Builder();
    boolean asks = false;
    for (String f : CHOICES)
      if (w.containsKey(f)) {
        b.add(any(f, w.get(f)), BooleanClause.Occur.FILTER);
        asks = true;
      }
    if (w.containsKey("pay")) {
      b.add(
          new BooleanQuery.Builder()
              .add(LongPoint.newRangeQuery("pay", Long.parseLong(w.get("pay").get(0)), Long.MAX_VALUE), BooleanClause.Occur.SHOULD)
              .add(new TermQuery(new Term("unpaid", "yes")), BooleanClause.Occur.SHOULD)
              .build(),
          BooleanClause.Occur.FILTER);
      asks = true;
    }
    for (String word : w.getOrDefault("words", List.of())) {
      b.add(new TermQuery(new Term("text", word)), BooleanClause.Occur.FILTER);
      asks = true;
    }
    if (!asks) b.add(MatchAllDocsQuery.INSTANCE, BooleanClause.Occur.FILTER);
    if (w.containsKey("not_brand")) b.add(any("brand", w.get("not_brand")), BooleanClause.Occur.MUST_NOT);
    return b.build();
  }

  static Document document(Map<String, List<String>> item) {
    Document d = new Document();
    for (String f : CHOICES) for (String v : item.getOrDefault(f, List.of())) d.add(new StringField(f, v, Field.Store.NO));
    if (item.containsKey("text")) d.add(new TextField("text", item.get("text").get(0), Field.Store.NO));
    if (item.containsKey("pay")) d.add(new LongPoint("pay", Long.parseLong(item.get("pay").get(0))));
    else d.add(new StringField("unpaid", "yes", Field.Store.NO));
    return d;
  }

  static Monitor open(String index) throws IOException {
    MonitorConfiguration c =
        new MonitorConfiguration().setIndexPath(Path.of(index), MonitorQuerySerializer.fromParser(Race::query));
    // Four passes were the fastest of 1 to 8 over the three tests.
    return new Monitor(new WhitespaceAnalyzer(), new MultipassTermFilteredPresearcher(4), c);
  }

  public static void main(String[] args) throws IOException {
    if (args[0].equals("build")) {
      long start = System.nanoTime();
      try (Monitor m = open(args[2]);
          BufferedReader r = Files.newBufferedReader(Path.of(args[1]))) {
        List<MonitorQuery> batch = new ArrayList<>();
        int n = 0;
        for (String line; (line = r.readLine()) != null; ) {
          batch.add(new MonitorQuery(Integer.toString(n++), query(line), line, Map.of()));
          if (batch.size() == 5000) {
            m.register(batch);
            batch.clear();
          }
        }
        m.register(batch);
      }
      System.out.printf("%.2f s%n", (System.nanoTime() - start) / 1e9);
      return;
    }

    List<Map<String, List<String>>> items = new ArrayList<>();
    for (String line : Files.readAllLines(Path.of(args[2]))) items.add(parse(line));
    long before = System.nanoTime();
    Monitor m = open(args[1]);
    long opened = System.nanoTime() - before;

    PrintStream out = new PrintStream(new BufferedOutputStream(new FileOutputStream(FileDescriptor.out)), false, StandardCharsets.UTF_8);
    BufferedReader in = new BufferedReader(new InputStreamReader(System.in));
    for (String line; (line = in.readLine()) != null; ) {
      List<Map<String, List<String>>> ask = List.of();
      switch (line) {
        case "opened" -> out.println(opened);
        case "memory" -> {
          System.gc();
          out.println(Runtime.getRuntime().totalMemory() - Runtime.getRuntime().freeMemory());
        }
        case "one" -> ask = items.subList(0, 1);
        default -> ask = items;
      }
      for (Map<String, List<String>> item : ask) {
        long start = System.nanoTime();
        MatchingQueries<QueryMatch> found = m.match(document(item), QueryMatch.SIMPLE_MATCHER);
        long took = System.nanoTime() - start;
        if (!found.getErrors().isEmpty()) throw new IOException(found.getErrors().toString());
        int[] wishes = found.getMatches().stream().mapToInt(q -> Integer.parseInt(q.getQueryId())).sorted().toArray();
        CRC32 sum = new CRC32();
        for (int w : wishes) for (int i = 0; i < 32; i += 8) sum.update(w >>> i);
        out.printf("%d\t%d\t%08x\n", took, wishes.length, sum.getValue());
      }
      out.print("END\n");
      out.flush();
    }
    m.close(); // or its thread keeps the program running
  }
}
