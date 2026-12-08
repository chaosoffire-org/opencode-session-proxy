# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.1.0] - 2026-12-08

### Added

- Transparent, stateless reverse proxy that adds an OpenCode session header
  when the client did not send one.
- Session resolution in a fixed order: client header, derived ID from a
  stateless conversation prefix, then the fixed fallback
  `ses_00000000000000000000000000`.
- Derivation for OpenAI Chat Completions, OpenAI Responses, Anthropic Messages,
  and Gemini `generateContent`, hashing only the conversation prefix before the
  first assistant turn.
- Server-side state detection for `store`, `previous_response_id`,
  `conversation`, `cachedContent`, and `cached_content`.
- Case-sensitive, segment-aware passthrough routes for embeddings,
  `:embedContent`, `:batchEmbedContents`, `/systemone`, and
  `/decision`/`/decisions`.
- User-Agent normalization only when a session is derived, with a configurable
  allowlist and `OPENCODE_CLIENT`.
- Liveness (`/-/healthz`, `/healthz`) and readiness (`/-/ready`) endpoints,
  including 503 while draining.
- Graceful shutdown with a configurable timeout and forced close on expiry.
- JSON request logging with request IDs and client-session hashing.
- Multi-stage container image running as a non-root user on `scratch`.
- Strict configuration validation, including a session-header denylist.

[0.1.0]: https://github.com/chaosoffire-org/opencode-session-proxy/releases/tag/v0.1.0
