"""Regenerate the embedded protocol responses from the reference Go executable."""
import json
from pathlib import Path
import sys
import tempfile
from parity import request, server

if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp, server(Path(sys.argv[1]).resolve(), tmp) as go:
        methods = ("initialize", "server/discover", "tools/list", "ping",
                   "resources/list", "resources/templates/list", "prompts/list")
        catalog = {method: request(go, i, method, {}) for i, method in enumerate(methods)}
    dest = Path(__file__).resolve().parents[1] / "src" / "protocol.json"
    dest.write_text(json.dumps(catalog, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
