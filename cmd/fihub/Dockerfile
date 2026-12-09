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

# Copy whole project (shared + every service) to the build stage
WORKDIR /app
COPY . .

# Build the Go monolith (API gateway + every gRPC service in one process)
WORKDIR /app/cmd/fihub
RUN go build -v -o fihub

FROM scratch AS production
# Start a new lightweight stage from scratch

WORKDIR /

# Copy the binary from the build stage
COPY --from=build-production /app/cmd/fihub/fihub /fihub

# CA certificates : HTTPS calls to the exchange rates provider (Frankfurter) and the email provider
COPY --from=build-production /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

# Copy config files from the build stage
COPY --from=build-production /app/config /config

# Copy the GeoIP database (optional, see README)
COPY --from=build-production /app/data /data

# Run the compiled binary
CMD ["/fihub"]
