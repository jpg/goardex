#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Runs the race: race.py work-directory check|time|first [rounds]. See README.md."""
import json, os, random, subprocess, sys, time

W, mode = sys.argv[1], sys.argv[2]
rounds = int(sys.argv[3]) if len(sys.argv) > 3 else 10
TESTS = "any10 any10total all10total wide narrow recent decay newest count matches filtered".split()
JAVA = [f"{W}/tools/jdk/Contents/Home/bin/java" if sys.platform == "darwin" else f"{W}/tools/jdk/bin/java",
        "-Xms4g", "-Xmx4g", "-XX:+UseSerialGC", "--add-modules", "jdk.incubator.vector",
        "--enable-native-access=ALL-UNNAMED", "-cp", f"{W}/lib/*:{W}/bin/java", "Race"]
Q = os.environ.get("SEARCHES", f"{W}/data/queries.tsv")
ENGINES = {
    "goardex": [f"{W}/bin/goengines", "goardex", "serve", f"{W}/index/goardex", Q],
    "legacy": [f"{W}/bin/goengines", "legacy", "serve", f"{W}/index/legacy", Q],
    "tantivy": [f"{W}/target/release/race", "serve", f"{W}/index/tantivy", Q],
    "lucene": JAVA + ["serve", f"{W}/index/lucene", Q],
}

env = dict(os.environ, GOMAXPROCS="1")

def start(name):
    return subprocess.Popen(ENGINES[name], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, text=True, env=env)

def ask(p, test):
    p.stdin.write(test + "\n")
    p.stdin.flush()
    out = []
    while (line := p.stdout.readline()) != "END\n":
        if not line:
            raise SystemExit(f"a program stopped during {test}")
        ns, total, hits = line.rstrip("\n").split("\t")
        out.append((int(ns), int(total), [h.split(":") for h in hits.split()]))
    return out

def median(v):
    v = sorted(v)
    return (v[(len(v) - 1) // 2] + v[len(v) // 2]) / 2

def pct(v, p):
    v = sorted(v)
    return v[min(len(v) - 1, int(len(v) * p))]

if mode == "first":
    for name in list(ENGINES):
        took = []
        for _ in range(rounds + 1):
            t = time.perf_counter()
            p = start(name)
            ask(p, "one any10total")
            took.append((time.perf_counter() - t) * 1e3)
            p.kill()
            p.wait()
        print(f"{name:8} first answer {median(took[1:]):8.1f} ms")
    raise SystemExit

running = {name: start(name) for name in ENGINES}
if mode == "check":
    bad = 0
    for test in TESTS:
        a = {n: ask(p, test) for n, p in running.items()}
        wrong = 0
        same = {n: 0 for n in a if n != "goardex"}
        possible = 0
        for i in range(len(a["goardex"])):
            if test != "any10" and len({a[n][i][1] for n in a}) > 1:
                wrong += 1
                if wrong == 1:
                    print("  first difference, search", i, {n: a[n][i][1] for n in a})
            mine = {h[0] for h in a["goardex"][i][2]}
            possible += len(mine)
            for n in same:
                same[n] += len(mine & {h[0] for h in a[n][i][2]})
        bad += wrong
        print(f"{test:11} totals that differ {wrong}, shared with goardex's best:",
              {n: f"{100 * c / max(possible, 1):.1f}%" for n, c in same.items()}, flush=True)
    raise SystemExit(bad > 0)

result = {}
for test in TESTS:
    slow = {"legacy"} if test in ("matches", "decay") else set()
    taking = running
    for name, p in taking.items():
        for _ in range(20 if name == "lucene" else 0 if name in slow else 3):
            ask(p, test)
    times = {n: [] for n in taking}
    order = list(taking)
    for r in range(rounds):
        random.shuffle(order)
        for name in order:
            if r > 0 and name in slow:
                continue
            times[name].append([r[0] for r in ask(running[name], test)])
    result[test] = {n: [median(q) / 1e3 for q in zip(*t)] for n, t in times.items()}
    print(f"{test:11}" + "".join(
        f"  {n} {median(v):7.0f}/{pct(v, .95):7.0f}" for n, v in result[test].items()) + "  us, median/p95", flush=True)
json.dump(result, open(f"{W}/result.json", "w"))
