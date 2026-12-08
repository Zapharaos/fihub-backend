FROM golang:1.27-alpine AS development

# Install: Air = hot-reload; Delve = debugger
RUN go install github.com/air-verse/air@latest && \
    go install github.com/go-delve/delve/cmd/dlv@latest

# Copy project files
WORKDIR /app
COPY . .

# Run the microservice with Air for hot-reloading
CMD ["air", "-c", "cmd/security/.air.toml"]

FROM golang:1.27-alpine AS build-production

# Copy whole project (shared + microservices) to the build stage
WORKDIR /app
COPY . .

# Build the Go microservice
WORKDIR /app/cmd/security
RUN go build -v -o security

FROM scratch AS production
# Start a new lightweight stage from scratch

WORKDIR /

# Copy the binary from the build stage
COPY --from=build-production /app/cmd/security/security /security

# Copy config files from the build stage
COPY --from=build-production /app/config /config

# Copy the GeoIP database (optional, see README)
COPY --from=build-production /app/data /data

# Run the compiled binary
CMD ["/security"]