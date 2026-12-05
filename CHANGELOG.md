# Changelog

## 0.7.0-rc.1

- Target Windows 10/11 x64. The release command produces the executable, SHA-256 manifest, build metadata and release notes.
- Require an explicit route for the installed Codex launcher. Successful Plan setup saves the account and selected model. Native Codex remains available through `codex-native`.
- Share an independently owned Plan runtime through authenticated session leases. Generate catalogs per launch using exact model matches from the installed Codex.
- Verify Windows Job Object ownership before process execution. Probe workspace writes, protected reads and network restrictions with disposable fixtures.
- Keep live Web Direct blocked pending a permitted transport. See the acceptance report for the status of live Plan and Desktop checks.

## 0.6.2-rc.1 — 2026-12-03

- Added `cwl plan setup`, isolated profile installation with `cwl install --profile-only`, and a Go release builder with six CGO-off targets and SHA-256 sums.
- Routed Codex app-server through the Plan proxy. Codex receives a loopback bearer, and the native shell environment excludes it.
- Validated complete Responses SSE frames and terminal status. Propagated HTTP refusals with bounded error codes and retry hints. Bound catalog cache to the OAuth grant and rejected expired entries when refresh fails.
- Bounded simultaneous Plan turns, recovered the slot on cancellation and deduplicated refresh of the same refused access token.
- Added native Codex and Web handoff fixture smokes and an opt-in authorized Plan coding acceptance test.
