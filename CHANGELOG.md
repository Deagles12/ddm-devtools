# Changelog

## v0.2.0

- Discover common Steam library locations, DayZ Tools and extracted vanilla scripts; optional official source clone in installer.
- Versioned persistent cache shared by processes using identical ordered roots; size/mtime validation on refresh.
- CLI project root discovery, explicit MCP roots with optional discovered vanilla sources.
- Two new MCP tools: `dependencies` and `check_method` (heuristic, explicit inheritance only).
- Loopback read-only dashboard for measured MCP/CLI call duration and response bytes.
- Installer updates Codex and OpenCode, backs up configuration and installs skill. PowerShell 7 required. Close clients before upgrade.
- CI for Linux and Windows. 13 Go tests and MCP/dashboard smoke tests executed on Linux; Windows x64 build cross-compiled.

Synthetic Linux benchmark (one run each; 1000 generated source files with 20 methods each): first indexing 120.971 ms; next process's indexing 16.919 ms, 1000 cached files, zero reparses. Does not include process launch, disk cache decoding before index timing, LLM latency or token usage; not a benchmark on DayZ assets or Windows.

Not implemented: PBO unpack/build/sign, asset parsing, semantic compiler, runtime QA, shared live daemon, automatic MCP root switching, verified end-to-end token savings.
