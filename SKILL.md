---
name: ddm-devtools
description: Use the DDM DevTools MCP to inspect local DayZ Enforce Script classes, methods, inheritance, XML, logs and PBO packaging. Use for DayZ modding tasks with configured source roots.
---
# DDM DevTools
- Use `find_class`, `find_method`, `describe_class` and `inheritance` for local DayZ API research. Prefer exact matches when known. Use `read_source` for authoritative source lines.
- Use `batch` for up to 16 independent read-only lookups; keep limits small. Call `refresh_index` after recent edits (force=true only when needed).
- Use `audit_mod` to check delimiters, XML and presence of package signatures; it does not compile or cryptographically verify files.
- Use `analyze_logs` for grouped diagnostic hints; inspect surrounding source/log lines before diagnosing.
- The source index is heuristic and does not resolve preprocessor branches or mod load order. Never invent API signatures or claim compilation/runtime success without actual tests.
- Prefer fastsh for generic shell and filesystem operations, existing DayZ MCP for capabilities not supported here, and official DayZ Tools for actual build, signing and runtime validation.
- Respect all configured roots and sandbox restrictions. Do not use MCP to bypass permissions.
- Use `dependencies` for explicit class relationships, and `check_method` for indexed methods on a class and its ancestors. Missing results are not proof of an invalid API.
- Use `index_stats` to identify indexed roots and cache state. If vanilla is absent, ask the user to configure the official script snapshot; never expand access beyond configured roots.

- Use find_references for lexical call/declaration candidates; inspect source before assuming a resolved call.
- Use check_call with argc and optional argument_types for advisory indexed signature checks. Exact type spelling is not assignability.
- Use validate_enforce on the active mod directory after edits; findings are not compiler errors. Missing native APIs and modded load order require actual DayZ validation.
- Batch small queries and prefer exact names; do not request whole vanilla files unless needed. Do not expand configured roots automatically.
- When a shared daemon is running with matching roots, calls reuse its live index; otherwise the MCP uses a local index. Restart the daemon after upgrading the binary.

## Mandatory DayZ mod release preflight

Apply this release gate to every new or updated DayZ mod before declaring a build release-ready or publishing to Steam Workshop. These checks are mandatory, not suggestions. Treat any failed or unverified required check as a release blocker; report the exact blocker instead of claiming success.

1. **Workshop identity:** For an existing Workshop mod, verify the actual published item ID against its Steam Workshop page or the owner's confirmed record. Keep that exact nonzero decimal ID in the root `meta.cpp` (`publishedid = <actual ID>;`), alongside appropriate metadata. Never reuse another mod's ID, invent an ID, or release an existing item with `publishedid = 0` or missing metadata. A new, not-yet-published item may have no assigned ID; after initial publication, record the assigned ID in source control and ensure the published/downloaded package has the correct ID. Update the existing item rather than creating a duplicate.
2. **Build automation:** Track the release metadata in source control. Make the build script validate the expected Workshop ID for an existing item and copy `meta.cpp` beside `mod.cpp` in each fresh output package. Verify the actual output, not only the source. Check that the DayZ Tools work drive and required tools are available; do not silently substitute a random work-drive directory. Never publish a stale dist PBO. Rebuild whenever PBO contents change.
3. **Signing:** Every distributed PBO must have a matching `.bisign` and the package must supply its corresponding public `.bikey` in `Keys`. Reuse the established signing key for an existing release unless the owner explicitly approves rotation; never publish a `.biprivatekey` or private key directory. Use official DayZ signing/verification tools to validate the actual new PBO/signature/key combination. File presence alone is not cryptographic verification; `audit_mod` is only advisory.
4. **Server files and QA:** Validate supplied Central Economy XML (including unique class names and intended loot defaults), and inspect the actual release layout, including Addons, Keys, mod.cpp and meta.cpp. Run client/server smoke tests, inspect logs, and test joining with signature enforcement enabled where applicable. A successful AddonBuilder run alone is not runtime validation. Report build, cryptographic verification, runtime QA and publication as separate statuses; never mark an unperformed check as passed.
5. **Publication:** Use the freshly built and verified release directory with DayZ Publisher, select the existing Workshop item for updates, and check the target ID before upload. Do not publish without the owner's authorization. After authorized publication, verify the downloaded Workshop package's ID and relevant files; confirm launcher/server recognition where possible. Record the verified item ID, build output, test results and concise changelog.

## Context-first discovery
- Start broad code discovery with `get_context` (query with relevant identifiers; budget_bytes 4000–12000). Verify exact declarations and call compatibility with existing tools. Use `project_map` for a compact workspace inventory. The context ranking is lexical, not proof of semantic resolution.

- Before review, use `validate_changed` on an allowed Git repository root, then verify dependent callers manually. Before release, use `release_check` with the owner-confirmed Workshop ID on the actual release directory. External build, signing and runtime checks remain mandatory; do not treat NOT_TESTED as PASS.

- Before changing a class API, use `impact_analysis` with the exact class and method names; inspect lexical reference candidates instead of treating them as resolved calls. For runtime errors, use `diagnose_log` on an allowed log file, check source-revision alignment and verify ambiguous paths. A matched frame is not proof of a root cause.

- Use `resolve_callsite` with the source file and `from` line when a call's receiver type is uncertain. Treat inferred types as candidates and verify the actual declarations, especially for modded classes and unsupported expressions.

- Use `asset_audit` on the actual source directory of an addon with its explicitly known virtual PBO prefix (not a guessed prefix). External paths are not verified; use official DayZ tools for binary asset and runtime checks.

- If an exact lookup returns nothing, use `search_symbols` for spelling candidates; follow `next_offset` only when necessary and verify exact signatures before editing.

- After editing, explicitly await `refresh_index` before validating or relying on new symbols. Concurrent lookups can read the last published index while a refresh is in progress; check `index_stats.refresh_in_progress` when freshness matters.

- For `resolve_callsite`, distinguish `declared_field`, `explicit_this_field` and `implicit_this_candidate`. The last can also refer to a global function; verify before assuming member dispatch.

- Before committing API changes, use `review_diff` on the configured Git root and inspect removed signatures and lexical reference candidates. It compares HEAD to working-tree source, not a separately staged snapshot; run actual compilation and tests before declaring compatibility.
