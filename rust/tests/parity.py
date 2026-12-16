"""Run with python rust/tests/parity.py GO_EXE RUST_EXE."""

import argparse
from contextlib import ExitStack, contextmanager
import json
from pathlib import Path
import subprocess
import tempfile
from threading import Timer
from unittest import TestCase


@contextmanager
def server(exe, root):
    with subprocess.Popen(
        [exe, "mcp", "--root", root, "--no-cache"],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, encoding="utf-8",
    ) as proc:
        watchdog = Timer(30, proc.kill)
        watchdog.start()
        try:
            yield proc
        finally:
            watchdog.cancel()
            proc.stdin.close()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()


def request(proc, seq, method, params):
    msg = dict(jsonrpc="2.0", id=seq, method=method, params=params)
    print(json.dumps(msg), file=proc.stdin, flush=True)
    line = proc.stdout.readline()
    if not line:
        raise RuntimeError(f"{proc.args[0]} closed or timed out at {msg}")
    reply = json.loads(line)
    if reply.get("id") != seq or reply.get("jsonrpc") != "2.0" or "result" not in reply:
        raise AssertionError((msg, reply))
    return reply["result"]


def run(root, servers, sweep):
    check = TestCase()
    seq = 0

    def compare(method, params, decode=lambda result: result):
        nonlocal seq
        seq += 1
        reference, candidate = [decode(request(p, seq, method, params)) for p in servers]
        check.assertEqual(reference, candidate, f"{method} {params}")
        return reference

    def call(name, expected_error=False, **arguments):
        def decode(result):
            if expected_error is not None:
                check.assertEqual(result["isError"], expected_error, (name, result))
            item, = result["content"]
            check.assertEqual(item["type"], "text")
            if result["isError"]:
                return ("error", item["text"])
            data = json.loads(item["text"])
            if name == "index_stats":
                keys = ("files", "classes", "methods", "lookups", "reference_candidates")
                return {key: data[key] for key in keys}
            if name == "refresh_index":
                # Timing and cache counters depend on the implementation.
                return {key: data[key] for key in ("files", "classes", "methods")}
            return data

        return compare("tools/call", dict(name=name, arguments=arguments), decode)

    compare("initialize", dict(protocolVersion="2025-11-25", capabilities={},
                               clientInfo=dict(name="parity", version="1")),
            lambda r: (r["protocolVersion"], r["capabilities"]))
    for proc in servers:
        print('{"jsonrpc":"2.0","method":"notifications/initialized"}',
              file=proc.stdin, flush=True)
    catalog = compare("tools/list", {}, lambda r: sorted(r["tools"], key=lambda t: t["name"]))
    check.assertIn("find_class", [tool["name"] for tool in catalog])
    if sweep:
        check.assertEqual(len({tool["name"] for tool in catalog}), 25)
        for tool in catalog:
            name = tool["name"]
            # Keep git checks inside the disposable, non-repository fixture.
            args = {"path": str(root)} if name in ("review_diff", "validate_changed") else {}
            call(name, expected_error=None, **args)
        print(f"Matched {len(catalog)} tool responses in fresh processes")
        return
    check.assertEqual(call("find_class", query="probe", exact=True)["total"], 1)
    call("find_class", query="rob", limit=1)
    call("find_class", query="Missing", exact=True)
    check.assertEqual(call("find_method", query="Scan", exact=True)["total"], 2)
    call("find_method", query="can", limit=1)
    call("find_method", query="scan", **{"class": "ProbeChild"})
    call("find_class", expected_error=True, query="")
    call("find_method", expected_error=True)
    call("describe_class", **{"class": "Probe"})
    call("check_method", query="CanScan", **{"class": "ProbeChild"})
    call("inheritance", **{"class": "ProbeChild"})
    call("find_references", query="Scan", limit=1)
    call("find_references", expected_error=True, query="123")
    call("index_stats")
    call("refresh_index", force=True)
    call("refresh_index")
    extra = root / "New.c"
    extra.write_text("modded class Probe { void Other() { this.Scan(); } }", encoding="utf-8")
    call("refresh_index")
    check.assertEqual(call("find_class", query="Probe", exact=True)["total"], 2)
    call("find_references", query="Scan")
    extra.unlink()
    call("refresh_index")
    call("index_stats")
    call("dependencies", **{"class": "Probe"})
    call("check_call", query="Scan", argument_types=["int"], **{"class": "ProbeChild"})
    call("check_call", query="Scan", argc=0, **{"class": "Probe"})
    call("search_symbols", query="Prbe", limit=2)
    call("search_symbols", query="Scan", kind="method", budget_bytes=1024, offset=1)
    call("batch", jobs=[dict(name="find_method", arguments=dict(query="Scan")),
                        dict(name="find_class", arguments=dict(query=""))])
    call("index_stats")
    call("get_context", query="Probe", limit=1)
    call("index_stats")
    call("no_such_tool", expected_error=True)
    source = root / "Probe.c"
    call("read_source", path=str(source), **{"from": 1, "to": 3})
    call("describe_class", **{"class": "Probe"})
    source.write_text("class Replacement {\n    void Changed() {}\n}\n", encoding="utf-8")
    call("refresh_index")
    check.assertEqual(call("find_class", query="Probe", exact=True)["total"], 0)
    check.assertEqual(call("find_method", query="Changed", exact=True)["total"], 1)
    print(f"Passed {seq} MCP comparisons across {len(catalog)} advertised tools")


def concurrent(exe, root):
    # One write queues cancellation before a cold refresh can complete.
    frames = [
        dict(id="drop", method="tools/call", params=dict(name="refresh_index", arguments=dict(force=True))),
        dict(method="notifications/cancelled", params=dict(requestId="drop")),
        dict(id="ping", method="ping"),
    ]
    for i in range(16):
        frames.append(dict(id=i, method="tools/call",
                           params=dict(name="find_class", arguments=dict(query="Probe", exact=True))))
    stream = "".join(json.dumps(dict(jsonrpc="2.0", **f)) + "\n" for f in frames)
    output = subprocess.run([exe, "mcp", "--root", root, "--no-cache"], input=stream,
                            encoding="utf-8", capture_output=True, timeout=30, check=True).stdout
    replies = [json.loads(line) for line in output.splitlines()]
    check = TestCase()
    check.assertCountEqual([r["id"] for r in replies], ["ping", *range(16)])
    for reply in replies:
        if reply["id"] != "ping":
            check.assertEqual(json.loads(reply["result"]["content"][0]["text"])["total"], 1)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("go", type=Path)
    parser.add_argument("rust", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        (root / "Probe.c").write_text(
            "class Probe\n{\n    void Scan(int count) {}\n}\n", encoding="utf-8")
        (root / "Child.c").write_text(
            "class ProbeChild : Probe\n{\n    override void Scan(int count) {}\n"
            "    bool CanScan() { return true; }\n}\n", encoding="utf-8")
        for exe in (args.go, args.rust):
            concurrent(exe.resolve(), root)
        print("Concurrent calls, ping and cancellation passed")
        for sweep in (True, False):
            with ExitStack() as stack:
                servers = [stack.enter_context(server(path.resolve(), root))
                           for path in (args.go, args.rust)]
                run(root, servers, sweep)


if __name__ == "__main__":
    main()
