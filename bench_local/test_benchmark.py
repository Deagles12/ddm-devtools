import http.server
import json
import os
from pathlib import Path
import tempfile
import threading
import unittest
import benchmark as b


class Tests(unittest.TestCase):
    def test_mixed(self):
        rows = [dict(success=True, tool_ok=True, tokens=3, seconds=1),
                dict(success=False, tool_ok=True, tokens=7, seconds=2),
                dict(success=False, tool_ok=False, tokens=0, seconds=3)]
        s = b.summarize(rows, 6)
        self.assertEqual((600, 10, 2/3, 3), (s["successful_tasks_per_hour"], s["tokens_per_successful_task"],
                         s["tool_call_success_rate"], s["latency_s_p95_nearest_rank"]))
        rows[1]["tokens"] = None
        self.assertIsNone(b.summarize(rows, 6)["tokens_per_successful_task"])
        self.assertIsNone(b.summarize([], 0)["api_cost_usd_per_successful_task"])

    def test_schema(self):
        def run(answer, hits=1):
            return b.attempt(b.CASES[0], lambda q: dict(total=hits),
                             lambda _: {"choices": [{"message": {"content": answer}}], "usage":{"total_tokens":9}})
        for wrong in ['{"exists":1}', 'true', 'invalid', '{"exists":true,"more":2}']:
            self.assertFalse(run(wrong)["success"])
            self.assertEqual(run(wrong)["tokens"], 9)
        self.assertFalse(run('{"exists":true}', hits=0)["success"])
        self.assertTrue(run('{"exists":true}')["success"])

    def test_tool_failure(self):
        def fail(q):
            raise ValueError("fixture")
        r = b.attempt(b.CASES[0], fail, lambda _: self.fail())
        self.assertFalse(r["tool_ok"])
        self.assertEqual(0, r["tokens"])

    def test_http(self):
        with http.server.HTTPServer(("127.0.0.1", 0), Handler) as server:
            thread = threading.Thread(target=server.serve_forever)
            thread.start()
            try:
                port = server.server_port
                self.assertEqual(b.complete(port, "local", {"total": 0}, 2), {"ok": True})
                with self.assertRaisesRegex(ValueError, "http_307"):
                    b.complete(port, "redirect", {}, 2)
            finally:
                server.shutdown()
                thread.join()

    @unittest.skipUnless(os.environ.get("DDM_BENCH_EXE"), "set DDM_BENCH_EXE to a built DDM binary")
    def test_native(self):
        with tempfile.TemporaryDirectory(dir=Path.cwd()) as d:
            root = Path(d)
            (root / "Bench.c").write_text(b.FIXTURE, encoding="utf-8")
            for _, q, expected in b.CASES:
                self.assertIs(b.rpc(Path(os.environ["DDM_BENCH_EXE"]).resolve(), root, q)["total"] > 0, expected)


class Handler(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if self.path != "/v1/chat/completions" or "Authorization" in self.headers:
            self.send_error(400)
            return
        if body["model"] == "redirect":
            self.send_response(307)
            self.send_header("Location", "/should-not-follow")
        else:
            self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"ok":true}')

    def log_message(self, *args):
        pass
