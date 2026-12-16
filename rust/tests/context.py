"""Differential get_context tests. Run with python context.py GO_EXE RUST_EXE."""

import argparse
import json
from pathlib import Path
import tempfile
from unittest import TestCase

from parity import request, server


SOURCE = """class Ledger : Account
{
    void ProcessTransaction()
    {
        ValidateBalance();
        Print("Оплата <€> & café");
    }
    void ValidateBalance() {}
    void UniqueEntry()
    {
        SharedCall();
    }
    void Deposit(int amount) {}
    void Deposit(string label) {}
}
"""


def exercise(root, source, servers):
    check = TestCase()
    seq = 0

    def call(name, error=False, **arguments):
        nonlocal seq
        seq += 1
        params = dict(name=name, arguments=arguments)

        def decode(proc):
            result = request(proc, seq, "tools/call", params)
            check.assertEqual(result["isError"], error, (params, result))
            item, = result["content"]
            check.assertEqual(item["type"], "text")
            if error:
                return item["text"]
            data = json.loads(item["text"])
            if name in ("refresh_index", "index_stats"):
                return {key: data[key] for key in ("files", "classes", "methods", "full_refreshes")}
            return data

        go, rust = map(decode, servers)
        check.assertEqual(go, rust, str(params))
        return go

    def context(query, **kwargs):
        return call("get_context", query=query, **kwargs)["results"]

    def scans(expected):
        check.assertEqual(call("index_stats")["full_refreshes"], expected)

    call("find_class", query="Ledger", exact=True)
    call("refresh_index", force=True)
    call("project_map", path=str(root))
    call("read_source", path=str(source), **{"from":2,"to":6})
    call("read_source", path=str(root.parent), error=True)
    call("read_source", path=str(source), error=True, **{"from":999})
    call("read_source", path="local/Ledger.c")
    graph = context("ProcessTransaction")
    check.assertEqual(graph[0]["method"], "ProcessTransaction")
    check.assertIn(("ValidateBalance", "lexical_call_candidate"),
                   [(row.get("method"), row.get("relation")) for row in graph])
    check.assertNotIn("SharedCall", [row.get("method") for row in context("UniqueEntry")])
    context("Ledger", budget_bytes=4096)
    context("Ledger Deposit", budget_bytes=8192)
    context("Where does the ledger validate a balance before processing a transaction?")
    context("Оплата café ProcessTransaction")
    context("UnrecognizedIdentifier")
    tight = context("SharedCall")
    wide = context("SharedCall", budget_bytes=12000, limit=12)
    check.assertGreater(len(wide), len(tight))
    context("SharedCall", limit=1, budget_bytes=1024)
    context("SharedCall", path=str(root / "local"))
    context("ProcessTransaction", path=str(source))
    for args in ({}, {"query": "  "}, {"query": "a" * 2049},
                 {"query": "Ledger", "budget_bytes": 1023},
                 {"query": "Ledger", "budget_bytes": 28001},
                 {"query": "Ledger", "path": str(root.parent)}):
        call("get_context", error=True, **args)

    batch = call("batch", jobs=[
        dict(name="get_context", arguments=dict(query="ProcessTransaction")),
        dict(name="find_method", arguments=dict(query="Deposit", exact=True)),
        dict(name="describe_class", arguments={"class": "Ledger"}),
        dict(name="get_context", arguments=dict(query="Ledger", budget_bytes=8)),
    ])["results"]
    check.assertEqual(batch[0]["result"]["results"], graph)
    check.assertEqual(batch[1]["result"]["total"], 2)
    check.assertIn("error", batch[-1])
    scans(2)
    source.write_text(SOURCE.replace("SharedCall();", "SharedCall();\n        Print(999);")
                      .replace("Deposit", "CreditAccount"), encoding="utf-8")
    check.assertIn("Print(999)", str(context("UniqueEntry")))
    scans(2)
    for count, force in enumerate((False, False, True), start=3):
        call("refresh_index", force=force)
        rows = context("CreditAccount")
        check.assertEqual(rows[0]["method"], "CreditAccount")
        context("Deposit")
        scans(count)
    source.unlink()
    check.assertTrue(context("CreditAccount")[0]["source_unavailable"])
    scans(5)
    print(f"Passed {seq} MCP context comparisons")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("go", type=Path)
    parser.add_argument("rust", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        local = root / "local"
        local.mkdir()
        source = local / "Ledger.c"
        source.write_text(SOURCE, encoding="utf-8")
        (root / "Account.c").write_text("class Account {}\n", encoding="utf-8")
        for i in range(10):
            (local if i < 2 else root).joinpath(f"Store{i}.c").write_text(
                f"class Store{i} {{\n    void SharedCall() {{}}\n}}\n", encoding="utf-8")
        with server(args.go.resolve(), root) as go, server(args.rust.resolve(), root) as rust:
            exercise(root, source, (go, rust))


if __name__ == "__main__":
    main()
