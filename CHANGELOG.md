# Changelog

## 0.5.0-dev - Semantic engine (unreleased)

- Avoid a temporary candidate map, select sparse disjoint postings and reuse posting lookups at index build time.
- Preserve source operators in MCP text. Use canonical watcher roots in the incremental refresh test.
- Add portable Windows packaging, optional auto-detection of installed MCP clients and atomic OpenCode config replacement.

- Windows daemon now coalesces actual notification paths for 25 ms and reparses only affected scripts. Bounded queues, directory changes, invalid paths, read failures and notification overflow retain full reconciliation; healthy watchers reconcile every 30 seconds, degraded watchers every 5 seconds. Expose full/path refresh counts and retain skip diagnostics from the last full scan.

- Shortlist cold context candidate files through exact symbol buckets and substring trigram postings for class/method names and normalized paths; fall back for short/broad queries. Keep the original ranking and candidate counts. Omit blank lines from adaptive excerpts.

- Collect method regions and bounded lexical call edges during the existing token parse. Expand context with bounded, labeled call/inheritance neighbors without replacing direct matches. Verify live source hashes before applying method-boundary slices to adaptive context requests; explicit byte budgets retain the original excerpt behavior. The version change rebuilds old index snapshots and rejects obsolete daemon connections.

- Index symbol trigrams and length buckets incrementally. Retrieve a conservative superset of exact, substring and fuzzy candidates before applying the existing ranking; short queries retain a complete fallback. Preserve result ordering and pagination.

## Performance and reliability (unreleased)

- Batch immutable Git HEAD tree/blob reads in review_diff to reduce subprocess overhead on Windows. Bound batch size, validate object framing, preserve literal deleted paths and report Git timeout/stderr; isolate failed batches with a single per-object fallback.

- Consolidate the installed agent skill into a progressive retrieval workflow, avoiding repeated searches and retaining all mandatory release gates. Prefer small independent batches and precise API queries.

- Use adaptive byte budgets and result limits for context/symbol retrieval; explicit limits and budgets remain authoritative. Preserve declaration evidence by trimming optional reference samples and source windows progressively.
- Cache bounded context rankings and symbol candidates in memory until index changes; never cache live source excerpts across requests. CLI defaults match MCP.

- Prefer exact compound identifiers in contextual ranking and normalize relative paths once per source file.

- Extend cooperative cancellation into reference, override, impact and log analysis. Validate an exact indexed file without scanning every path; iterate logs without allocating a full line slice.

- Shard persistent cache snapshots by source root and path hash; write only dirty shards, migrate legacy snapshots on refresh, retry failed writes, and rebuild corrupt or missing shards from source.

- Cache method shapes by signature with delta-based lifetime management; reuse signature formatting and typed declaration keys.
- Maintain reverse inheritance and filename indexes incrementally for impact, dependency and log analysis. Preserve existing result ordering and ambiguity checks.
- Avoid whole-index scans for unscoped reference truncation counters.

- Allow concurrent index readers with an RWMutex and an atomic lookup counter; writers retain exclusive access.
- Reuse bounded source reads within context requests and preserve uncovered lines in partially overlapping excerpts.
- Limit fuzzy edit-distance work to a narrow band, using stack buffers for ordinary identifiers.
- Store one class per method-name bucket even with overloads; retain all overload signatures.
- Cache metric tool names, correct the dashboard version and preserve case-distinct source directories on case-sensitive systems.
- Bound leaf operations across simultaneous MCP batches and daemon requests; avoid holding a slot for the batch coordinator.
- Maintain index counts incrementally instead of traversing every class and reference bucket for statistics.
- Skip excluded directories before canonical path checks, and retry immediately after detecting a file change during parsing.
- Account for JSON row sizes incrementally in symbol and context results instead of repeatedly serializing growing result pages; retain final byte-limit checks.
- Add regression tests for these changes. No MCP tools or public schemas added.

## 0.4.0-dev (unreleased)

- Add `review_diff` MCP/CLI for bounded HEAD-to-working-tree class and method declaration differences and lexical reference candidates.

- Expand advisory callsite inference to direct fields, explicit `this.field` and possible implicit `this`, preserving local and parameter shadowing.

- Add local `benchmark` CLI with repeated single/parallel scans, metadata reuse, median timings and warm tool response bytes; no inferred LLM savings.
- Scope decision: no multi-workspace daemon or AgentForge-specific integration.

- Add bounded MCP pending requests, responsive cancellation notifications, cooperative cancellation in context/symbol discovery and Git status, and cancellation-aware daemon HTTP requests. Running non-cooperative operations may finish silently.

- Parse changed source files using up to four bounded workers with stable results; explicitly requested refreshes bypass the automatic freshness window.

- Separate refresh writer from the query mutex; keep the last published index readable during scans and cache writes, preserve watcher invalidations, and report refresh activity.

- Add ranked fuzzy `search_symbols` with class/path filters, pagination and bounded JSON pages.

- Process up to four concurrent MCP calls with a synchronized response writer, serialize metric file writes, deduplicate repeated context references and run Linux race detection in CI.
- Add `asset_audit` for quoted local asset paths with explicit PBO prefix, external-reference distinction and case-collision diagnostics.
- Add `resolve_callsite` for simple receiver-type candidates and indexed method signatures; unsupported cases remain unresolved.
- Add `impact_analysis` for transitive explicit inheritance and lexical method references; add `diagnose_log` for bounded source correlation with ambiguity reporting.
- Add `validate_changed` (fixed read-only Git status) and static `release_check`; external release evidence remains mandatory.
- Add bounded lexical `get_context` and `project_map` MCP/CLI commands.
- Reuse lexer tokens for declaration and reference indexing.
- Apply per-file deltas to affected lookup buckets, and skip bucket updates when a metadata scan finds no changes. Full filesystem scans and cache snapshot writes still occur.
- Reuse authenticated loopback HTTP connections.
- Add context ranking, output budget, scope and index replacement regression tests and a microbenchmark.


## 0.3.1

- Recognize Enforce Script `extends` inheritance as well as colon syntax. Invalidate previous cache via version bump.
- Regression coverage for multi-level inherited methods and override diagnostics using `extends`.

## 0.3.0

- Optional authenticated loopback shared index daemon per exact ordered root configuration, with local fallback.
- Windows native directory notifications, debounced metadata refresh and polling fallback.
- Persistent lexical call-reference index with per-file bounds, path filtering and truncation reporting.
- Advisory call arity, exact parameter spelling and override checks; not a compiler.
- New MCP/CLI commands, tests, skill and source build/install script.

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
