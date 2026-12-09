FROM golang:1.27-alpine AS build

WORKDIR /app

# pre-copy/cache go.mod for pre-downloading dependencies and only redownloading them in subsequent builds if they change
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download && go mod verify

FROM build AS development

# Install : Air  = hot-reload ; Delve = debugger
RUN go install github.com/air-verse/air@latest && \
    go install github.com/go-delve/delve/cmd/dlv@latest

# Copy project files
WORKDIR /app
COPY . .

# Run the microservice with Air for hot-reloading
CMD ["air", "-c", "cmd/portfolio/.air.toml"]

FROM build AS build-production

# CA certificates: the connectors call external HTTPS APIs (Frankfurter exchange rates)
RUN apk add --no-cache ca-certificates

# Copy whole project (shared + microservices) to the build stage
WORKDIR /app
COPY . .

# Build the Go microservice
WORKDIR /app/cmd/portfolio
RUN go build -v -o portfolio

# Writable temporary directory for the scratch image
RUN mkdir -m 1777 /tmp-scratch

FROM scratch AS production
# Start a new lightweight stage from scratch

WORKDIR /

# Copy the binary from the build stage
COPY --from=build-production /app/cmd/portfolio/portfolio /portfolio

# Trusted CA certificates for the outgoing HTTPS requests
COPY --from=build-production /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

# Provide /tmp (absent from scratch) for temporary files
COPY --from=build-production /tmp-scratch /tmp

# Copy config files from the build stage
COPY --from=build-production /app/config /config

# Run the compiled binary
CMD ["/portfolio"]
