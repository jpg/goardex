#!/usr/bin/env python3
# SPDX-License-Identifier: Apache-2.0
"""Elasticsearch in the race. See goengines/main.go for the arguments and the answers.

It expects a server without security at localhost:9200, for this machine only.
"""
import http.client, json, os, struct, sys, time, zlib

server = http.client.HTTPConnection("127.0.0.1", 9200, timeout=600)

def send(method, path, body=None, kind="application/json"):
    server.request(method, path, body, {"Content-Type": kind})
    r = server.getresponse()
    data = r.read()
    if r.status >= 300 and not (method == "DELETE" and r.status == 404):
        sys.exit(f"{method} {path}: {r.status} {data[:2000]}")
    return data

CHOICES = ["city", "brand", "contract", "seniority", "department", "category"]
MAPPING = {
    "settings": {"number_of_shards": 1, "number_of_replicas": 0, "refresh_interval": -1, "max_result_window": 1_000_000,
                 "analysis": {"analyzer": {"default": {"type": "whitespace"}}}},
    "mappings": {"properties": {"query": {"type": "percolator"}, "n": {"type": "integer"}, "pay": {"type": "long"}, "text": {"type": "text"},
                                **{f: {"type": "keyword"} for f in CHOICES}}},
}

def query(w):
    all = [{"terms": {f: w[f]}} for f in CHOICES if f in w]
    if "pay" in w:
        all.append({"bool": {"should": [{"range": {"pay": {"gte": w["pay"]}}}, {"bool": {"must_not": {"exists": {"field": "pay"}}}}]}})
    all += [{"term": {"text": word}} for word in w.get("words", [])]
    q = {"filter": all or [{"match_all": {}}]}
    if "not_brand" in w:
        q["must_not"] = [{"terms": {"brand": w["not_brand"]}}]
    return {"bool": q}

name = os.path.basename(sys.argv[2] if sys.argv[1] == "serve" else sys.argv[3])
if sys.argv[1] == "build":
    start = time.perf_counter()
    # An aggregation can list 65,536 wishes unless told otherwise.
    send("PUT", "/_cluster/settings", '{"persistent": {"search.max_buckets": 1000000}}')
    send("DELETE", f"/{name}")
    send("PUT", f"/{name}", json.dumps(MAPPING))
    lines = []
    def flush():
        if lines and json.loads(send("POST", f"/{name}/_bulk", "\n".join(lines) + "\n", "application/x-ndjson"))["errors"]:
            sys.exit("a wish was refused")
        lines.clear()
    for n, line in enumerate(open(sys.argv[2])):
        lines += ['{"index":{}}', json.dumps({"n": n, "query": query(json.loads(line))})]
        if len(lines) == 10_000:
            flush()
    flush()
    send("POST", f"/{name}/_forcemerge?max_num_segments=1")
    send("POST", f"/{name}/_refresh")
    print(f"{time.perf_counter() - start:.2f} s")
    sys.exit()

items = [json.loads(line) for line in open(sys.argv[3])]

def ask(item):
    """Returns the nanoseconds and the wishes. An aggregation lists many matches faster than hits do."""
    start = time.perf_counter_ns()
    data = send("POST", f"/{name}/_search?request_cache=false&filter_path=aggregations", json.dumps({
        "size": 0, "query": {"constant_score": {"filter": {"percolate": {"field": "query", "document": item}}}},
        "aggs": {"wishes": {"terms": {"field": "n", "size": 1_000_000, "order": {"_key": "asc"}}}}}))
    took = time.perf_counter_ns() - start
    return took, [b["key"] for b in json.loads(data)["aggregations"]["wishes"]["buckets"]]

for line in sys.stdin:
    what = line.strip()
    if what == "opened":
        print(0)
    elif what == "memory":
        nodes = json.loads(send("GET", "/_nodes/stats/jvm"))["nodes"]
        print(sum(n["jvm"]["mem"]["heap_used_in_bytes"] for n in nodes.values()))
    else:
        for item in items[:1] if what == "one" else items:
            took, wishes = ask(item)
            print(f"{took}\t{len(wishes)}\t{zlib.crc32(struct.pack(f'<{len(wishes)}I', *wishes)):08x}")
    print("END", flush=True)
