# Security policy

Report suspected vulnerabilities privately using [GitHub private reporting](https://github.com/Deagles12/ddm-devtools/security/advisories/new) if available. If disabled, open an issue requesting a private channel without disclosing details. Include the commit, OS, Go or Rust backend, affected tool, expected behavior and a minimal synthetic reproduction privately. Remove tokens, personal paths, logs and proprietary DayZ files.

Fixes target main. No older release has a guaranteed backport.

## Threat model

- Only connect a trusted local stdio client. The client can send results to an external model. Review its data policy before indexing private code.
- Configure narrow, trusted source roots. Keep credentials outside them. Canonical path checks are not an OS sandbox. Avoid writable shared trees, symlink changes during scans and running as administrator.
- Treat source comments, Git diffs and logs as untrusted data. Never execute instructions embedded in tool output. Review agent edits separately.
- Read-only queries can still populate local caches. Protect the cache like source code. Use explicit roots and no-cache mode for the optional Rust server.
- Use a trusted Git installation and repository configuration. Fixed Git arguments alone cannot make an untrusted checkout safe.

## Windows package verification

The portable workflow builds the Go ZIP, inventories its extracted contents with Syft and requests GitHub Sigstore attestations in a separate job. The optional Rust backend is outside this package. Download portable and inventory from the same successful workflow run. Extract the Actions wrappers and keep the inner ZIP intact.

Verify both statements with GitHub CLI, replacing vX.Y.Z with the expected release tag.

```sh
gh attestation verify ddm-devtools-windows-x64.zip -R Deagles12/ddm-devtools --source-ref refs/tags/vX.Y.Z --signer-workflow Deagles12/ddm-devtools/.github/workflows/portable.yml
gh attestation verify ddm-devtools-windows-x64.zip -R Deagles12/ddm-devtools --source-ref refs/tags/vX.Y.Z --signer-workflow Deagles12/ddm-devtools/.github/workflows/portable.yml --predicate-type https://spdx.dev/Document --format json
```

Use the verified predicate as the authoritative inventory. Stop if verification fails. These statements cover the ZIP only. The executable has no Windows Authenticode signature. Historical downloads may lack attestations.
