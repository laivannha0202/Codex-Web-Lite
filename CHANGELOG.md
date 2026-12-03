# Changelog

## 0.6.2-rc.1 — 2026-12-03

- Added `cwl plan setup`, isolated profile installation with `cwl install --profile-only`, and a Go release builder with six CGO-off targets and SHA-256 sums.
- Routed Codex app-server through the Plan proxy. Codex receives a loopback bearer, and the native shell environment excludes it.
- Validated complete Responses SSE frames and terminal status. Propagated HTTP refusals with bounded error codes and retry hints. Bound catalog cache to the OAuth grant and rejected expired entries when refresh fails.
- Bounded simultaneous Plan turns, recovered the slot on cancellation and deduplicated refresh of the same refused access token.
- Added native Codex and Web handoff fixture smokes and an opt-in authorized Plan coding acceptance test.
