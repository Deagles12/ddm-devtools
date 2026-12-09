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
2. **Build automation:** Track the release metadata in source control. Make the build script validate the expected Workshop ID for an existing item and copy `meta.cpp` beside `mod.cpp` in each fresh output package. Verify the actual output, not only the source. Check that the DayZ Tools work drive and required tools are available; do not silently substitute a random work-drive directory. Never publish a stale dist PBO. Rebuild whenever PBO contents, including localization, change.
3. **Localization:** Validate `stringtable.csv` keys, supported language headers, CSV quoting and consistent column counts, duplicate/missing keys, encoding, and the references from configs/scripts. Preserve valid existing translations. Provide real German translations for player-facing names and descriptions (product/item names may remain unchanged); do not pass English placeholder descriptions off as German. Check any other advertised translations for completeness. Do not add unsupported language columns or claim that standalone reference CSVs are loaded by DayZ. Verify the updated localization is included in the newly built PBO and, where available, test the localized client UI.
4. **Signing:** Every distributed PBO must have a matching `.bisign` and the package must supply its corresponding public `.bikey` in `Keys`. Reuse the established signing key for an existing release unless the owner explicitly approves rotation; never publish a `.biprivatekey` or private key directory. Use official DayZ signing/verification tools to validate the actual new PBO/signature/key combination. File presence alone is not cryptographic verification; `audit_mod` is only advisory.
5. **Server files and QA:** Validate supplied Central Economy XML (including unique class names and intended loot defaults), and inspect the actual release layout, including Addons, Keys, mod.cpp and meta.cpp. Run client/server smoke tests, inspect logs, and test joining with signature enforcement enabled where applicable. A successful AddonBuilder run alone is not runtime validation. Report build, localization, cryptographic verification, runtime QA and publication as separate statuses; never mark an unperformed check as passed.
6. **Publication:** Use the freshly built and verified release directory with DayZ Publisher, select the existing Workshop item for updates, and check the target ID before upload. Do not publish without the owner's authorization. After authorized publication, verify the downloaded Workshop package's ID and relevant files; confirm launcher/server recognition where possible. Record the verified item ID, build output, test results and concise changelog.
