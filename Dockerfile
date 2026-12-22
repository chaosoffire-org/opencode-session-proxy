# Base images pinned by digest. Update both the tag and digest together.
# Both stages run on the native build platform; the binary is cross-compiled
# for TARGETOS/TARGETARCH, so multi-arch builds do not need QEMU.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
ENV GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/opencode-session-proxy ./cmd/opencode-session-proxy

FROM --platform=$BUILDPLATFORM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS certs
RUN apk add --no-cache ca-certificates

FROM scratch
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/opencode-session-proxy /opencode-session-proxy
USER 10001:10001
EXPOSE 8080
ENV LISTEN_ADDR=:8080
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/opencode-session-proxy", "--health"]
ENTRYPOINT ["/opencode-session-proxy"]
