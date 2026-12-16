"""Compare MCP latency and process-tree RSS. Requires psutil."""

import argparse
from collections import defaultdict
import json
import math
from pathlib import Path
import statistics
import tempfile
from time import perf_counter_ns

import psutil

from parity import request, server


FILES = 1200
ROUNDS = 5
SAMPLES = 40


def corpus(root):
    for file_id in range(FILES):
        (root / f"Group{file_id:04}.c").write_text("".join(
            f"class Probe{i:05}\n{{\n    void Scan{i:05}(int count) {{}}\n"
            "    bool Ready() { return true; }\n}\n"
            for i in range(file_id * 10, file_id * 10 + 10)
        ), encoding="utf-8")


def rss(pid):
    parent = psutil.Process(pid)
    return sum(p.memory_info().rss for p in [parent, *parent.children(recursive=True)]) / 2**20


def measure(exe, root, stats, reference):
    seq = 0

    def timed(label, *calls, start=None):
        nonlocal seq
        replies = []
        if start is None:
            start = perf_counter_ns()
        for name, arguments in calls:
            seq += 1
            replies.append(request(proc, seq, "tools/call", dict(name=name, arguments=arguments)))
        stats[label].append((perf_counter_ns() - start) / 1e6)
        for reply, (name, arguments) in zip(replies, calls):
            if reply["isError"]:
                raise AssertionError((name, arguments, reply))
            item, = reply["content"]
            data = json.loads(item["text"])
            if name in ("index_stats", "refresh_index"):
                data = {k: data[k] for k in ("files", "classes", "methods")}
                if data != dict(files=FILES, classes=FILES * 10, methods=FILES * 20):
                    raise AssertionError((name, data))
            elif name not in ("dependencies","get_context","validate_enforce") and not data["total"]:
                raise AssertionError((name, arguments, data))
            if item["type"] != "text":
                raise AssertionError((name, arguments, data))
            key = name, tuple(arguments.items())
            if reference.setdefault(key, data) != data:
                raise AssertionError(f"Response differs for {key}: {reference[key]} vs {data}")

    start = perf_counter_ns()
    with server(exe, root) as proc:
        timed("cold_find_ms", ("find_class", dict(query="Probe10001", exact=True)), start=start)
        for i in range(SAMPLES):
            suffix = f"{(i * 317) % (FILES * 10):05}"
            for kind, prefix in (("class", "Probe"), ("method", "Scan")):
                name = "find_" + kind
                timed(kind + "_exact_ms", (name, dict(query=prefix + suffix, exact=True)))
                timed(kind + "_substring_ms", (name, dict(query=suffix[-3:], limit=5)))
        for i in range(SAMPLES + 1):
            timed("symbols_first_ms" if not i else "symbols_warm_ms",
                  ("search_symbols", dict(query="Probe10001", limit=3)))
        stats["search_rss_mib"].append(rss(proc.pid))
        for i in range(SAMPLES + 1):
            query = f"Probe{i * 283:05}"
            timed("mixed_first_ms" if not i else "mixed_warm_ms",
                  ("describe_class", {"class": query}),
                  ("find_class", dict(query=query, exact=True)))
        stats["mixed_rss_mib"].append(rss(proc.pid))
        timed("first_stats_ms", ("index_stats", {}))
        stats["stats_rss_mib"].append(rss(proc.pid))
        timed("first_dependencies_ms", ("dependencies", {"class": "Probe10001"}))
        timed("first_context_ms", ("get_context", dict(query="Probe10001", limit=1)))
        stats["context_rss_mib"].append(rss(proc.pid))
        for i in range(SAMPLES):
            timed("post_context_find_ms", ("find_class", dict(query=f"Probe{i * 283:05}", exact=True)))

        timed("first_validation_ms", ("validate_enforce", {}))
        stats["fallback_rss_mib"].append(rss(proc.pid))

    seq = 0
    start = perf_counter_ns()
    with server(exe, root) as proc:
        timed("cold_refresh_ms", ("refresh_index", dict(force=True)), start=start)
        stats["refresh_rss_mib"].append(rss(proc.pid))


def summary(values):
    return dict(n=len(values), p50=round(statistics.median(values), 4),
                p95=round(sorted(values)[math.ceil(.95 * len(values)) - 1], 4))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("go", type=Path)
    parser.add_argument("rust", type=Path)
    args = parser.parse_args()
    stats = {key: defaultdict(list) for key in vars(args)}
    reference = {}
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        corpus(root)
        for i in range(ROUNDS):
            for key in (reversed(stats) if i % 2 else stats):
                measure(getattr(args, key).resolve(), root, stats[key], reference)
    print(json.dumps({key: {label: summary(values) for label, values in results.items()}
                      for key, results in stats.items()}, indent=2))


if __name__ == "__main__":
    main()
