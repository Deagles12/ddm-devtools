"""Offline DDM retrieval + answer benchmark. No dependencies, HTTP redirects or model-executed code."""
import argparse
import hashlib
import http.client
import json
import math
from pathlib import Path
import platform
import statistics
import subprocess
import sys
import tempfile
import time

FIXTURE = "class BenchCargo\n{\n    int SlotCount() { return 4; }\n}\nclass BenchBox : BenchCargo\n{\n}\n"
CASES = (("class_hit", "BenchBox", True), ("near_miss", "BenchBoxSmall", False),
         ("base_hit", "BenchCargo", True), ("prefix_only", "Bench", False))
SYSTEM = ("Answer whether the exact class queried exists in the supplied DDM lookup. "
          'Output only the JSON object {"exists":true} or {"exists":false}.')
PROTOCOL = 1


def checksum(path):
    digest = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def rpc(exe, root, query):
    # A new uncached DDM process per task makes index lifecycle explicit.
    frames = [
        {"id": 0, "method": "initialize", "params": {"protocolVersion": "2025-11-25",
         "capabilities": {}, "clientInfo": {"name": "ddm-bench", "version": "1"}}},
        {"method": "notifications/initialized"},
        {"id": 1, "method": "tools/call", "params": {"name": "find_class",
         "arguments": {"query": query, "exact": True, "limit": 3}}}]
    data = "".join(json.dumps(dict(jsonrpc="2.0", **x)) + "\n" for x in frames)
    result = subprocess.run([str(exe), "mcp", "--root", str(root), "--no-cache"], input=data,
                            capture_output=True, encoding="utf-8", check=True, timeout=30)
    answers = [json.loads(s) for s in result.stdout.splitlines()]
    reply, = [x["result"] for x in answers if x.get("id") == 1]
    if reply.get("isError") is not False:
        raise ValueError("tool_error")
    count = json.loads(reply["content"][0]["text"])["total"]
    if type(count) is not int or count < 0:
        raise ValueError("tool_schema")
    return {"query": query, "total": count}


def complete(port, model, evidence, timeout):
    # Bind destination literally: no DNS, proxy environment, redirects or credentials.
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
    try:
        body = {"model": model, "temperature": 0, "seed": 42, "max_tokens": 96, "stream": False,
                "messages": [{"role": "system", "content": SYSTEM},
                             {"role": "user", "content": json.dumps(evidence, sort_keys=True)}]}
        conn.request("POST", "/v1/chat/completions", json.dumps(body), {"Content-Type": "application/json"})
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError("http_" + str(response.status))
        raw = response.read(1048577)
        if len(raw) > 1048576:
            raise ValueError("oversize")
        return json.loads(raw)
    finally:
        conn.close()


def attempt(case, lookup, call):
    name, query, expected = case
    start = time.monotonic()
    r = dict(case=name, success=False, tool_ok=False, tokens=0)
    try:
        evidence = lookup(query)
        r["tool_ok"] = True
        r["tokens"] = None  # Failed/timeout HTTP requests may still consume tokens.
        out = call(evidence)
        n = (out.get("usage") or {}).get("total_tokens")
        if type(n) is int and n >= 0:
            r["tokens"] = n
        value = json.loads(out["choices"][0]["message"]["content"])
        r["success"] = ((evidence["total"] > 0) is expected and type(value) is dict
                        and set(value) == {"exists"} and value["exists"] is expected)
        if not r["success"]:
            r["error"] = "wrong_answer_or_retrieval"
    except (OSError, ValueError, KeyError, TypeError, IndexError, subprocess.SubprocessError,
            http.client.HTTPException) as e:
        r["error"] = str(e) if str(e).startswith("http_") and str(e)[5:].isdigit() else type(e).__name__
    r["seconds"] = time.monotonic() - start
    return r


def summarize(rows, wall):
    n = sum(r["success"] for r in rows)
    lat = sorted(r["seconds"] for r in rows)
    return {"attempts": len(rows), "successes": n, "elapsed_s": wall,
            "successful_tasks_per_hour": n * 3600 / wall if wall > 0 else None,
            "tokens_per_successful_task": sum(r["tokens"] for r in rows) / n
            if n and all(r["tokens"] is not None for r in rows) else None,
            "api_cost_usd_per_successful_task": 0 if n else None,
            "tool_call_success_rate": sum(r["tool_ok"] for r in rows) / len(rows) if rows else None,
            "latency_s_p50": statistics.median(lat) if lat else None,
            "latency_s_p95_nearest_rank": lat[math.ceil(.95*len(lat))-1] if lat else None}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    for k in ("model", "settings", "ddm", "out", "runtime"):
        p.add_argument("--" + k, required=True)
    p.add_argument("--weights", required=True, action="append", type=Path)
    p.add_argument("--port", type=int, default=8214, choices=range(1,65536), metavar="PORT")
    p.add_argument("--repeat", type=int, default=5)
    p.add_argument("--timeout", type=int, default=60)
    p.add_argument("--local-only-confirmed", action="store_true", required=True)
    a = p.parse_args()
    if not 1 <= a.repeat <= 100 or not 1 <= a.timeout <= 600:
        p.error("repeat must be 1..100, timeout 1..600")
    exe = Path(a.ddm).resolve(strict=True)
    settings = Path(a.settings).read_bytes()
    meta = {"type": "manifest", "protocol": PROTOCOL, "python": sys.version.split()[0],
            "platform": platform.platform(), "model": a.model, "repeat": a.repeat, "port": a.port,
            "timeout_s": a.timeout, "settings_sha256": hashlib.sha256(settings).hexdigest(),
            "runtime_sha256": checksum(a.runtime), "ddm_sha256": checksum(exe), "runner_sha256": checksum(__file__),
            "weights": [{"name": f.name, "sha256": checksum(f)} for f in a.weights],
            "temperature": 0, "seed": 42, "max_tokens": 96, "parallel": 1}
    gpu = subprocess.run(["nvidia-smi", "--query-gpu=name,memory.total,driver_version",
                          "--format=csv,noheader,nounits"], capture_output=True, text=True,
                         check=True, timeout=10).stdout.strip()
    if not any("RTX 3060," in line and ", 12288," in line for line in gpu.splitlines()):
        p.error("RTX 3060 12 GiB not found; do not label this a 3060 run")
    meta["gpu"] = gpu.splitlines()
    with Path(a.out).open("x", encoding="utf-8", buffering=1) as f, tempfile.TemporaryDirectory(dir=Path(a.out).resolve().parent) as tmp:
        def emit(event):
            print(json.dumps(event, sort_keys=True), file=f)
        emit(meta)
        root = Path(tmp)
        (root / "Bench.c").write_text(FIXTURE, encoding="utf-8")
        def run(c):
            return attempt(c, lambda q: rpc(exe, root, q), lambda x: complete(a.port, a.model, x, a.timeout))
        # First request is reported separately; it does not prove cold model loading.
        first = run(CASES[0])
        emit(dict(type="first_request", **first))
        if not first["tool_ok"] or first.get("error") in ("ConnectionRefusedError", "TimeoutError"):
            return 2
        start = time.monotonic()
        rows = []
        for i in range(a.repeat):
            for c in CASES:
                r = run(c)
                rows.append(r)
                emit(dict(type="attempt", repeat=i, **r))
        summary = summarize(rows, time.monotonic() - start)
        emit(dict(type="summary", **summary))
        print(json.dumps(summary))
        return 0 if summary["successes"] == len(rows) and first["success"] else 1


if __name__ == "__main__":
    sys.exit(main())
