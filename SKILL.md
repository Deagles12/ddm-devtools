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
