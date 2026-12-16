"""Compare the ten workflow and diagnostic tools. Requires git on PATH."""

import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
from unittest import TestCase

from parity import request, server


def fixture(root):
    def put(name, text="fixture"):
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")
        return path

    def git(*args):
        subprocess.run(["git", "-c", "core.hooksPath=.disabled", "-c", "core.autocrlf=false",
                        "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid",
                        *args], cwd=root, check=True, stdout=subprocess.DEVNULL)

    script = "scripts/4_World/Market.c"
    git("init", "-q")
    put(script, "class Market { void Trade(string amount) {} }\n")
    removed = put("Old.c", "class Old {}\n")
    git("add", ".")
    git("commit", "--no-gpg-sign", "-qm", "Disposable fixture baseline")
    removed.unlink()
    source = put(script, """class Market {
    void Trade(int amount) {}
}
class Shop extends Market {
    override void Trade(int amount) {
        super.Trade(amount);
    }
    void Run(Market other) {
        other.Trade(3);
    }
}
""")
    put("New.c", "class Broken extends Shop {\n    override void Trade() {}\n}\n")
    log = put("script.log", """12:00:00 Null pointer exception
Function: 'Run'
File: 'MyMod/scripts/4_World/Market.c'
Line: 9
12:01:00 ERROR scripts/4_World/Missing.c:8
12:02:00 ERROR scripts/4_World/Missing.c:8
""")
    put("Models/cart.p3d")
    put("textures/cart.paa")
    put("config.cpp", r"""model = "MyMod\models\cart.p3d";
texture = "mymod/textures/CART.paa";
missing = "MyMod/textures/missing.paa";
external = "DZ/vehicles/car.p3d";
unsafe = "MyMod/../secret.paa";
// ignored = "MyMod/comment.paa";
""")
    put("bad.xml", "<root><item></root>")
    put("meta.cpp", "publishedid = 12345;")
    put("mod.cpp", 'name = "MyMod";')
    put("Addons/market.pbo")
    put("Addons/market.pbo.test.bisign")
    put("Keys/test.bikey")
    return str(source), str(log)


def run(root, source, log, servers):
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
                return {k: data[k] for k in ("files", "classes", "methods", "full_refreshes")}
            return data

        go, rust = map(decode, servers)
        check.assertEqual(go, rust, str(params))
        return go

    for force in (True, False):
        call("refresh_index", force=force)
    check.assertEqual(call("index_stats")["full_refreshes"], 2)
    path = str(root)
    trade = {"class": "Market", "query": "Trade"}
    site = {"path": source, "from": 9, "query": "Trade"}
    check.assertEqual(call("resolve_callsite", **site)["calls"][0]["receiver_type_candidate"], "Market")
    call("resolve_callsite", path=source, **{"from": 6})
    check.assertEqual(call("impact_analysis", **trade)["descendant_names"], 2)
    check.assertEqual(call("validate_enforce", path=path)["total_findings"], 1)
    events = call("diagnose_log", path=log)["events"]
    check.assertEqual(events[0]["source_status"], "matched_path_candidate")
    check.assertEqual(events[-1]["source_status"], "not_indexed")
    call("analyze_logs", path=log)
    call("analyze_logs", path=log, limit=1)
    assets = call("asset_audit", path=path, prefix="MyMod")
    check.assertEqual(assets["resolved_local"], 2)
    check.assertEqual(assets["invalid_paths"], 1)
    call("audit_mod", path=path)
    check.assertFalse(call("release_check", path=path, workshop_id="12345")["release_ready"])
    call("release_check", path=path, workshop_id="67890")

    for name in ("audit_mod", "analyze_logs", "diagnose_log", "validate_enforce"):
        call(name, error=True, path=str(root.parent))
    for name in ("review_diff", "validate_changed"):
        call(name, error=True, path=str(root / "scripts"))
    call("resolve_callsite", error=True, path=source)
    call("impact_analysis", error=True, path=str(root.parent), **trade)
    call("asset_audit", error=True, path=path, prefix="../bad")
    call("release_check", error=True, path=path, workshop_id="0")

    batch = call("batch", jobs=[
        dict(name="resolve_callsite", arguments=site),
        dict(name="impact_analysis", arguments=trade),
        dict(name="find_method", arguments=dict(query="Trade", exact=True)),
        dict(name="release_check", arguments=dict(path=path, workshop_id="0")),
    ])["results"]
    check.assertEqual(batch[2]["result"]["total"], 3)
    check.assertIn("error", batch[-1])
    check.assertEqual(call("index_stats")["full_refreshes"], 2)
    # Both Git tools explicitly refresh the working tree before inspecting it.
    check.assertEqual(call("review_diff", path=path)["checked_scripts"], 3)
    check.assertEqual(call("index_stats")["full_refreshes"], 3)
    check.assertEqual(call("validate_changed", path=path)["changed_scripts"], 3)
    check.assertEqual(call("index_stats")["full_refreshes"], 4)
    print(f"Passed {seq} workflow and diagnostic MCP comparisons")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("go", type=Path)
    parser.add_argument("rust", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as directory:
        root = Path(directory)
        source, log = fixture(root)
        with tempfile.TemporaryDirectory() as binaries:
            # No Go companion beside this binary: the native path must not launch one.
            standalone = Path(binaries) / args.rust.name
            shutil.copy2(args.rust, standalone)
            with server(args.go.resolve(), root) as go, server(standalone, root) as rust:
                run(root, source, log, (go, rust))


if __name__ == "__main__":
    main()
