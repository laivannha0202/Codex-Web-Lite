# Third-party notices

`cwl` contains no third-party Go modules: `go.mod` has zero `require` lines and
`go mod verify` reports `all modules verified` for the standard library only.

It runs, but does not vendor or modify, the following external software:

| Component | Role | License |
|---|---|---|
| OpenAI Codex CLI / app-server | The agent engine `cwl` drives over stdio JSON-RPC. Installed separately by the operator. | Apache-2.0 (https://github.com/openai/codex) |
| OpenAI Sign in with ChatGPT service | OAuth 2.0 authorization and plan-funded inference endpoints. Used over HTTPS at runtime. | OpenAI terms of use (https://openai.com/policies/terms-of-use/) |

The upstream protocol shapes used here were generated from the installed Codex
CLI with `codex app-server generate-json-schema`; no upstream source is copied
into this repository. Documented reference pages are linked in
`docs/UPSTREAM.md`.

No code from the studied reference bridge (miuuyy/codex-chatgpt-web, MIT) is
included; only its failure-handling ideas were read.
