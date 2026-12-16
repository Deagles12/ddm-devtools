# Experimental DDM Rust core

Keep the installed Go release for normal use. The repository includes a reusable Rust library and an experimental stdio host. The [measurement report](BENCHMARKS.md) explains why this experiment is opt-in.

## Build and run on Windows

From the repository root with a current stable Rust toolchain installed, run the following PowerShell commands.

```powershell
cargo build --manifest-path rust/Cargo.toml --release --locked
rust/target/release/ddm-core.exe mcp --root .\examples --no-cache
```

Configure the client with the absolute path to `ddm-core.exe` and the same arguments. The explicit-root, no-cache MCP mode runs without a Go companion. Keep the matching `ddm-go.exe` beside it only if using Go-backed CLI, daemon, automatic-root or persistent-cache modes. To build that optional companion, install Go and run `go build -o rust/target/release/ddm-go.exe .` from the repository root. On Unix omit the executable suffixes. Returning the client to its original Go executable reverts the experiment. Existing packaging and installers are unchanged.

## Execution and compatibility

* The native route accepts `mcp` with explicit repeated `--root PATH` and `--no-cache`. Other CLI invocations including persistent cache, automatic roots and daemon configurations run the companion with the original arguments.
* Rust handles stdio framing, protocol responses, cancellation and dispatch. It uses four active analysis jobs and at most 64 pending requests. Cancelled work can finish a scan while its reply is suppressed.
* All 25 advertised MCP tools have native handlers in this mode, including Enforce validation, impact and call-site analysis, mod/asset/release checks, Git review, and log diagnosis. The host embeds the Go MCP catalog; regenerate it with `python -B rust/tests/catalog.py <go-binary>` when the reference catalog changes.
* Context ranking uses declarations, lexical references, method boundaries and call edges. Rust checks SHA-256 before trusting stored method boundaries; an edit between scans uses a live line window. A missing file produces `source_unavailable`.
* Native workflows reuse a single Rust snapshot. Explicit refreshes and Git workflows that need current working-tree contents can rebuild it; no mid-session Go handoff occurs. Persistent cache, watchers and unsupported startup modes still use Go. Keep the installed Go release as the default.

## DayZ Flux and DayZ Mod Studio

A Rust consumer can depend on the `ddm-core` package by local path. Canonicalize approved directories once with `dunce::canonicalize`, preserve their order and use a fresh index when changing roots. The library needs no MCP process or Tokio runtime.

```rust
use ddm_core::Index;
use std::path::PathBuf;

fn lookup(roots: &[PathBuf]) -> Result<(), Box<dyn std::error::Error>> {
    let first = Index::build(roots)?;
    let next = Index::refresh(roots, Some(&first))?;
    let hits = next.find("Demo", false, "", false, 5)?;
    println!("{hits}");
    Ok(())
}
```

Use a blocking worker for scans and publish the new snapshot through an `Arc` after success. Rust checks canonical files before and after bounded reads, skips links and ignored directories and shares unchanged parsed files by size and modification time. Rebuilding without a prior snapshot forces fresh reads. A refresh reconstructs search tables even when metadata matches. The embedded API also offers `parser::parse` and `Index::from_classes` for in-memory declarations. File references and metadata require a filesystem scan. Neither downstream application was changed or tested here.

Rayon handles independent source reads and parsing. Serde supplies the JSON boundary. Sorted names, trigram postings and bounded edit distance preserve the existing identifier semantics. Tantivy and Tree-sitter would need separate ranking and grammar parity work. The host uses the existing MCP catalog and line protocol to preserve legacy error and cancellation behavior. It has no rmcp dependency.

## Verification

```powershell
go test ./...
go vet ./...
cargo test --locked --manifest-path rust/Cargo.toml
cargo clippy --manifest-path rust/Cargo.toml --all-targets -- -D warnings
python -B rust/tests/parity.py rust/target/release/ddm-go.exe rust/target/release/ddm-core.exe
python -B rust/tests/context.py rust/target/release/ddm-go.exe rust/target/release/ddm-core.exe
python -B rust/tests/remaining.py rust/target/release/ddm-go.exe rust/target/release/ddm-core.exe
python -m pip install psutil
python -B rust/tests/bench.py rust/target/release/ddm-go.exe rust/target/release/ddm-core.exe
```

The benchmark accepts a separately built original Go binary as its first argument. For the recorded baseline, build commit `5d89459` separately. The workflow parity test runs the Rust binary with no Go companion beside it.
