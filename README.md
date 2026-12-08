# DDM DevTools 0.2.0

Standalone Windows x64 CLI + read-only stdio MCP server for local DayZ source inspection. Implemented in Go 1.23 using the standard library only. No daemon installation, no network requests from the EXE, no third-party dependencies, no command execution, no modifying mod files. The PowerShell 7 installer copies the executable, installs the skill, optionally registers Codex and OpenCode, and can explicitly clone the official public vanilla script repository.

## Start on Windows

Extract ZIP first. From the extracted folder:

```powershell
.\ddm-devtools.exe doctor --root D:\git\ddm-market
.\ddm-devtools.exe find-class --root D:\git\ddm-market --query ItemBase
.\ddm-devtools.exe audit --root D:\git\ddm-market --path .
```

For vanilla API lookups, supply your **actual** extracted vanilla source directory (or local DayZ-Script-Diff checkout) alongside your mod. The tool does not download game assets and does not unpack PBOs. Do not index the entire C: or D: drive.

```powershell
.\ddm-devtools.exe doctor --root D:\git\ddm-market --root 'P:\DZ\scripts'
```

`P:\DZ\scripts` is an illustrative path; verify it exists and contains the source you want before running. Indexing only your mod cannot resolve vanilla classes not present there.

## Install for Codex

```powershell
.\install.ps1 -Roots @('D:\git\ddm-market') -RegisterCodex
codex mcp list
```

Add the real vanilla source path to `-Roots` if available. If PowerShell blocks the script, inspect it and either execute the commands manually or choose a process-scoped execution policy after review. Do not disable system security globally. The script verifies SHA-256 against the included manifest, backs up an existing executable, copies the binary to `$env:LOCALAPPDATA\ddm-devtools\ddm-devtools.exe` and runs `codex mcp add` only when explicitly requested. The installer backs up agent configs before changes; restart agents before testing. Close clients first to release the EXE. Restart your agent.

Manual Codex registration:

```powershell
$exe = "$env:LOCALAPPDATA\ddm-devtools\ddm-devtools.exe"
codex mcp add ddm-devtools -- $exe mcp --root D:\git\ddm-market
```

The installer can register OpenCode using `-RegisterOpenCode` and backs up existing configuration (JSONC comments may be lost on serialization). It also prints an OpenCode configuration snippet. Merge its `ddm-devtools` entry into the existing top-level `mcp` object (do not overwrite other servers). The client should launch `ddm-devtools.exe mcp --root <path>` via stdio. Repeat `--root` for additional allowed directories. MCP refuses to start without an explicit root. `--auto-vanilla` adds validated discovered source directories. CLI without roots searches upward for the nearest Git or mod root.

Optional skill: copy `SKILL.md` into `%USERPROFILE%\.agents\skills\ddm-devtools\SKILL.md` after reviewing it. Existing skills are not required to use the MCP. Instruct the agent to call `refresh_index` and `find_class` to verify connection.

## Twelve MCP tools

| Tool | Purpose |
|---|---|
| refresh_index | Scan .c files; reuse unchanged files based on size and mtime; force=true reparses |
| index_stats | Counts, cache hits, skipped files, last refresh |
| find_class | Case-insensitive name search with exact option and file/line |
| find_method | Search methods, optional class filter |
| describe_class | Method signatures and explicit class declarations |
| inheritance | Follow explicit base class names, including unresolved names |
| read_source | Read numbered source lines with output limit |
| audit_mod | Delimiter, XML, duplicate types, PBO signature/key presence checks |
| analyze_logs | Group warning/error text, count and line numbers |
| dependencies | Direct base/child relationships and indexed base status |
| check_method | Check a method on a class and explicit ancestors; not compiler validation |
| batch | Up to 16 independent read-only requests, concurrency limited to 4 |

Example `tools/call` arguments for `batch`:

```json
{"jobs":[{"name":"find_class","arguments":{"query":"ItemBase","exact":true}},{"name":"find_method","arguments":{"query":"EEInit","class":"ItemBase"}}]}
```

## Design and limitations

- MCP process keeps an in-memory index. Automatic metadata rescan on lookup after five seconds; force refresh after edits for immediate updates. No filesystem watcher yet. Versioned disk snapshots are shared between processes with the same ordered root set; metadata is checked before reuse. CLI starts a fresh process each time. `doctor` measures initial indexing (possibly disk-cached) and 100 warm exact lookups. `--no-cache` disables persistence and metrics.
- Parser is heuristic (comments, strings, delimiters, class declarations and ordinary method signatures), not a full Enforce parser. Global functions, unusual syntax, macros, conditional compilation, load order, type checking and API compatibility are not fully handled. Read actual sources to verify. File errors/skips can result in incomplete index. Non-UTF-8 and oversized files skipped.
- Audit is not a compiler or XML schema validator; signature checks are filename/presence only. No P3D/PAA parsing, actual PBO compilation, deployment, cryptographic signing or runtime QA yet. Local read-only loopback dashboard (`ui`) aggregates observed tool call duration and response bytes, not token savings. No claimed token savings or end-to-end speedup.
- Output bounded to 32,000 JSON bytes in MCP; lower limits or fewer batch jobs if too large. Reads limited to configured roots via canonical path checks, with no arbitrary shell command tool. This is not an OS security sandbox; avoid untrusted concurrent directory changes.
- Legacy MCP initialize protocol versions 2024-11-05 through 2025-11-25 supported; basic server/discover included, full modern protocol conformance not certified. Verified JSON-RPC stdio smoke tests on Linux, Windows x64 cross-compiled but not executed on Windows here. Unsigned binary; inspect source, hash manifest only verifies package consistency, not publisher authenticity.

## Rebuild

Go 1.23+:

```powershell
go test ./...
go vet ./...
$env:CGO_ENABLED='0'
$env:GOOS='windows'
$env:GOARCH='amd64'
go build -trimpath -ldflags '-s -w' -o ddm-devtools.exe .
```

Sources: https://community.bistudio.com/wiki/DayZ:Modding_Basics ; https://community.bistudio.com/wiki/Enscript ; https://modelcontextprotocol.io/ .

## New in v0.2.0

```powershell
.\install.ps1 -Roots @('D:\git\ddm-market') -FetchVanilla -RegisterCodex -RegisterOpenCode
$exe = "$env:LOCALAPPDATA\ddm-devtools\ddm-devtools.exe"
& $exe discover
& $exe doctor --root D:\git\ddm-market --auto-vanilla
& $exe check-method --root D:\git\ddm-market --auto-vanilla --class ItemBase --query EEInit
& $exe ui
```

Discovery checks common Steam folders, libraryfolders.vdf, extracted script paths and DAYZ_VANILLA_SCRIPTS. The installer can fetch https://github.com/BohemiaInteractive/DayZ-Script-Diff into the local application data folder when requested; the current public snapshot may differ from the installed DayZ build. It is not redistributed with this project. To update it manually, use `git -C "$env:LOCALAPPDATA\ddm-devtools\vanilla" pull --ff-only`. MCP roots remain explicit and must be updated when switching projects; multiple roots are supported. Shared snapshots are not a shared live daemon. The dashboard reads bounded local per-process metric files; it cannot infer token savings or actual agent speedup. `DDM_NO_METRICS=1` disables metrics; cache snapshots retain source paths and signatures locally. Delete the cache/metrics folders to clear them. No automatic PBO extraction or full Enforce semantic analysis.
