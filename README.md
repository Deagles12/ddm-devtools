# DDM DevTools

**Local DayZ source intelligence for mod developers and AI coding agents.**

The default installation uses Go. An [opt-in Rust MCP server](#try-the-rust-mcp-server) is available from the main branch, with all 25 MCP tools running natively in explicit-root, no-cache mode.

[![Go](https://img.shields.io/badge/Go-1.23%2B-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
![Platform](https://img.shields.io/badge/Windows-x64-2563EB?style=flat-square)
![MCP](https://img.shields.io/badge/MCP-25%20tools-475569?style=flat-square)
![Version](https://img.shields.io/badge/version-0.5.0--dev-64748B?style=flat-square)
![CI](https://github.com/Deagles12/ddm-devtools/actions/workflows/ci.yml/badge.svg?branch=main)

[Quick start](#quick-start) · [What it does](#what-it-does) · [Performance](#performance) · [MCP tools](#mcp-tools) · [CLI](#cli-reference) · [Changelog](CHANGELOG.md)

DDM DevTools gives Codex, OpenCode and other local MCP clients access to indexed DayZ Enforce Script sources. Instead of repeatedly searching entire mod and vanilla trees, an agent can retrieve relevant declarations, signatures, source snippets, references and diagnostics as compact JSON.

The default build is a standalone Go executable with no third-party Go dependencies. Neither implementation requires an LLM, API key or cloud service. Project access is read-only.

> **Development preview:** 0.5.0-dev is the current development preview, including the semantic engine and context-efficiency improvements. It is not a stable release.

## What it does

| Task | How DDM DevTools helps |
| --- | --- |
| Find an unfamiliar API | Search classes and methods, including fuzzy spelling suggestions. |
| Understand a feature | Retrieve ranked source context, signatures and references in one bounded request. |
| Check a call | Inspect inherited declarations, argument counts and possible receiver types. |
| Modify an existing API | Trace explicit inheritance and review changed declarations against Git HEAD. |
| Diagnose a script error | Correlate log locations with indexed source and show ambiguous matches. |
| Prepare a mod release | Check XML, package layout, Workshop metadata and signing-file presence. |
| Inspect assets | Audit quoted local resource paths and flag case collisions. |

For example, ask your coding agent:

> Find the correct DayZ API for changing item quantity. Verify its signature in vanilla source, inspect the mod's existing usage, and check potential regressions before editing.

The agent can use `get_context`, `search_symbols`, `check_call`, `read_source` and `impact_analysis` instead of repeatedly scanning the same files. It must still verify its findings against the real source and compiler.

## What's new in 0.5.0-dev

| Capability | 0.3.1 | 0.5.0-dev |
| --- | --- | --- |
| MCP tools | 15 | **25 (+66.7%)** |
| Concurrent MCP calls | 1 | **Up to 4** |
| Source parsing workers | 1 | **Up to 4** |
| Changed-file indexing | Reparse changed files, rebuild lookup maps | Update affected symbol buckets |
| Index refresh | Queries wait behind the scan | Queries may use the last published index |
| Context discovery | Separate search and read calls | Ranked, deduplicated, byte-budgeted context with bounded graph neighbors and method slices |
| Symbol search | Exact and substring | Trigram-filtered exact, prefix, substring, fuzzy and paginated |
| Git review | Not available | Changed-script checks and declaration diffs |
| Runtime diagnostics | Group log messages | Source-correlated error frames |
| Asset inspection | Basic packaging audit | Quoted local asset paths and case collisions |
| MCP cancellation | Not available | Bounded pending queue and cooperative cancellation |
| Benchmarking | Basic doctor timings | Repeated single/parallel scans and response sizes |

The new version is designed to reduce redundant tool calls and unnecessary context, improve API discovery, and avoid blocking all readers during indexing. Four workers are a concurrency limit, not proof of a fourfold speedup.

**Verification:** the optimized source revision [`f307c07`](https://github.com/Deagles12/ddm-devtools/commit/f307c077f7a17091e39297c8ec8e0fe43f0e02f1) passed [CI](https://github.com/Deagles12/ddm-devtools/actions/runs/48617352394): Windows/Linux tests, vet and build, plus Linux race detection. See the live CI badge for the current revision.

## Try the Rust MCP server

From the repository root, with a current stable Rust toolchain installed:

```powershell
cargo build --release --locked --manifest-path rust/Cargo.toml
.\rust\target\release\ddm-core.exe mcp --root .\examples --no-cache
```

For your MCP client, use the absolute executable path and replace `examples` with your local mod sources. Repeat `--root` to include other source directories. This mode does not need a Go companion. Keep the default Go build for the installer, daemon, persistent cache, automatic root discovery and other CLI commands. See the [Rust setup and compatibility guide](rust/README.md).

## Quick start

### Portable Windows x64 preview

Extract the entire archive. Compare its SHA-256 with the release checksum before running. No Go installation is required to run the binary.

```powershell
.\ddm-devtools.exe search-symbols --root .\examples --query GetQuantity
# Optional: install and register with Codex/OpenCode CLIs found on PATH.
.\install.ps1 -Roots @('D:\git\my-dayz-mod') -RegisterInstalled
```

Use PowerShell 7. Registration writes client settings; omit the switch for CLI + skill only. OpenCode configuration is serialized as JSON (comments are not preserved); use manual registration for customized JSONC. To package from source, run `./portable.ps1` with Go installed. The archive includes Go notices, not vanilla game assets or a new license for the project's code.

### 1. Install from source

Requirements: Windows x64, Go 1.23+, PowerShell 7, Git and a local DayZ mod source directory.

```powershell
git clone https://github.com/Deagles12/ddm-devtools.git
cd ddm-devtools
git switch main

$root = 'D:\git\my-dayz-mod' # Replace with your actual directory
.\build.ps1 -Install -Roots @($root) -FetchVanilla -RegisterCodex -RegisterOpenCode
```

Use only the registration switches for clients you have installed. Omit both if you only need the CLI.

The script runs tests and vet, builds a Windows x64 executable, generates and verifies its SHA-256 manifest, installs the binary and agent skill, and backs up existing client configuration before registration. Close clients and stop any daemon before upgrading.

`-FetchVanilla` clones the official [DayZ-Script-Diff](https://github.com/BohemiaInteractive/DayZ-Script-Diff) repository if not already present. It requires network access; the snapshot may differ from your installed game version. It does not extract PBOs.

### 2. Verify your installation

```powershell
$exe = "$env:LOCALAPPDATA\ddm-devtools\ddm-devtools.exe"

& $exe --version
& $exe discover
& $exe doctor --root $root --auto-vanilla
```

If you already have extracted vanilla scripts, use another explicit root instead:

```powershell
& $exe doctor --root $root --root 'P:\DZ\scripts'
```

The path is an example; verify your actual extracted source directory. You can also set `DAYZ_VANILLA_SCRIPTS` and use `--auto-vanilla`.

### 3. Connect your coding agent

Restart your client after installation. Codex users can check registration with `codex mcp list`. The installer prints an OpenCode configuration entry using your actual paths.

<details>
<summary>Manual Codex registration</summary>

```powershell
codex mcp add ddm-devtools "--" $exe mcp --root $root --auto-vanilla
```

</details>

<details>
<summary>Manual OpenCode configuration</summary>

Merge this entry into your existing top-level `mcp` object. Replace the paths; retain other servers.

```json
{
  "mcp": {
    "ddm-devtools": {
      "type": "local",
      "command": [
        "C:\\Users\\YOUR_USER\\AppData\\Local\\ddm-devtools\\ddm-devtools.exe",
        "mcp",
        "--root",
        "D:\\git\\my-dayz-mod",
        "--auto-vanilla"
      ],
      "enabled": true
    }
  }
}
```

The installer backs up OpenCode configuration before serializing it; JSONC comments may be lost.

</details>

The installed [agent skill](SKILL.md) explains tool selection, verification and mandatory release checks. It is copied to `%USERPROFILE%\.agents\skills\ddm-devtools\SKILL.md`.

## Everyday usage

All inspection commands return JSON. Examples below assume `$exe` and `$root` from Quick start.

### Find relevant code

```powershell
& $exe get-context --root $root --auto-vanilla --query "ItemBase GetQuantity" --budget-bytes 6000
& $exe search-symbols --root $root --auto-vanilla --query GetQuantaty --kind method --limit 10
```

Fuzzy search can suggest `GetQuantity` for a misspelled identifier. Suggestions are not proof that an API exists in the installed game version. Verify the signature and source. For another page, pass `--offset` equal to `next_offset`; pagination remains stable while the index is unchanged.

### Review code changes

```powershell
& $exe index --root $root --auto-vanilla
& $exe impact-analysis --root $root --auto-vanilla --class ItemBase --query EEInit
& $exe review-diff --root $root --auto-vanilla --path .
& $exe validate-changed --root $root --auto-vanilla --path .
```

`review_diff` compares current working-tree declarations with Git HEAD, including new and deleted scripts. It reports removed and added signatures plus lexical reference candidates. It does not separately compare staged content or prove source compatibility.

### Diagnose and prepare a release

```powershell
& $exe diagnose-log --root $root --auto-vanilla --path 'logs\script.log'
& $exe validate-enforce --root $root --auto-vanilla --path .
& $exe asset-audit --root $root --path . --prefix 'MyAddon'
```

For a packaged mod, run `release-check` against the actual distribution directory and provide the owner-confirmed Workshop ID:

```powershell
& $exe release-check --root $dist --path . --workshop-id $workshopId
```

Set `$dist` to your release directory and `$workshopId` to the confirmed existing item ID first. Log files and assets must be within configured roots; the asset prefix must be the actual virtual PBO prefix.

The preflight never claims release readiness without external evidence. Build, cryptographic signing verification, runtime QA and publication remain `NOT_TESTED` when not performed by official tools.

## Performance

### Go vs. Rust on Windows

Median of three alternating runs on the same Windows PC, using 1,200 synthetic files (12,000 classes and 24,000 methods). Lower is better.

| Measure | Go | Rust | Change |
| --- | ---: | ---: | ---: |
| Cold index refresh | 901 ms | 118 ms | 7.7x faster |
| Process RSS after searching | 60.3 MiB | 31.6 MiB | 48% less |
| First symbol search after indexing | 2.41 ms | 0.88 ms | 63% less time |
| First `validate_enforce` after indexing | 2.94 ms | 2.70 ms | 8% less time |
| Exact class lookup | 0.096 ms | 0.103 ms | 7% more time |

These are tool benchmarks, not in-game FPS or production mod measurements. RSS is a snapshot, not peak memory. See the [benchmark method and earlier five-run results](rust/BENCHMARKS.md).

**Shared-prefix microbenchmark** (Windows x64, Ryzen 5 5600X, Go 1.27.4, medians of three runs; 10,000 synthetic symbols). Compared with `fb5dbe6` using the identical `optimization_test.go`, lexicon build took 25.10 vs 21.79 ms (both ~18 MB allocated). Candidate lookup including ranking took 4.62 vs 3.48 ms, with 873,272 vs 0 allocated bytes per operation. These are not full project indexing, process memory, or game FPS measurements. Run `go test -run '^$' -bench SharedPrefix -benchmem -benchtime=500ms -count=3`. MCP now emits literal operators: the JSON text for `a < b && b > c` is 16 instead of 36 bytes, not a model token count.

### Architectural improvements

- A single lexer pass supplies both declaration and reference indexing.
- Unchanged files reuse cached entries. Changed and removed files update affected lookup buckets instead of rebuilding every bucket. Persistent snapshots use independent root/hash shards; only affected shards are rewritten.
- Filesystem scans, parsing and cache writes run outside the query mutex. Up to four bounded parsing workers process changed files.
- Concurrent readers can use the last published index during a refresh. Explicit refreshes bypass the five-second automatic freshness window.
- Compatible clients can reuse daemon HTTP connections. MCP accepts up to 64 pending requests, with up to four executing at a time.
- `get_context` and `search_symbols` use compact adaptive defaults (context 2–12 KiB depending on query breadth and requested limit; symbol search starts at 3 KiB). Explicit budgets of 1,024–28,000 bytes override defaults. Context preserves signatures and prioritizes nearby source before optional references.
- Bounded in-memory ranking caches reuse repeated context and symbol queries until the source index changes. Source excerpts are always read from the current files, never cached across requests.
- Trigram postings shortlist names and relative source paths for cold context retrieval; short or broad queries fall back to a complete scan. Bounded lexical call/base neighbors fill unused result slots. Adaptive excerpts respect verified method boundaries and skip blank lines; explicit budgets preserve the original source windows. Neither graph nor slicing is a full compiler/data-flow analysis.

### Engineering targets (not benchmark results)

The following are provisional targets for selected API-research workflows, **not measured speedups, guarantees or release claims**.

| Metric | Target to evaluate |
| --- | --- |
| Tool calls per equivalent task | 30–60% fewer |
| Context transferred per equivalent task | 20–50% less |
| Full source parsing time | 1.5–3× speedup on suitable workloads |
| Incorrect or invented API usage | Lower rate; requires task-quality evaluation |

Actual end-to-end results depend on the source tree, disk, CPU, model and agent workflow. No controlled agent comparison has yet established these improvements. Response bytes are not model tokens.

### Measure on your own project

```powershell
& $exe benchmark --root $root --auto-vanilla --trials 5 --query ItemBase
```

The benchmark reports individual and median single-worker/parallel scan times, unchanged metadata-scan timings, worker count, response sizes and warm lookup times. It bypasses the daemon, persistent cache and metrics, alternates scan ordering and omits the speed ratio when source scans are not comparable.

Full scan timings include file IO, lexing and parsing, but exclude bucket publication and persistent cache writes. OS file caches are not flushed. This command measures local tooling, not LLM latency, task quality or token savings.

## MCP tools

25 read-only tools over JSON-RPC stdio. Click a group to see the complete reference.

<details open>
<summary><strong>Discovery and source context (9)</strong></summary>

| Tool | Key arguments | Purpose |
| --- | --- | --- |
| `get_context` | `query`, `path`, `limit`, `budget_bytes` | Ranked symbols, excerpts and references |
| `search_symbols` | `query`, `kind`, `class`, `path`, `limit`, `offset`, `budget_bytes` | Fuzzy and exact search with pagination |
| `project_map` | `path`, `limit` | Source inventory by root and module |
| `find_class` | `query`, `exact`, `limit` | Class locations |
| `find_method` | `query`, `class`, `exact`, `limit` | Method declarations |
| `describe_class` | `class`, `limit` | Class and method details |
| `inheritance` | `class`, `limit` | Explicit base declarations |
| `dependencies` | `class`, `limit` | Explicit base and child relationships |
| `read_source` | `path`, `from`, `to` | Numbered source excerpts |

</details>

<details>
<summary><strong>Code analysis and Git (8)</strong></summary>

| Tool | Key arguments | Purpose |
| --- | --- | --- |
| `check_method` | `class`, `query` | Find methods on classes and ancestors |
| `find_references` | `query`, `path`, `limit` | Lexical call/declaration candidates |
| `check_call` | `class`, `query`, `argc`, `argument_types`, `limit` | Advisory argument count and type spelling checks |
| `resolve_callsite` | `path`, `from`, `query`, `limit` | Receiver candidates at a source line |
| `impact_analysis` | `class`, `query`, `path`, `limit` | Explicit descendants and lexical references |
| `validate_enforce` | `path`, `limit` | Delimiters and candidate override checks |
| `validate_changed` | `path`, `limit` | Advisory checks of Git-changed scripts |
| `review_diff` | `path`, `limit` | Declaration changes against Git HEAD |

</details>

<details>
<summary><strong>Runtime, assets and release (5)</strong></summary>

| Tool | Key arguments | Purpose |
| --- | --- | --- |
| `diagnose_log` | `path`, `limit` | Match error frames to indexed source |
| `analyze_logs` | `path`, `limit` | Group repeated errors and warnings |
| `asset_audit` | `path`, `prefix`, `limit` | Check quoted local resource paths |
| `audit_mod` | `path`, `limit` | Check scripts, XML and packaging presence |
| `release_check` | `path`, `workshop_id`, `limit` | Static release preflight |

</details>

<details>
<summary><strong>Index and execution (3)</strong></summary>

| Tool | Key arguments | Purpose |
| --- | --- | --- |
| `refresh_index` | `force` | Refresh metadata; optionally reparse all sources |
| `index_stats` | None | Index coverage, cache and refresh state |
| `batch` | `jobs` | Execute up to 16 independent requests |

</details>

The complete result is limited to 32,000 serialized JSON bytes. Source reads are limited to 200 lines and an additional byte cap. Batch requests execute up to four jobs concurrently; use small batches. See [SKILL.md](SKILL.md) for the recommended agent workflow.

## CLI reference

| Commands | Purpose |
| --- | --- |
| `get-context`, `search-symbols`, `project-map` | Context and symbol discovery |
| `find-class`, `find-method`, `describe`, `read` | Source navigation |
| `inheritance`, `dependencies`, `check-method` | Class relationships |
| `find-references`, `check-call`, `resolve-callsite` | Advisory call analysis |
| `impact-analysis`, `validate-enforce`, `validate-changed`, `review-diff` | Change review |
| `diagnose-log`, `logs`, `asset-audit`, `audit`, `release-check` | Diagnostics and release checks |
| `index`, `doctor`, `discover`, `benchmark`, `--version` | Index, setup and performance |
| `mcp`, `daemon`, `ui` | Local services |

Use `--root` repeatedly for mod and vanilla source directories. Relative paths are resolved against the first root. CLI inspection commands may discover a nearby project root when no root is specified; MCP and daemon require explicit roots. Use `<command> --help` for flags.

## Architecture and local operation

```mermaid
flowchart LR
    A["MCP clients"] --> M["MCP server"]
    C["CLI"] --> E["Local engine"]
    M --> E
    M -. matching roots .-> D["Shared daemon"]
    C -. matching roots .-> D
    E --> I["Source index"]
    D --> I
    S["Mod and vanilla scripts"] --> P["Up to 4 parse workers"]
    P --> I
    I <--> K["Disk cache"]
    E --> T["Local metrics"]
    D --> T
    T --> U["Local dashboard"]
```

### Optional shared daemon

Several clients using the same ordered, resolved source roots can share a live index:

```powershell
& $exe daemon --root $root --auto-vanilla
```

Keep the terminal open. Matching clients automatically use the authenticated loopback daemon; otherwise they can use the local engine. Windows directory notifications are coalesced for 25 ms and refresh only changed script paths; directory changes, unreadable paths and notification overflow trigger full reconciliation. A healthy watcher reconciles every 30 seconds independently of edit activity; unavailable or failed watchers use 5-second polling. Start the optional daemon to benefit; standalone clients still use metadata polling. Stop the daemon with Ctrl+C and restart it after upgrades.

A refresh still scans filesystem metadata; it does not infer all changes from file events alone. After editing source, explicitly await `refresh_index` before validating. `index_stats.refresh_in_progress` reports active scanning. The cache uses file size and modification time; force a reparse if these are unreliable.

### Local dashboard

```powershell
& $exe ui
```

Open the printed loopback URL to inspect tool calls, errors, response bytes and measured tool durations. It does not estimate tokens.

<details>
<summary>Local data and configuration</summary>

| Setting | Purpose |
| --- | --- |
| `%LOCALAPPDATA%\ddm-devtools` | Default Windows runtime directory |
| `cache\` | Versioned, sharded source index snapshots |
| `metrics\` | Bounded per-process metrics |
| `daemon\` | Local endpoint and authentication information |
| `DDM_DEVTOOLS_HOME` | Override runtime directory |
| `DAYZ_VANILLA_SCRIPTS` | Specify extracted vanilla source |
| `DDM_NO_METRICS=1` | Disable metric recording |
| `--no-cache` | Disable persistent cache, metrics and daemon dispatch |

Keep daemon endpoint files private. Stop clients and the daemon before removing stored cache or metrics.

</details>

## Limitations

DDM DevTools complements official DayZ Tools and generic shell tooling. It is not a compiler, full language server or game runtime.

- **Enforce analysis is heuristic.** Simple local variables, parameters, direct fields, explicit base classes and possible implicit `this` calls are supported. Inherited fields, global function resolution, unusual shadowing, macros, native APIs, assignability and mod load order are not fully modeled. Lexical references are candidates, not resolved callers.
- **Coverage is bounded.** Unreadable, oversized or non-UTF-8 source may be skipped. Reference indexing is capped at 20,000 candidates per file. Missing results do not prove an API is absent.
- **Release checks are static.** XML checks are not full schema validation. Signing checks do not establish cryptographic validity or key identity. No automatic PBO extraction, compilation, signing, binary P3D/PAA parsing, deployment or Workshop publication is provided.
- **MCP cancellation is cooperative.** Queued requests, daemon HTTP, Git status and selected search loops support cancellation; other already-running local operations can finish silently. Full MCP protocol conformance is not certified.
- **Security:** canonical paths restrict reads to configured roots; this is not an OS sandbox. Git review invokes bounded, fixed read-only Git commands without a shell. Do not index entire drives or use concurrently modified untrusted source trees. No arbitrary shell tool or required external service is exposed.

## Development and roadmap

```powershell
go test ./...
go vet ./...
go build .
.\build.ps1
```

Linux CI also runs `go test -race ./...`. Windows x64 is the primary installer target; Linux CI does not imply a supported Linux installer. The executable is unsigned; SHA-256 manifests verify package consistency, not publisher identity.

Current priorities are deeper advisory Enforce analysis, Git regression checks, source-correlated runtime diagnostics, release preflight, asset validation and measured performance. Multi-workspace daemon and AgentForge-specific integration are not planned.

See [CHANGELOG.md](CHANGELOG.md) for implementation history and [SKILL.md](SKILL.md) for agent guidance.

## Distribution and security

See the [security policy](SECURITY.md) for private reporting, trust boundaries and Windows ZIP verification. The portable workflow produces build provenance and an SPDX inventory for manual runs and v-prefixed tags. It does not publish releases.

DDM DevTools indexes locally installed or separately obtained DayZ source files; do not include proprietary game scripts or assets in public contributions. Keep API tokens, private project paths and logs out of issues and sample configurations. The MCP server is intended for local, trusted clients. Report suspected vulnerabilities privately to the maintainer.

## Resources

[DayZ Modding Basics](https://community.bistudio.com/wiki/DayZ:Modding_Basics) · [Enforce Script](https://community.bistudio.com/wiki/Enscript) · [Official DayZ scripts](https://github.com/BohemiaInteractive/DayZ-Script-Diff) · [Model Context Protocol](https://modelcontextprotocol.io/)

---

Developed by [Deagles](https://github.com/Deagles12).
