#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Runs the race. See RULES.md.

race.py work-directory build|check|first|time [rounds] [test ...]
"""
import json, os, random, re, subprocess, sys, time, urllib.request

W, mode = os.path.abspath(sys.argv[1]), sys.argv[2]
args = sys.argv[3:]
rounds = int(args.pop(0)) if args and args[0].isdigit() else 10
TESTS = [f"{t}-{n}" for n in ("70k", "1m") for t in ("choices", "pay", "words")]
tests = args or TESTS
JAVA = [os.environ.get("JAVA", "java"), "-Xmx4g", "-XX:+UseSerialGC", "--add-modules", "jdk.incubator.vector",
        "--enable-native-access=ALL-UNNAMED", "-cp", f"{W}/lib/*:{W}/bin/java", "Race"]
GO = [f"{W}/bin/goengines"]
PROGRAMS = {"goarbell": GO + ["goarbell"], "be_indexer": GO + ["be_indexer"], "plain": GO + ["plain"]}
if os.path.exists(f"{W}/bin/java"):
    PROGRAMS["lucene"] = JAVA
if os.environ.get("ELASTIC"):
    PROGRAMS["elastic"] = [sys.executable, os.path.join(os.path.dirname(__file__), "elastic.py")]
env = dict(os.environ, GOMAXPROCS="1")

def enters(name, test):
    return not (name == "be_indexer" and test.startswith("words"))

def items(test):
    return f"{W}/data/" + ("articles.items" if test.startswith("words") else "jobs.items")

def start(name, test):
    return subprocess.Popen(PROGRAMS[name] + ["serve", f"{W}/index/{name}-{test}", items(test)],
                            stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, env=env)

def ask(p, what):
    p.stdin.write(what + "\n")
    p.stdin.flush()
    out = []
    while (line := p.stdout.readline()) != "END\n":
        if not line:
            raise SystemExit(f"a program stopped during {what}")
        out.append(line.split())
    return out

def median(v):
    v = sorted(v)
    return (v[(len(v) - 1) // 2] + v[len(v) // 2]) / 2

def p95(v):
    return sorted(v)[min(len(v) - 1, int(len(v) * .95))]

def size(name, path):
    if name == "elastic":
        url = f"http://127.0.0.1:9200/{os.path.basename(path)}/_stats/store"
        return json.load(urllib.request.urlopen(url))["_all"]["total"]["store"]["size_in_bytes"]
    if os.path.isfile(path):
        return os.path.getsize(path)
    return sum(os.path.getsize(os.path.join(d, f)) for d, _, fs in os.walk(path) for f in fs)

results = {}
for test in tests:
    names = [n for n in PROGRAMS if enters(n, test)]
    if mode == "build":
        os.makedirs(f"{W}/index", exist_ok=True)
        for n in names:
            index = f"{W}/index/{n}-{test}"
            mac = sys.platform == "darwin"
            r = subprocess.run(["/usr/bin/time", "-l" if mac else "-v"] + PROGRAMS[n] + ["build", f"{W}/data/{test}.wishes", index],
                               capture_output=True, text=True, env=env)
            if r.returncode:
                sys.exit(r.stderr)
            if n == "elastic":
                peak = float("nan")  # that of the server is not known
            else:
                peak = int(re.search(r"(\d+)\s+maximum resident" if mac else r"Maximum resident.*: (\d+)", r.stderr)[1]) * (1 if mac else 1024)
            print(f"{test:12} {n:11} {r.stdout.strip():>10}  peak {peak / 1e6:7.0f} MB  size {size(n, index) / 1e6:7.1f} MB", flush=True)
    elif mode == "check":
        right = None
        for n in ["plain"] + [n for n in names if n != "plain"]:
            p = start(n, test)
            got = [a[1:] for a in ask(p, "all")]
            p.kill()
            if right is None:
                right = got
                print(f"{test}: {sum(int(a[0]) for a in got) / len(got):.0f} wishes an item, {sum(a[0] == '0' for a in got)} items without any")
            wrong = [i for i, (a, b) in enumerate(zip(right, got)) if a != b]
            print(f"  {n:11} {'agrees' if not wrong and len(got) == len(right) else f'WRONG for {len(wrong)} items, first {wrong[0]}: {got[wrong[0]]}, not {right[wrong[0]]}'}", flush=True)
    elif mode == "first":
        for n in names:
            if n == "elastic":
                continue  # it is already running
            took = []
            for _ in range(rounds + 1):
                t = time.perf_counter()
                p = start(n, test)
                ask(p, "one")
                took.append((time.perf_counter() - t) * 1e3)
                opened = int(ask(p, "opened")[0][0]) / 1e6
                p.kill()
            print(f"{test:12} {n:11} first answer {median(took[1:]):8.1f} ms, of which opening {opened:8.1f} ms", flush=True)
    elif mode == "time":
        running = {n: start(n, test) for n in names}
        times, counts, left = {n: [] for n in names}, {}, {}
        for n, p in running.items():
            t = time.perf_counter()
            ask(p, "all")
            slow = time.perf_counter() - t > 10
            counts[n] = min(5, rounds) if slow else rounds
            left[n] = 2 if slow else (19 if n in ("lucene", "elastic") else 2)
        for n, p in running.items():
            for _ in range(left[n]):
                ask(p, "all")
        for i in range(max(counts.values())):
            for n in random.sample(names, len(names)):
                if i < counts[n]:
                    times[n].append([int(a[0]) for a in ask(running[n], "all")])
        for n in names:
            each = [median(v) / 1e3 for v in zip(*times[n])]
            memory = int(ask(running[n], "memory")[0][0]) / 1e6
            rss = float("nan") if n == "elastic" else int(subprocess.run(["ps", "-o", "rss=", "-p", str(running[n].pid)], capture_output=True, text=True).stdout) / 1e3
            results[f"{test} {n}"] = dict(median=median(each), p95=p95(each), total=sum(each) / 1e3, heap=memory, rss=rss)
            print(f"{test:12} {n:11} median {median(each):10.1f} µs  p95 {p95(each):10.1f} µs  all 400 {sum(each) / 1e3:9.1f} ms  heap {memory:7.1f} MB  resident {rss:7.0f} MB", flush=True)
            running[n].kill()
if results:
    json.dump(results, open(f"{W}/times.json", "w"), indent=1)
