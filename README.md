# opencode-session-proxy

A small Go reverse proxy for OpenCode's inference gateway. It
does exactly one job: **add a session header when the client did not send
one**.

- If the client sent a session, it is forwarded untouched, whatever its format.
- If not, and the body is a stateless conversation this proxy understands, a
  stable `ses_...` ID is derived from the conversation prefix.
- Otherwise the fixed fallback `ses_00000000000000000000000000` is added, so
  the gateway can process the request and return its own validation error
  instead of `MissingSessionID`.

Everything else is passed through: path, query, body, `Authorization`, and all
application headers. The proxy does not validate a client session, rewrite a
client session, convert formats, route models, retry, cache, store requests, or
terminate TLS.

It understands OpenAI Chat Completions, OpenAI Responses (stateless), Anthropic
Messages, and Gemini `generateContent`.

## Why

OpenCode Go rejects text requests without a session identifier:

```json
{
  "type": "error",
  "error": {
    "type": "MissingSessionID",
    "message": "Request is missing x-opencode-session and cannot be routed efficiently."
  }
}
```

OpenCode clients send the header themselves; curl, SDKs, and custom clients do
not. This proxy fills the gap. OpenCode accepts any non-empty value, so the
proxy never has to judge what a valid session looks like.

OpenCode is stateless: it does not store conversations. Requests that depend on
server-side state (`store: true`, `previous_response_id`, `conversation`,
`cachedContent`, `cached_content`) are rejected by the gateway. Such requests
must send the full conversation in `input` / `contents`; the proxy cannot repair
them.

## Non-goals

- Validating, rewriting, or expiring client session IDs.
- Translating between provider request formats.
- Model routing, retries, caching, request storage, or response rewriting.
- TLS termination, authentication, or authorization.
- Deriving IDs from request paths, model names, or arbitrary JSON.

## Request flow

```text
client -> opencode-session-proxy -> https://opencode.ai/inference/go
```

1. Health paths are answered locally.
2. Passthrough paths are forwarded with no session, no body parsing or
   buffering, and no User-Agent rewrite.
3. For all other paths the client's session headers are checked first. A
   non-empty value wins and the body is not parsed.
4. With no client session, the body is buffered (up to `MAX_BODY_BYTES`) and a
   canonical conversation prefix is extracted. A recognised prefix yields a
   derived ID.
5. Anything else gets the fixed fallback. The original body is restored and
   forwarded byte-for-byte.

The inbound raw query is forwarded byte-for-byte, including semicolon
separators and invalid percent escapes. The upstream base URL is validated
without a query, so nothing is merged.

## Supported request bodies

### OpenAI Chat Completions

```json
{
  "model": "gpt-4o",
  "messages": [
    { "role": "system", "content": "You are a coding agent." },
    { "role": "user", "content": "Fix the failing test." }
  ]
}
```

### OpenAI Responses (stateless)

```json
{
  "model": "gpt-5",
  "instructions": "You are a coding agent.",
  "input": "Fix the failing test."
}
```

`input` may also be an array of message objects. If the body contains
`store: true`, `previous_response_id`, or `conversation`, the proxy does not
derive an ID; it uses the fixed fallback and lets OpenCode return its real
error.

### Anthropic Messages

```json
{
  "model": "claude-sonnet-4-5",
  "max_tokens": 1024,
  "system": "You are a coding agent.",
  "messages": [{ "role": "user", "content": "Fix the failing test." }]
}
```

Anthropic `system` may be a string or an array of content blocks, and message
`content` may be a string or an array of content blocks; both shapes are hashed
as-is.

### Gemini generateContent

```json
{
  "systemInstruction": { "parts": [{ "text": "You are a coding agent." }] },
  "contents": [
    { "role": "user", "parts": [{ "text": "Fix the failing test." }] }
  ]
}
```

Gemini calls the assistant turn `model`. `system_instruction` (snake case) is
also accepted; a present `systemInstruction` wins over the snake alias. If the
body contains `cachedContent` or `cached_content`, the proxy uses the fixed
fallback instead of deriving an ID.

### The prefix rule

For every format the proxy takes:

- the top-level `system` / `instructions` / `systemInstruction`, then
- every message or input item before the first assistant turn.

The prefix stops at the first `assistant` or `model` turn (Gemini names the
assistant turn `model`). Later turns do not change the derived ID when the
prefix is unchanged. A present top-level `system` is part of the hash; unknown
top-level fields are ignored, while unknown nested fields are preserved.

The canonical form is a JSON round-trip through Go's `encoding/json`
(structs with a fixed field order, sorted map keys, HTML escaping), followed by
SHA-256. This is a compatibility contract: derived IDs must not drift.

## Session resolution

### 1. Client session wins

The proxy reads these headers case-insensitively:

- `SESSION_HEADER` (default `x-opencode-session`)
- `x-opencode-session`
- `x-opencode-session-id`
- `X-Session-Id`
- `X-Session-Affinity`

Any value whose trimmed form is non-empty wins. No shape validation is done.
The proxy does not buffer or parse the body and does not rewrite any client
header. If
`x-opencode-session` itself is empty, it is filled with the same value found in
another alias, because the gateway does not accept `x-opencode-session-id`
alone.

The User-Agent is preserved for client-session requests.

### 2. Recognised stateless conversation

With no client session, a canonical prefix yields:

```text
ses_<12 lowercase hex><14 base62>
```

for example:

```text
ses_daa9ff460ffeKTmwZNRHT463fm
```

The derivation is SHA-256 over the canonical prefix. Two conversations with an
identical system/first-user prefix intentionally share an ID for routing and
prompt-cache affinity; it is not a unique conversation identifier.

`SESSION_SOURCE=client` disables derivation entirely.

### 3. Anything else: fixed fallback

The proxy injects:

```text
ses_00000000000000000000000000
```

There is no random fallback. A fixed value keeps gateway routing stable, so
implicit prompt caching can still hit across turns. The trade-off is that every
fallback request shares one session; send a client session if unrelated
conversations need separate affinity.

Server-side state detection is global: `store: true`,
`previous_response_id`, `conversation`, `cachedContent`, or `cached_content`
set to a meaningful value forces the fallback. Invalid JSON, top-level
non-objects, empty prefixes, unsupported shapes, encoded bodies, and bodies
larger than `MAX_BODY_BYTES` also fall back.

## Headers injected

For derived and fallback IDs, the proxy sets every name the gateway reads,
deduplicating case-insensitively:

1. `SESSION_HEADER`
2. `x-opencode-session`
3. `x-opencode-session-id`
4. `X-Session-Id`
5. `X-Session-Affinity`

For client sessions, only `x-opencode-session` is filled when empty. No other
client header is rewritten.

## User-Agent policy

The User-Agent is normalized **only when the proxy derives an ID**.

- A supported prefix is preserved.
- An empty or unsupported User-Agent is replaced with `OPENCODE_USER_AGENT`
  (default `opencode/1.19.6`), and `x-opencode-client` is set when
  `OPENCODE_CLIENT` is non-empty.
- Client-session, fallback, and passthrough requests keep their original
  User-Agent.

The default allowlist is:

```text
opencode/, openclaw/, claude-cli/, claude-code/, codex/, codex_cli_rs/,
hermes/, hermes-agent/, pi/, pi-coding-agent/, zcode/, jcode/, kilo/,
kilocode/, mimo/
```

Prefix matching is case-insensitive. Override it with
`SUPPORTED_USER_AGENT_PREFIXES` (comma-separated). An explicitly empty value
removes all prefixes, so every derived request is normalized.

## Passthrough routes

These routes get no session header, no User-Agent rewrite, and no body parsing
or buffering:

- paths ending in `/embedding` or `/embeddings`
- paths containing `:embedContent` or `:batchEmbedContents`
- path segments `systemone`
- path segments `decision` or `decisions`

Matching is case-sensitive and segment-aware (HTTP paths are case-sensitive):
`/v1/DECISIONS` is not a passthrough, and `/v1/decisionXYZ` is not a
passthrough.

On passthrough, if no `User-Agent` header key exists, the proxy sends an
explicit empty value so Go's transport does not add its default fingerprint.

## Configuration

Environment variables are read first; flags override them. Unset and
explicitly empty values differ where noted.

| Env / flag                                                                | Default              | Description                                                                                                   |
| ------------------------------------------------------------------------- | -------------------- | ------------------------------------------------------------------------------------------------------------- |
| `LISTEN_ADDR` / `--listen`                                                | `:8080`              | Listen address; must be `host:port` with a numeric port.                                                      |
| `UPSTREAM` / `--upstream`                                                 | (required)           | Absolute `http`/`https` base URL. No userinfo, query, or fragment; trailing slashes are stripped.             |
| `SESSION_SOURCE` / `--session-source`                                     | `auto`               | `auto` or `client`. No other values.                                                                          |
| `SESSION_HEADER` / `--session-header`                                     | `x-opencode-session` | Primary session header. Must be non-empty and a valid HTTP token; restricted headers are rejected.            |
| `OPENCODE_USER_AGENT` / `--opencode-user-agent`                           | `opencode/1.19.6`    | User-Agent used when normalizing a derived request.                                                           |
| `OPENCODE_CLIENT` / `--opencode-client`                                   | `cli`                | `x-opencode-client` value. Unset means `cli`; explicitly empty disables it.                                   |
| `SUPPORTED_USER_AGENT_PREFIXES` / `--supported-user-agents`               | list above           | Comma-separated prefixes to preserve. Unset uses the list; explicitly empty normalizes every derived request. |
| `MAX_BODY_BYTES` / `--max-body-bytes`                                     | `33554432` (32 MiB)  | Maximum body buffered for derivation. Must be greater than 0 and at most 1 GiB.                               |
| `UPSTREAM_RESPONSE_HEADER_TIMEOUT` / `--upstream-response-header-timeout` | `10m`                | Upstream response header timeout. Must be greater than 0.                                                     |
| `SHUTDOWN_TIMEOUT` / `--shutdown-timeout`                                 | `10s`                | Graceful shutdown timeout. Must be greater than 0.                                                            |

Invalid values are startup errors; there is no silent fallback to a default.
`SESSION_HEADER` rejects restricted names such as `Authorization`,
`Proxy-Authorization`, `Cookie`, `Set-Cookie`, `Host`, `Content-Length`,
`Transfer-Encoding`, `Connection`, `Upgrade`, `TE`, `Trailer`, `Keep-Alive`,
`Proxy-Connection`, `X-Forwarded-For`, `X-Forwarded-Host`,
`X-Forwarded-Proto`, `X-Real-IP`, `User-Agent`, and `x-api-key`.

`-h`/`--help` prints usage and exits 0. Configuration and usage errors exit 2;
runtime errors exit 1; a clean shutdown exits 0.

## Health and readiness

Health endpoints never touch the upstream.

| Path         | Meaning                                            |
| ------------ | -------------------------------------------------- |
| `/-/healthz` | Liveness. Always 200 while the process is serving. |
| `/-/ready`   | Readiness. 200 normally, 503 while draining.       |
| `/healthz`   | Liveness alias.                                    |

Only `GET` and `HEAD` are allowed; other methods return 405. Responses are
`text/plain`, carry `Cache-Control: no-store`, and have no body for `HEAD`.

The container health check runs the binary itself:

```bash
/opencode-session-proxy --health
```

Health mode is selected by `--health`; `--listen` may follow.

It honors `--listen` and `LISTEN_ADDR`, probes
`http://<listen host>/-/healthz` with a 3-second client, does not follow
redirects, maps wildcard hosts to `127.0.0.1`, and exits 0 or 1.

## Deployment

Set `UPSTREAM` to the common Go base and let each client keep its API path:

```text
UPSTREAM=https://opencode.ai/inference/go
```

Then point the client or gateway at the proxy:

| API              | Client base URL               | Path the SDK appends         |
| ---------------- | ----------------------------- | ---------------------------- |
| Chat Completions | `http://proxy:8080/openai/v1` | `/chat/completions`          |
| Responses        | `http://proxy:8080/openai/v1` | `/responses`                 |
| Anthropic        | `http://proxy:8080/anthropic` | `/v1/messages`               |
| Gemini           | `http://proxy:8080/google`    | `/v1beta/models/<model>:...` |

Do not point a client at `http://proxy:8080` with `UPSTREAM=https://opencode.ai`:
the upstream path would be `/v1/...` or `/chat/completions`, which OpenCode does
not serve.

Keep the proxy on an internal network and do not publish its port. The example
container runs read-only, drops all capabilities, forbids privilege
escalation, listens on port 8080, and runs as UID/GID 10001. `STOPSIGNAL` is
`SIGTERM`; shutdown waits up to `SHUTDOWN_TIMEOUT`, marks readiness as 503, then
forces close if necessary.

## Container image

Multi-arch images for `linux/amd64` and `linux/arm64` are published to GitHub
Container Registry:

```bash
docker pull ghcr.io/chaosoffire-org/opencode-session-proxy:v0.2.1
docker run --rm -p 127.0.0.1:8080:8080 \
  -e UPSTREAM=https://opencode.ai/inference/go \
  ghcr.io/chaosoffire-org/opencode-session-proxy:v0.2.1
```

The release tags are `v0.2.1`, `0.2.1`, `0.2`, and `latest`. Pin a version tag
in production; `latest` is updated on every tag push.

The package is expected to be public because it is published from this public
repository. If GitHub shows it as private after the first push, a repository or
organization admin must set it once in the package settings
(**Danger Zone -> Change visibility -> Public**); subsequent pushes keep that
visibility.

## Security and logging

- The proxy stores no requests or responses and terminates no TLS.
- Application headers and the body are preserved. `net/http` handles
  hop-by-hop headers, the upstream `Host`, and `X-Forwarded-*`
  (`SetXForwarded` sets `X-Forwarded-For`, `X-Forwarded-Host`, and
  `X-Forwarded-Proto`).
- `Authorization` (or Anthropic `x-api-key`) is forwarded unchanged.
- Client session values are trusted without validation; OpenCode does not
  validate their shape either.
- JSON logs go to stdout. Each proxied request logs a 32-hex `request_id`,
  method, path (never the query), status, bytes, duration, and
  `session_source` (`client_header`, `derived`, `fallback`, or `passthrough`).
- `session_id` is logged only for derived and fallback IDs. A client session
  value is never logged; an 8-hex SHA-256 prefix is logged as
  `session_id_hash` instead.
- Bodies, credentials, cookies, query strings, full client session values, raw
  header maps, and full User-Agent strings are never logged. Health requests
  are not logged at info.
- Upstream failures return a generic `proxy_error` JSON body without upstream
  error text: 504 for timeouts, 502 otherwise. Canceled requests write nothing
  and are logged with status 499.

## Limitations

- Server-side Responses and Gemini cache requests are rejected by OpenCode,
  which does not store conversations. The proxy gives them the fixed fallback
  so the gateway can return its real error instead of `MissingSessionID`.
- Unknown formats, non-JSON bodies, compressed bodies, and bodies larger than
  `MAX_BODY_BYTES` get the fixed fallback. They succeed only if the request is
  otherwise valid; prompt-cache affinity is shared with every other fallback
  request.
- Two conversations with an identical prefix derive the same ID. That is
  intentional for routing and cache reuse, but it is not a unique conversation
  identifier.
- Legacy OpenAI `/v1/completions` (`prompt`) has no parser and gets the fixed
  fallback.
- Streaming responses (SSE) are flushed as they arrive. WebSocket upgrades are
  passed through by Go's reverse proxy and covered by a raw-upgrade test.

## Dependencies

The command-line layer uses [Cobra](https://github.com/spf13/cobra) and
[pflag](https://github.com/spf13/pflag). Cobra also pulls in
`github.com/inconshreveable/mousetrap` on Windows. A build-tagged `tools.go`
pins Cobra's optional documentation dependencies (`go-md2man` and
`go.yaml.in/yaml/v3`) without linking them into the proxy. Exact versions are
pinned in `go.mod` and verified with `go.sum`; the test-only `check.v1` module
is excluded from the build graph. Dependabot checks Go modules, GitHub Actions,
and Docker base images weekly and proposes updates within this approved set.

## Development

Go 1.27 or newer. Module downloads go through the Go proxy; CI and the container
build verify `go.sum` instead of enforcing a zero-dependency policy.

```bash
go mod download
go mod verify
gofmt -l .
go vet ./...
go test -race -count=1 -shuffle=on ./...
go build -trimpath -buildvcs=false ./...
```

Fuzz targets:

```bash
go test -run=^$ -fuzz=FuzzExtract -fuzztime=10s -fuzzminimizetime=0 ./internal/conversation
go test -run=^$ -fuzz=FuzzDerive -fuzztime=10s -fuzzminimizetime=0 ./internal/session
go test -run=^$ -fuzz=FuzzBufferBody -fuzztime=10s -fuzzminimizetime=0 ./internal/proxy
```

`-fuzzminimizetime=0` keeps a fixed smoke run exploring instead of spending
the rest of the budget minimizing a newly discovered input. `FuzzBufferBody`
also bounds its body (64 KiB) and limit (1 MiB) inputs for the same reason.

All tests are local. The test suite never calls the real OpenCode gateway and
needs no API key. The golden session IDs in the tests are a compatibility
contract; do not update them to match a refactor.

The container image can be built and checked locally:

```bash
docker build -t opencode-session-proxy:local .
docker run --rm -p 127.0.0.1:8080:8080 \
  -e UPSTREAM=https://opencode.ai/inference/go \
  opencode-session-proxy:local
```

## License

[MIT](LICENSE)
