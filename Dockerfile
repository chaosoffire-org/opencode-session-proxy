# syntax=docker/dockerfile:1

# Base images pinned by digest. Update both the tag and digest together.
FROM golang:1.24-alpine@sha256:8bee1901f1e530bfb4a7850aa7a479d17ae3a18beb6e09064ed54cfd245b7191 AS build
WORKDIR /src
ENV CGO_ENABLED=0
ENV GOPROXY=off GOTOOLCHAIN=local
COPY . .
RUN go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/opencode-session-proxy ./cmd/opencode-session-proxy

FROM alpine:3.21@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab AS certs
RUN apk add --no-cache ca-certificates

FROM scratch
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/opencode-session-proxy /opencode-session-proxy
USER 10001:10001
EXPOSE 8080
ENV LISTEN_ADDR=:8080
STOPSIGNAL SIGTERM
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/opencode-session-proxy", "-health"]
ENTRYPOINT ["/opencode-session-proxy"]
