FROM golang:1.27-alpine AS development

# Install: Air = hot-reload; Delve = debugger
RUN go install github.com/air-verse/air@latest && \
    go install github.com/go-delve/delve/cmd/dlv@latest

# Copy project files
WORKDIR /app
COPY . .

# Run the monolith with Air for hot-reloading
CMD ["air", "-c", "cmd/fihub/.air.toml"]

FROM golang:1.27-alpine AS build-production

# Version stamped into the binary (set by CI: tag or commit sha)
ARG VERSION=dev
ARG BUILD_DATE=unknown

# Copy whole project (shared + every service) to the build stage
WORKDIR /app
COPY . .

# Build the Go monolith (API gateway + every gRPC service in one process), statically linked
WORKDIR /app/cmd/fihub
RUN CGO_ENABLED=0 go build -trimpath -v \
    -ldflags "-s -w -X github.com/Zapharaos/fihub-backend/internal/app.Version=${VERSION} -X github.com/Zapharaos/fihub-backend/internal/app.BuildDate=${BUILD_DATE}" \
    -o fihub

# Migrations runner: goose + the SQL files of this exact version (run once before the app, see deploy/compose.yml)
FROM golang:1.27-alpine AS build-migrate
RUN CGO_ENABLED=0 go install github.com/pressly/goose/v3/cmd/goose@v3.26.0

FROM alpine:3.22 AS migrate
COPY --from=build-migrate /go/bin/goose /usr/local/bin/goose
COPY migrations /migrations
USER 65534:65534
# GOOSE_DRIVER and GOOSE_DBSTRING come from the environment
ENV GOOSE_DRIVER=postgres GOOSE_MIGRATION_DIR=/migrations
ENTRYPOINT ["goose"]
CMD ["up"]

# Alpine (not scratch) so that the container healthcheck can call wget
FROM alpine:3.22 AS production

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /

# Copy the binary from the build stage
COPY --from=build-production /app/cmd/fihub/fihub /fihub

# Copy config files from the build stage
COPY --from=build-production /app/config /config

# Copy the GeoIP database (optional, see README)
COPY --from=build-production /app/data /data

# Run as an unprivileged user
USER 65534:65534

EXPOSE 8080

HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=5 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/api/v1/health || exit 1

# Run the compiled binary
CMD ["/fihub"]
