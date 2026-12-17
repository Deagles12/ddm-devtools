---
name: ddm-devtools
description: Inspect local DayZ Enforce Script APIs, references, logs, assets and release packages using DDM DevTools MCP.
---
# DDM DevTools

## Context-efficient workflow
- Reuse evidence already in the conversation. Do not repeat identical searches or reread unchanged lines. Invalidate evidence for edited files or changed APIs.
- Known API: `find_class` or `find_method` with exact=true, limit=3–5; use `check_method` for inherited declarations or `check_call` for argument count/type spelling. Read only the relevant source lines.
- Unknown API or feature: start with `get_context` and precise identifiers. Omit budget/limit for adaptive defaults (2–12 KiB); use 2–4 KiB for small tasks, 4–6 KiB for debugging, 8–12 KiB only for broad analysis. Expand only if evidence is insufficient. Budgets are JSON bytes, not tokens. Default excerpts stay within verified method boundaries; graph relations are advisory call/base candidates. Read exact source if omitted or more detail is needed.
- No exact match: `search_symbols` for spelling suggestions (limit=3–6); follow next_offset only when needed. Missing results do not prove an API is invalid.
- Use `batch` for 2–4 independent small lookups; maximum 16 jobs. Avoid batching dependent steps or duplicating overlapping queries. Use `project_map` only when workspace layout is unknown.
- Use fastsh for ordinary shell/filesystem work, DDM DevTools for DayZ source intelligence, existing DayZ MCP for unsupported tasks and official DayZ Tools for compilation, signing and runtime QA.
- After edits, await `refresh_index` once per edit batch before relying on new symbols or validating. Force only when needed; concurrent queries can use the last published index. Check `index_stats` when freshness/coverage is uncertain. A matching daemon shares an index and refreshes changed paths on Windows; restart it after upgrades.
- Stay within configured roots; never bypass permissions or expand roots automatically. Ask the user to configure official vanilla sources if absent.

## Choose the right evidence
| Task | Tool |
|---|---|
| Exact declaration and source | find_class, find_method, describe_class, read_source |
| Class relationships | inheritance, dependencies |
| Call compatibility | check_method, check_call, resolve_callsite (path + line) |
| API change | impact_analysis (exact class/method), find_references, review_diff before commit |
| Diagnostics | validate_changed (Git root), validate_enforce (active mod), diagnose_log (frame), analyze_logs (groups) |
| Assets | asset_audit (actual addon root + confirmed virtual PBO prefix) |
| Packaging | audit_mod, release_check (actual distribution + confirmed Workshop ID) |

All source analysis is heuristic: lexical references are not resolved callers, spelling is not assignability, and mod load order, macros, native APIs and unsupported syntax are not fully modeled. Verify exact declarations and changed callers against real source/compiler. For callsites, declared_field and explicit_this_field are candidates; implicit_this_candidate may be global. For log frames, verify ambiguity and source revision before diagnosing root cause. Asset checks do not verify external/binary assets; use official tools. review_diff compares HEAD to working tree, not staged-only content. Never invent APIs or claim compilation/runtime success from static checks.

## Mandatory release gate
For every new or updated DayZ mod, all applicable checks below must pass before declaring release-ready or publishing. Report failed/unverified checks as blockers; NOT_TESTED is not PASS.

1. **Workshop identity:** Verify the existing item ID on its Workshop page or owner's confirmed record. Preserve the exact nonzero decimal publishedid in root meta.cpp; never invent/reuse another mod's ID or publish an existing item with zero/missing metadata. A new item can initially lack an ID; after first publication record its assigned ID in Git and verify the downloaded package. Update existing items, not duplicates.
2. **Build:** Track metadata in Git. Build script must validate the expected existing ID and copy meta.cpp alongside mod.cpp to each fresh distribution. Verify actual output and official DayZ work drive/tools; never substitute an arbitrary work drive or publish stale PBOs. Rebuild after PBO-content changes.
3. **Signing:** Every distributed PBO needs a matching .bisign and corresponding public .bikey in Keys. Reuse the established key unless the owner approves rotation. Never distribute .biprivatekey or private key folders. Verify the actual PBO/signature/key with official tools; file presence is not cryptographic verification.
4. **QA:** Validate supplied Central Economy XML (unique class names, intended loot defaults), inspect actual Addons, Keys, mod.cpp and meta.cpp, run client/server smoke tests, inspect logs and test joining with signature enforcement when applicable. AddonBuilder success alone is not runtime QA. Report build, cryptographic verification, runtime QA and publication separately.
5. **Publication:** Run release_check on the verified fresh distribution with the owner-confirmed ID. Use DayZ Publisher, select the existing item for updates, confirm target ID and obtain owner authorization before publishing. Afterwards verify downloaded package ID/files and launcher/server recognition where possible. Record verified ID, build output, tests and concise changelog.

For a reproducible local RTX 3060 retrieval-and-answer workload, use [bench_local](bench_local/README.md). Keep native index benchmarks, fixture validation and measured model tasks separate.
