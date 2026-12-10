<h1 align="center">DDM DevTools</h1>

<p align="center">
  <strong>Local DayZ development toolkit for AI coding agents and mod developers.</strong>
</p>

<p align="center">
  <img alt="Go 1.23+" src="https://img.shields.io/badge/Go-1.23%2B-00ADD8?style=flat-square&logo=go&logoColor=white">
  <img alt="Windows x64" src="https://img.shields.io/badge/Windows-x64-2563EB?style=flat-square">
  <img alt="MCP stdio" src="https://img.shields.io/badge/MCP-stdio-475569?style=flat-square">
  <img alt="Read-only project access" src="https://img.shields.io/badge/Project%20access-read--only-15803D?style=flat-square">
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> ·
  <a href="#agent-integration">Agent Integration</a> ·
  <a href="#mcp-tool-reference">MCP Tools</a> ·
  <a href="#cli-reference">CLI</a> ·
  <a href="#limitations">Limitations</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

---

DDM DevTools is a standalone CLI and Model Context Protocol (MCP) server built for working with DayZ Enforce Script. It indexes local mod and vanilla source trees so developers and AI agents can retrieve class declarations, method signatures, inheritance and source locations without manually searching the entire codebase.

The same toolkit provides advisory source validation, Central Economy XML checks, package inspection and log analysis. It runs locally, uses only the Go standard library and does not require a cloud service or API key.

## Capabilities

| Area | What you can do |
| :--- | :--- |
| **API research** | Find classes and methods, inspect declarations, follow explicit inheritance and read numbered source lines. |
| **Code navigation** | Locate lexical call and declaration candidates, inspect base/child relationships and check inherited methods. |
| **Script validation** | Check delimiters, argument counts, exact type spelling and candidate override signatures before compilation. |
| **Mod auditing** | Inspect XML, missing or duplicate type names within a types file, and PBO signature/key file presence. |
| **Log analysis** | Group repeated errors and warnings with occurrence counts and line numbers. |
| **Index reuse** | Reuse unchanged files through a persistent cache and optionally share a live index between clients. |
| **Local diagnostics** | Inspect discovered DayZ paths, index statistics, measured tool durations and response sizes. |

## Quick start

### 1. Requirements

- Windows x64 (primary installation target).
- Go 1.23 or newer and PowerShell 7.
- Git for cloning the repository and optionally obtaining vanilla scripts.
- A local DayZ mod source directory. Codex or OpenCode is optional.

### 2. Build and install

Clone the repository using an account with access:

```powershell
git clone https://github.com/Deagles12/ddm-devtools.git
cd ddm-devtools

$root = 'D:\git\my-dayz-mod' # Replace with your actual mod directory

.\build.ps1 -Install -Roots @($root)
```

The build script runs `go test ./...` and `go vet ./...`, builds a Windows x64 executable with CGO disabled and generates a SHA-256 manifest. The installer verifies that manifest, backs up an existing executable and installs the bundled agent skill.

Installed executable:

```text
%LOCALAPPDATA%\ddm-devtools\ddm-devtools.exe
```

> Close running agents and stop any shared daemon before upgrading. Review scripts before execution; if PowerShell blocks them, use an appropriately scoped execution policy rather than weakening system-wide settings.

### 3. Verify the installation

```powershell
$exe = "$env:LOCALAPPDATA\ddm-devtools\ddm-devtools.exe"

& $exe --version
& $exe discover
& $exe doctor --root $root --auto-vanilla
```

`doctor` reports index timing, cache statistics and up to 100 warm exact lookups. It is a local diagnostic, not an end-to-end agent benchmark.

### 4. Include vanilla DayZ scripts

Indexing your mod alone cannot resolve vanilla classes that are absent from its source tree. Choose one of the following:

**Fetch the official public script snapshot** during installation:

```powershell
.\build.ps1 -Install -Roots @($root) -FetchVanilla
```

This explicitly clones [Bohemia Interactive's DayZ-Script-Diff](https://github.com/BohemiaInteractive/DayZ-Script-Diff) into the local application data directory if it is not already present. Git and network access are required for this installer option. The snapshot may differ from the installed game version.

**Use your existing extracted source** by passing an additional root:

```powershell
$vanilla = 'P:\DZ\scripts' # Example only; verify the actual path
& $exe doctor --root $root --root $vanilla
```

Alternatively, set `DAYZ_VANILLA_SCRIPTS` to an extracted scripts directory and enable `--auto-vanilla`.

The `discover` command checks common Steam libraries, DayZ Tools, extracted script locations and the local vanilla checkout. It does not unpack PBOs or download game assets.

## Agent integration

DDM DevTools exposes 25 read-only MCP tools over JSON-RPC stdio. The agent launches the executable as a local process; no remote MCP endpoint is required. Up to four independent tool requests can execute concurrently; JSON-RPC responses are serialized and matched by request ID, not arrival order.

### Codex and OpenCode

To register both clients during installation:

```powershell
.\build.ps1 -Install -Roots @($root) -FetchVanilla -RegisterCodex -RegisterOpenCode
```

Use only the registration switches for the clients you have installed. Registration includes `--auto-vanilla` and the specified roots. Existing agent configuration files are backed up before changes; OpenCode JSONC comments may be lost when its configuration is serialized.

Restart your clients after installation. For Codex, check registration with:

```powershell
codex mcp list
```

<details>
<summary><strong>Manual Codex configuration</strong></summary>

```powershell
$exe = "$env:LOCALAPPDATA\ddm-devtools\ddm-devtools.exe"
codex mcp add ddm-devtools -- $exe mcp --root $root --auto-vanilla
```

</details>

<details>
<summary><strong>Manual OpenCode configuration</strong></summary>

Merge this entry into the existing top-level `mcp` object in your OpenCode configuration. Replace the example paths with your actual paths; do not remove other servers.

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

The installer also prints a ready-to-merge configuration using the actual executable and root paths.

</details>

### Agent skill

[SKILL.md](SKILL.md) tells coding agents when to use each MCP tool, how to verify source findings and when to rely on official DayZ Tools instead.

It also includes a mandatory release preflight covering Workshop identity, fresh builds, digital signing, server files, runtime QA and publication. These are instructions for the agent, not automated build or publication features of the executable.

The installer copies the skill to:

```text
%USERPROFILE%\.agents\skills\ddm-devtools\SKILL.md
```

A skill is not required for MCP access. To verify an integration, ask the agent to call `refresh_index`, `index_stats` and `find_class` against a known class in the configured sources.

### Recommended workflow

1. Refresh the index and confirm that both mod and vanilla sources are available.
2. Locate the relevant class, inherited methods and exact source declarations.
3. Inspect references and check candidate signatures before editing.
4. After edits, refresh the index and run `validate_enforce` and `audit_mod`.
5. Use official DayZ Tools for compilation, signing and in-game verification; analyze the resulting logs.

DDM DevTools complements generic shell tools such as fastsh. It provides DayZ-specific source intelligence rather than replacing the shell, compiler or game runtime.

## MCP tool reference

All tools are read-only with respect to project files. Index refreshes and diagnostics may update local cache and metric files.

| Tool | Key arguments | Purpose |
| :--- | :--- | :--- |
| `search_symbols` | `query`, `kind`, `class`, `path`, `limit`, `offset`, `budget_bytes` | Ranked exact, prefix, substring and fuzzy symbol search with bounded pages. |
| `asset_audit` | `path`, `prefix`, `limit` | Check local quoted asset references using an explicit virtual PBO prefix; external paths remain unverified. |
| `resolve_callsite` | `path`, `from`, `query`, `limit` | Inspect calls on a source line and infer simple receiver candidates. |
| `impact_analysis` | `class`, `query`, `path`, `limit` | Trace explicit descendants and lexical method-reference candidates. |
| `diagnose_log` | `path`, `limit` | Match error frames to indexed source paths and snippets; flag ambiguous files. |
| `release_check` | `path`, `workshop_id`, `limit` | Static package preflight; unverified external checks remain NOT_TESTED. |
| `validate_changed` | `path`, `limit` | Run advisory validation on changed Enforce files in an allowed Git working tree. |
| `get_context` | `query`, `path`, `limit`, `budget_bytes` | Rank matching symbols and return bounded, deduplicated source excerpts and lexical references. |
| `project_map` | `path`, `limit` | Summarize indexed files, classes and methods by root and module. |
| `refresh_index` | `force` | Scan source files; force a full reparse if requested. |
| `index_stats` | — | Report roots, indexed files, classes, methods, references, cache and skipped files. |
| `find_class` | `query`, `exact`, `limit` | Search class names and return source locations. |
| `find_method` | `query`, `class`, `exact`, `limit` | Search method declarations with an optional class filter. |
| `describe_class` | `class`, `limit` | Inspect class declarations and method signatures. |
| `inheritance` | `class`, `limit` | Follow explicitly declared base classes. |
| `dependencies` | `class`, `limit` | Find explicit base and child relationships. |
| `check_method` | `class`, `query` | Check indexed methods on a class and its explicit ancestors. |
| `find_references` | `query`, `path`, `limit` | Find lexical call/declaration candidates, optionally within a path. |
| `check_call` | `class`, `query`, `argc`, `argument_types`, `limit` | Check candidate parameter counts and exact type spelling. |
| `read_source` | `path`, `from`, `to` | Read bounded, numbered UTF-8 source lines. |
| `validate_enforce` | `path`, `limit` | Check source delimiters and candidate override signatures. |
| `audit_mod` | `path`, `limit` | Inspect source delimiters, XML and package file presence. |
| `analyze_logs` | `path`, `limit` | Group repeated warning/error lines. |
| `batch` | `jobs` | Run up to 16 independent requests, with concurrency capped at four. |

### Example: batch related lookups

The following is the `arguments` payload for an MCP `tools/call` request targeting `batch`:

```json
{
  "jobs": [
    {
      "name": "find_class",
      "arguments": { "query": "ItemBase", "exact": true, "limit": 5 }
    },
    {
      "name": "check_method",
      "arguments": { "class": "ItemBase", "query": "EEInit" }
    }
  ]
}
```

Use narrow queries, small result limits and source line ranges. The serialized MCP tool result is capped at 32,000 bytes; reduce the limit or number of jobs if the server reports an oversized result. Source reads return at most 200 lines and have an additional output-size limit.

### Context-first agent workflow

Start broad symbol discovery with `get_context`, then verify relevant declarations with `read_source` and `check_call`. The optional `budget_bytes` is an exact serialized JSON size cap (1024–28000), not a token estimate. `project_map` summarizes workspace coverage. Search is lexical, not semantic or embedding-based.

## CLI reference

The CLI returns structured JSON for inspection commands. Each invocation starts a new process; supported commands can reuse a matching shared daemon.

```powershell
# Locate an exact class
& $exe find-class --root $root --auto-vanilla --query ItemBase --exact

# Inspect a class and its ancestors
& $exe describe --root $root --auto-vanilla --class ItemBase
& $exe inheritance --root $root --auto-vanilla --class ItemBase

# Check a method and locate references
& $exe check-method --root $root --auto-vanilla --class ItemBase --query EEInit
& $exe find-references --root $root --auto-vanilla --query EEInit

# Check a candidate call with one argument
& $exe check-call --root $root --auto-vanilla --class ItemBase --query SetHealth --argc 1

# Inspect the active mod
& $exe validate-enforce --root $root --auto-vanilla --path .
& $exe audit --root $root --path .
```

| Command | Function |
| :--- | :--- |
| `benchmark` | Compare local single-worker and parallel scan timings, metadata reuse and warm tool response sizes |
| `doctor`, `discover`, `--version` | Diagnostics, path discovery and version information |
| `index` | Refresh the source index |
| `find-class`, `find-method`, `describe` | Search and inspect declarations |
| `inheritance`, `dependencies`, `check-method` | Inspect class relationships and inherited methods |
| `find-references`, `check-call`, `validate-enforce` | Advisory reference and signature checks |
| `asset-audit` | Audit quoted asset paths against a local source tree and virtual prefix |
| `resolve-callsite` | Inspect receiver candidates and method signatures on a source line |
| `impact-analysis`, `diagnose-log` | Advisory change impact and source-correlated error diagnosis |
| `release-check`, `validate-changed` | Static release preflight and Git change validation |
| `get-context`, `project-map` | Ranked context and project inventory |
| `read`, `audit`, `logs` | Read source, audit a directory or analyze a log file |
| `mcp`, `daemon`, `ui` | Start the MCP server, shared index daemon or local dashboard |

Repeat `--root` for additional source directories. Relative file paths are resolved against the first configured root. CLI inspection commands can discover the nearest Git or mod root when no root is specified; MCP and daemon modes always require at least one explicit root.

## Architecture

```mermaid
flowchart LR
    A["Codex / OpenCode"] -->|stdio JSON-RPC| M["MCP server"]
    C["CLI"] --> E["Local engine"]
    M --> E
    M -. matching configuration .-> D["Shared daemon"]
    C -. supported calls .-> D
    E --> I["Source index"]
    D --> J["Shared live index"]
    I --> S["Local mod + vanilla scripts"]
    J --> S
    I <--> K["Persistent cache"]
    J <--> K
    E --> T["Local metrics"]
    D --> T
    T --> U["Loopback dashboard"]
```

### Source index and cache

- Indexes UTF-8 `.c` files and recognizes ordinary class/method declarations, including Enforce Script `extends` inheritance.
- Keeps lookup data in memory and stores versioned snapshots on disk.
- Reuses unchanged files based on size and modification time.
- Automatically checks index freshness on applicable lookups after five seconds. A single writer scans and parses outside the query mutex; concurrent readers may use the last published index while a refresh runs. First-time lookups wait for the initial index. `index_stats` reports `refresh_in_progress`. Explicit `refresh_index` waits for the writer; use `force: true` for a full reparse. Disk-cache serialization also runs outside the query mutex.
- Reports skipped files and truncated reference indexes rather than treating incomplete coverage as proof of a missing API.

### Optional shared daemon

Use a shared daemon when several agents or CLI processes work against the same source roots.

```powershell
& $exe daemon --root $root --auto-vanilla
```

Keep this terminal open. Compatible clients automatically use the daemon when their executable version and ordered, resolved root set match. If no matching daemon is available, calls can use the local engine instead.

On Windows, native directory notifications trigger debounced metadata refreshes; periodic polling provides a fallback. The daemon listens on authenticated loopback HTTP and cannot add source roots through its API. Stop it with Ctrl+C and restart it after binary upgrades.

### Local dashboard

```powershell
& $exe ui
```

Open the loopback URL printed in the terminal. The dashboard refreshes every five seconds and displays recorded call counts, errors, response bytes and total measured tool time. It does not estimate LLM token savings or overall agent performance.

### Local data and controls

| Setting / location | Purpose |
| :--- | :--- |
| `%LOCALAPPDATA%\ddm-devtools` | Default Windows data directory |
| `cache\` | Versioned index snapshots containing local paths and indexed declarations |
| `metrics\` | Bounded per-process metric files |
| `daemon\` | Local daemon endpoint information and authentication token |
| `DDM_DEVTOOLS_HOME` | Override the runtime data directory |
| `DAYZ_VANILLA_SCRIPTS` | Specify a vanilla source directory for discovery |
| `DDM_NO_METRICS=1` | Disable metric recording |
| `--no-cache` | Disable persistent caching, metrics and shared daemon dispatch for the invocation |

Keep daemon endpoint files private. To clear stored index or metric data, stop running clients and the daemon before removing the corresponding local directories. If you customize `DDM_DEVTOOLS_HOME`, ensure that the optional vanilla checkout can still be discovered or pass its source directory explicitly.

## Limitations

DDM DevTools is an advisory source-inspection toolkit, not an Enforce compiler.

- **Parsing:** Class and method parsing is heuristic. Macros, conditional compilation, unusual syntax, global functions, native APIs and modded load order are not fully modeled. Lexical references do not resolve receivers; exact type spelling does not establish assignability.
- **Coverage:** Oversized, unreadable and non-UTF-8 source files may be skipped. Reference indexing is capped at 20,000 candidates per file. Missing results are not proof that an API does not exist.
- **Validation:** XML checks are not schema validation. PBO signature/key checks are based on filenames and presence, not cryptographic verification or matching key identity.
- **Build and assets:** No PBO extraction, compilation, signing, P3D/PAA parsing, deployment, Workshop publishing or runtime QA is performed by the executable.
- **Security:** Reads are restricted to configured roots using canonical path checks. There is no arbitrary shell execution tool or external network request from the executable. Git change validation invokes a fixed local read-only Git status command without a shell. This is not an OS security sandbox; avoid untrusted concurrent directory changes and do not index entire drives.
- **Compatibility:** MCP initialize supports protocol versions `2024-11-05`, `2025-03-26`, `2025-06-18` and `2025-11-25`. Full MCP protocol conformance is not certified. Cancellation notifications suppress pending responses and cancel queued calls, daemon HTTP requests, Git status and cooperative context/symbol scans. Other already-running local operations may finish in the background before their worker slot is released. Up to 64 calls can be pending; excess requests receive a busy error.
- **Performance:** Cache reuse and tool timings are measurable; verified end-to-end agent acceleration and token savings have not been established.

## Development

Run the same checks configured in [GitHub Actions](.github/workflows/ci.yml):

```powershell
go test ./...
go vet ./...
go build .
```

Build the Windows x64 binary and checksum without installing:

```powershell
.\build.ps1
```

The CI workflow runs tests, vet and build on both Windows and Linux. The installer targets Windows; the presence of Linux CI does not imply a supported Linux installer.

The executable is unsigned. The generated SHA-256 manifest checks package consistency, not publisher authenticity.

| File | Responsibility |
| :--- | :--- |
| [main.go](main.go) | CLI, MCP protocol, parser, index and auditing |
| [semantic.go](semantic.go) | Lexical reference index and advisory signature checks |
| [v2.go](v2.go) | Discovery, persistent cache, dependencies and dashboard |
| [daemon.go](daemon.go) | Shared index transport and lifecycle |
| [watcher_windows.go](watcher_windows.go), [watcher_other.go](watcher_other.go) | Platform-specific directory watching and fallback |
| [build.ps1](build.ps1), [install.ps1](install.ps1) | Windows build and installation |
| [SKILL.md](SKILL.md) | Agent guidance and release preflight |

## Resources

- [Changelog](CHANGELOG.md)
- [Agent skill and release preflight](SKILL.md)
- [DayZ Modding Basics](https://community.bistudio.com/wiki/DayZ:Modding_Basics)
- [Enforce Script reference](https://community.bistudio.com/wiki/Enscript)
- [Official DayZ script repository](https://github.com/BohemiaInteractive/DayZ-Script-Diff)
- [Model Context Protocol](https://modelcontextprotocol.io/)

---

<p align="center"><strong>DDM DevTools</strong> · Developed by <a href="https://github.com/Deagles12">Deagles</a></p>

### Searching imperfect API names

Use `ddm-devtools search-symbols --root <mod> --auto-vanilla --query GetQuantaty --kind method --limit 10 --budget-bytes 4000`. Pass `--offset` equal to `next_offset` for the next page. Offsets remain stable only while the index is unchanged. Verify fuzzy matches before editing.

Changed source files are parsed with up to four workers (bounded by GOMAXPROCS). A file whose size or timestamp changes during parsing is reported as skipped and retried on a later refresh. Explicit refresh requests bypass the automatic five-second freshness window.

### Reproducible local benchmarks

Run `ddm-devtools benchmark --root <mod> --auto-vanilla --trials 5 --query ItemBase`. This command bypasses daemon, persistent cache and metrics; it reports actual per-trial and median scan times, worker count, and warm tool JSON response sizes. It alternates single/parallel ordering, omits a speed ratio when scans differ or files were skipped, and does not flush the OS file cache. It is not an agent benchmark; tool results have different content and response bytes are not token counts.

Project scope remains explicit ordered roots. Multi-workspace daemon and AgentForge-specific integration are excluded from the roadmap.

Callsite inference also recognizes simple fields declared in the enclosing class, `this.field.Method()` and possible implicit `this` calls. Inherited fields and global function resolution remain unsupported; an implicit receiver is only a candidate.

`review_diff` / `review-diff --path <repo>` compares changed Enforce class and method declarations in the working tree against a pinned Git HEAD. It reports added and removed signatures and bounded lexical reference candidates. Staged-only content, fields, globals and macro expansion are not compared. Existing HEAD is required; no Git writes or external diff drivers are used.
