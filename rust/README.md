# Experimental DDM Rust core

Keep the installed Go release for normal use. The branch adds a reusable library and a paired stdio host. The [measurement report](BENCHMARKS.md) explains why this experiment is opt-in.

## Build and run on Windows

From the repository root with Go, stable Rust and Python 3 installed, run the following PowerShell commands.

```powershell
cargo build --manifest-path rust/Cargo.toml --release --locked
go build -o rust/target/release/ddm-go.exe .
rust/target/release/ddm-core.exe mcp --root .\examples --no-cache
```

Configure the client with the absolute path to `ddm-core.exe` and the same arguments. Keep the matching `ddm-go.exe` beside it. On Unix omit the executable suffixes. Returning the client to its original Go executable reverts the experiment. Existing packaging and installers are unchanged.

## Execution and compatibility

* The native route accepts `mcp` with explicit repeated `--root PATH` and `--no-cache`. Other CLI invocations including persistent cache, automatic roots and daemon configurations run the companion with the original arguments.
* Rust handles stdio framing, ping, a bounded Tokio pool (four active jobs and up to 64 pending native requests), cancellation and dispatch. Go remains authoritative for protocol negotiation, catalog and schemas. Cancelled work can finish a scan while its reply is suppressed.
* Native handlers cover `get_context`, `read_source`, `project_map`, `refresh_index`, `index_stats`, `find_class`, `find_method`, `find_references`, `describe_class`, `inheritance`, `dependencies`, `check_method`, `check_call`, `search_symbols` and compatible `batch` requests. Batch preserves result order and evaluates native children sequentially. Context queries support Unicode text and path scopes. Other search tools generally use the native route for unscoped ASCII queries. Filters such as a scoped symbol search, unknown argument shapes, unsupported jobs and other tools use Go.
* Context ranking uses the published declarations, lexical references, method boundaries and call edges. Rust reads selected files for excerpts and checks SHA-256 before trusting stored method boundaries. Edits between scans use a live line window. A missing file produces `source_unavailable`.
* The first request requiring Go analysis transfers subsequent tools to Go for the rest of that session. The private handoff passes a lookup count and a warm-up flag. Go validates roots and builds its own full snapshot. No source contents cross this channel. Metrics for files parsed, refreshes and hits are local to each engine. In-flight operations during handoff can leave lookup counts incomplete. File changes at handoff may become visible before the ordinary five-second refresh.
* This prototype retains Go for diagnostic and release workflows, persistence, watchers and other advanced tools. The default installation does not enable the experiment. Mixed workloads pay a second scan and can use more memory.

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
python -m pip install psutil
python -B rust/tests/bench.py rust/target/release/ddm-go.exe rust/target/release/ddm-core.exe
```

The benchmark accepts a separately built original Go binary as its first argument. For the recorded baseline, build commit `5d89459` separately. Only the paired Go companion requires the handoff support from this branch.
