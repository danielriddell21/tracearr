# Build the binaries first: CGO_ENABLED=0 go build -o bin/ ./cmd/...   (context = prototypes/netcap)
FROM alpine:3.20
RUN apk add --no-cache iptables curl || true
COPY bin/ /usr/local/bin/
