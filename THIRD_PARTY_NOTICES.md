# Third-party notices

`cwl` has **one** third-party Go module:

| Module | Version | Role | License |
|---|---|---|---|
| `github.com/modelcontextprotocol/go-sdk` | v1.8.0 | Official MCP server/client, stdio and Streamable HTTP transports, tool schema inference and validation | MIT (https://github.com/modelcontextprotocol/go-sdk/blob/main/LICENSE) |

Its transitive requirements are pinned by that module's own `go.mod`
(`google/jsonschema-go`, `segmentio/encoding`, `yosida95/uritemplate`,
`golang.org/x/{oauth2,time,sync,sys,tools}`, `golang-jwt/jwt`); none is imported
directly by this repository. `go mod verify` and `go.sum` pin them.

It runs, but does not vendor or modify, the following external software:

| Component | Role | License |
|---|---|---|
| OpenAI Codex CLI / app-server | Legacy `codex-native` mode only; installed separately by the operator. Not used by `cwl mcp`. | Apache-2.0 (https://github.com/openai/codex) |
| OpenAI Secure MCP Tunnel / `tunnel-client` | Optional external transport that forwards ChatGPT's MCP traffic to the loopback listener. Not bundled. | OpenAI terms (https://github.com/openai/tunnel-client) |
| ChatGPT web / custom MCP plugins | The model host the product targets. | OpenAI terms (https://openai.com/policies/terms-of-use/) |

Protocol shapes used here come from the MCP specification via the SDK and from
the public OpenAI documentation listed in `docs/UPSTREAM.md`; no upstream source
is copied into this repository.

No code from the studied reference bridge (miuuyy/codex-chatgpt-web, MIT) is
included; only its failure-handling ideas were read.
