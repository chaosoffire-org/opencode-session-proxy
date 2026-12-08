# Contributing

Thanks for taking a look. This project is intentionally small; changes should
keep it that way.

## Requirements

- Go 1.27 or newer.
- Dependencies are limited to the approved set already pinned in `go.mod` and
  `go.sum`: Cobra, pflag, mousetrap on Windows, and the build-tagged
  documentation pins in `tools.go` (`go-md2man` and `go.yaml.in/yaml/v3`). The
  test-only `check.v1` module is excluded from the build graph. Do not add other
  third-party modules, test libraries, or code generators without agreeing on a
  policy change first.
- No live network calls in the test suite. `httptest` loopback and fake
  transports are fine; the real OpenCode gateway is not.

## Development

```bash
go mod download
go mod verify
gofmt -l .
go vet ./...
go test -race -count=1 -shuffle=on ./...
go build -trimpath -buildvcs=false ./...
```

`-fuzzminimizetime=0` keeps a fixed smoke run exploring; minimization can
consume the whole budget after a new coverage edge. Remove the flag when you
want the engine to minimize a finding.

Run the package tests you touched while iterating, then the full commands
above before opening a pull request. Fuzz targets can be exercised with:

```bash
go test -run=^$ -fuzz=FuzzExtract -fuzztime=10s -fuzzminimizetime=0 ./internal/conversation
go test -run=^$ -fuzz=FuzzDerive -fuzztime=10s -fuzzminimizetime=0 ./internal/session
go test -run=^$ -fuzz=FuzzBufferBody -fuzztime=10s -fuzzminimizetime=0 ./internal/proxy
```

## Invariants

- The proxy adds a session header only. It never rewrites a client-supplied
  session, converts formats, routes models, retries, caches, stores requests,
  or terminates TLS.
- Derived IDs must not drift. The golden IDs and canonical JSON bytes in the
  tests are a compatibility contract. If a refactor changes them, fix the
  refactor rather than updating the goldens.
- Client requests are not buffered. The body is buffered only when the policy
  must decide between a derived and a fallback session.
- Passthrough path matching is case-sensitive and segment-aware.
- CLI flags use pflag double-dash syntax and stay bound to `config.Values`.
- Logs never include bodies, credentials, query strings, full client session
  values, or full User-Agent strings.
- `go.mod` and `go.sum` stay limited to the approved dependency set. Run
  `go mod tidy` and `go mod verify` after changing dependencies.

## Pull requests

Keep changes focused. Add or migrate tests with the code, update the README
when behavior or configuration changes, and note any deliberate deviation in
the description. Security-sensitive changes should explain the threat model.
Dependabot proposes weekly updates for the approved Go module set, GitHub
Actions, and Docker base images; review them against this policy.
