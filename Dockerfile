# Go without build base
FROM golang:1.26-alpine3.24 AS build

# Add build base (for CGO)
USER root
RUN apk add --no-cache build-base

# Build server binary
COPY . /build
WORKDIR /build
ARG GO_BUILD_TAGS=""
RUN CGO_ENABLED=1 go build -tags "$GO_BUILD_TAGS" -o shareserver ./cmd/shareserver

# Runner
FROM alpine:3.24

RUN apk add --no-cache bash ca-certificates
COPY --from=ghcr.io/techarohq/anubis:v1.28.2 /ko-app/anubis /app/anubis
ADD --chmod=644 https://raw.githubusercontent.com/TecharoHQ/anubis/v1.28.2/LICENSE /usr/share/licenses/anubis/LICENSE

# Keep the existing shareserver UID/GID for persistent volume ownership.
USER root
RUN \
	addgroup -S -g 101 shareserver	&&\
	adduser -S -D -H -u 100 -h /app -s /sbin/nologin -G shareserver shareserver

# Copy server binary
COPY --from=build /build/shareserver /app/shareserver

# Copy setup script and environment variables
COPY . /app

# Override ownership
RUN \
	chmod +x /app/entrypoint.sh	&&\
	mkdir -p /app/data/blobs	&&\
	chown -R shareserver:shareserver /app

# As user `shareserver`
USER 100:101
WORKDIR /app

ENV ANUBIS_DIFFICULTY=4
EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=3 \
	CMD wget -q -O /dev/null http://127.0.0.1:9090/healthz && \
	    wget -q -O /dev/null http://127.0.0.1:8081/

# Run initial script
ENTRYPOINT ["/app/entrypoint.sh"]
