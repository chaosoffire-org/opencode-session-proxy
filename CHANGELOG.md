# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
uses [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.2.2] - 2026-12-09

### Changed

- GHCR multi-arch publishing now cross-compiles `linux/amd64` and
  `linux/arm64` in the Docker build stage on the native build platform. The
  publish workflow no longer installs or uses QEMU; tags, OCI labels, and
  `mode=max` provenance attestations are unchanged.
- Updated the README and compose example to the `v0.2.2` image.

## [0.2.1] - 2026-12-09

### Added

- GHCR publishing workflow for `v*` tag pushes and manual dispatches, building
  `linux/amd64` and `linux/arm64` images with OCI metadata labels and
  `mode=max` provenance attestations.

### Changed

- Documented the published container image, tags, multi-arch support, and
  expected public visibility of the GHCR package because it is published from
  this public repository. If GitHub creates the package private, a repository
  or organization admin must set visibility once in package settings;
  subsequent pushes keep it.
- `docker-compose.example.yml` now pulls
  `ghcr.io/chaosoffire-org/opencode-session-proxy:v0.2.1`; the local `build`
  remains available as a comment.

## [0.2.0] - 2026-12-09

### Added

- Cobra-based command-line layer in `internal/cli`, with flags bound to
  `config.Values` and configuration split into `BaseDefaults`, `ApplyEnv`, and
  `Validate`.
- Dependencies on `github.com/spf13/cobra` v1.10.2 and
  `github.com/spf13/pflag` v1.1.0, plus `github.com/inconshreveable/mousetrap`
  v1.1.0 on Windows, pinned in `go.mod` and verified with `go.sum`.
- Cobra's optional documentation dependencies are pinned to
  `github.com/cpuguy83/go-md2man/v2` v2.0.7 and `go.yaml.in/yaml/v3` v3.0.6
  through a build-tagged `tools.go`; the stale test-only `gopkg.in/check.v1`
  graph node is excluded.
- Dependabot configuration for Go modules, GitHub Actions, and Docker base
  images, with weekly update checks.

### Changed

- **Breaking:** long CLI flags now use pflag double-dash syntax: `--listen`,
  `--upstream`, `--session-header`, `--session-source`,
  `--opencode-user-agent`, `--opencode-client`, `--supported-user-agents`,
  `--max-body-bytes`, `--upstream-response-header-timeout`,
  `--shutdown-timeout`, and `--health`. Single-dash long flags such as
  `-listen` are no longer accepted.
- **Breaking:** the container and compose health check now runs
  `/opencode-session-proxy --health`.
- `app.Run` now takes a validated `config.Config`, and `app.HealthProbe` takes a
  resolved listen address. Health mode still works without `UPSTREAM`.
- Raised the Go toolchain to 1.27, updated the build image to
  `golang:1.27-alpine` and the CA certificate stage to `alpine:3.25` (both
  digest-pinned), and updated CI to `actions/checkout` v7.0.1 and
  `actions/setup-go` v7.1.0 (both commit-pinned).
- CI and the container build now download modules through the Go proxy and
  verify `go.sum`; the zero-dependency gate is replaced by a dependency
  allowlist.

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

[0.2.2]: https://github.com/chaosoffire-org/opencode-session-proxy/releases/tag/v0.2.2
[0.2.1]: https://github.com/chaosoffire-org/opencode-session-proxy/releases/tag/v0.2.1
[0.2.0]: https://github.com/chaosoffire-org/opencode-session-proxy/releases/tag/v0.2.0
[0.1.0]: https://github.com/chaosoffire-org/opencode-session-proxy/releases/tag/v0.1.0
