# Security policy

## Supported versions

The `0.2.x` line is the only supported release line for now.

## Reporting a vulnerability

Do not open a public issue for a security problem.

Use GitHub's private vulnerability reporting for this repository (Security tab,
"Report a vulnerability"). Include:

- the affected version or commit,
- a minimal reproduction or request shape,
- the impact you believe it has,
- any suggested fix.

Never include API keys, live credentials, or captured customer traffic. The
proxy does not need them to reproduce a bug.

## Scope

This proxy is deliberately small:

- It is stateless and stores no requests or responses.
- It forwards the client's `Authorization` (or Anthropic `x-api-key`) header
  unchanged. It does not authenticate callers.
- It does not terminate TLS. Run it on an internal network behind the client or
  gateway that owns the credentials.
- Client-supplied session values are accepted without validation, by design.
- Logs omit bodies, credentials, query strings, full client session values, and
  full User-Agent strings.

Reports about the upstream OpenCode service itself are out of scope for this
repository.
