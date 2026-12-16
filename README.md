> [!IMPORTANT]
> **This repository has moved to [Zapharaos/fihub](https://github.com/Zapharaos/fihub)**, which holds the backend, the web app and the deployment files in one place. This repository is kept read-only for its history; open issues and pull requests on the new repository.

![GitHub Release](https://img.shields.io/github/v/release/zapharaos/fihub-backend)
![GitHub Actions Workflow Status](https://img.shields.io/github/actions/workflow/status/zapharaos/fihub-backend/golang.yml)
[![codecov](https://codecov.io/gh/Zapharaos/fihub-backend/graph/badge.svg?token=BL7YP0GTK9)](https://codecov.io/gh/Zapharaos/fihub-backend)

![GitHub License](https://img.shields.io/github/license/zapharaos/fihub-backend)
[![Go Report Card](https://goreportcard.com/badge/github.com/Zapharaos/fihub-backend)](https://goreportcard.com/report/github.com/Zapharaos/fihub-backend)

# fihub-backend

The backend of Fihub, a self-hosted portfolio tracker. It stores users' financial transactions, imports them from
files, brokers and banks, and computes the value, performance, allocation and tax summaries of their wealth.

It works with the [Fihub web app](https://github.com/Zapharaos/fihub-ui).

## Self-hosting

Prebuilt Docker images and a ready-to-use Docker Compose setup (backend, PostgreSQL, Redis and the web app) are in
[deploy/](deploy/README.md). The rest of this README is for development.

## Dependencies

- Makefile is used to run commands 
```bash
sudo apt-get install make # If using WSL or any Linux distribution
choco install make # If using Powershell (not recommended, some commands may not work)
```

- Install gRPC [here](https://grpc.io/docs/languages/go/quickstart/).

- Goose is used for database migrations. Install it with the following command:
```bash
go install github.com/pressly/goose/v3/cmd/goose@latest
```

- Swag is used to generate the swagger file. Install it with the following command:
```bash
go install github.com/swaggo/swag/cmd/swag@latest
```

- Gomock is used to generate mocks. Install it with the following command:
```bash
go install go.uber.org/mock/mockgen@latest
```

## Architecture: monolith vs microservices

The backend is split into services (`cmd/<service>`): `api` (HTTP gateway), `auth`, `user`, `security`, `health`,
`broker`, `transaction`, `sync`, `pricing` and `portfolio`. They always talk to each other over gRPC. They can be
deployed in two ways, selected by `DEPLOYMENT_MODE`:

|                     | Monolith (default)                                    | Microservices                                         |
|---------------------|-------------------------------------------------------|-------------------------------------------------------|
| Processes           | one `fihub` process (`cmd/fihub`)                     | one process / container per service (`cmd/<service>`) |
| gRPC transport      | in-memory listener (no network)                       | network (`*_MICROSERVICE_HOST` / `*_MICROSERVICE_PORT`) |
| Configuration       | `config/fihub-monolith.toml`                          | `config/fihub-<service>.toml`                         |
| Compose profile     | `monolith`                                            | `microservices`                                       |
| Make                | `make <target>` (or `MODE=monolith`)                  | `make <target> MODE=microservices`                    |
| When to use         | local development, small self-hosted deployments      | scaling / isolating services independently            |

Both expose only the HTTP API on the host, on port `8080` (`/api/v1`), next to PostgreSQL and Redis.

## Development

### Prerequisites

- Docker (with Compose) and Make for the Docker workflow.
- Go 1.27 to run or test outside Docker.
- A `.env` file at the root of the project (see [Configuration](#configuration)).

### Configuration

- Create a `.env` file to override any variables from the `config/*.toml` files that you need.
- Each variable you wish to override must have the `FIHUB_` prefix.
- It also holds the container settings: `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`, `POSTGRES_HOST`,
  `POSTGRES_PORT` and `FIHUB_REDIS_PASSWORD`.
- Set `FIHUB_APP_ENV=development` locally.
- In production, the following secrets are **required** (services refuse to start otherwise), each at least 32 bytes (e.g. `openssl rand -base64 48`):
  - `FIHUB_JWT_SIGNING_KEY`: JWT signing key (auth service). Must be stable and shared by every auth instance.
  - `FIHUB_INTERNAL_SERVICE_TOKEN`: shared secret authenticating gRPC calls between services (same value for every service).
- Behind trusted reverse proxies, set `FIHUB_HTTP_SERVER_API_TRUSTED_PROXIES` to their number so rate limiting uses the real client IP.
- Set `FIHUB_CORS_ALLOWED_ORIGIN` to your UI origin(s).

### Quick start (monolith, Docker)

```bash
# 1. Start PostgreSQL, Redis and the backend (hot reload with Air)
make dev-bd

# 2. Apply the database migrations (first run and after each new migration, see below)
goose -dir migrations postgres "host=localhost port=5432 user=postgres password=postgres dbname=fihub sslmode=disable" up

# 3. Check the API
curl http://localhost:8080/api/v1/health
```

Then start the UI from `fihub-ui` (`npm install && npm start`) and open http://localhost:4200.

PostgreSQL is not published on the host by default. To reach it (migrations, debugging), the `dev` profile publishes
it on `127.0.0.1:5432` (`make dev*` already enables it):

```bash
docker compose --profile monolith --profile dev up -d --build
```

After a backend change without hot reload (production image), rebuild and recreate the container:

```bash
docker compose --profile monolith --profile dev up -d --build --force-recreate fihub
```

### Compose profiles

A single `docker-compose.yml` covers every deployment, selected with profiles (`MODE` in the Makefile is the profile):

| Profiles                      | Starts                                              | Command                                                               |
|-------------------------------|-----------------------------------------------------|-----------------------------------------------------------------------|
| `infra`                       | PostgreSQL + Redis                                  | `docker compose --profile infra up -d` (`make db`)                    |
| `monolith`                    | infra + `fihub` (single process)                    | `docker compose --profile monolith up -d` (`make prod-d`)             |
| `microservices`               | infra + one container per service                   | `docker compose --profile microservices up -d` (`make prod-d MODE=microservices`) |
| `dev`                         | infra + PostgreSQL published on `127.0.0.1:5432`    | `docker compose --profile dev up -d`                                  |
| `monolith` + `dev`            | monolith with PostgreSQL published locally          | `docker compose --profile monolith --profile dev up -d`               |
| `microservices` + `dev`       | microservices with PostgreSQL published locally     | `docker compose --profile microservices --profile dev up -d`          |

Development images (Air hot reload, sources mounted) are selected with `FIHUB_BUILD_TARGET=development
FIHUB_SRC_MOUNT=./:/app`, which `make dev*` sets, e.g.
`FIHUB_BUILD_TARGET=development FIHUB_SRC_MOUNT=./:/app docker compose --profile monolith --profile dev up --build`.

### Health, tracing and gRPC TLS

- Every gRPC server exposes the standard `grpc.health.v1.Health` service. The API gateway exposes `GET /healthz`
  (liveness) and `GET /readyz` (readiness: every downstream service, hence its database, must be serving), next to
  `/api/v1/health`.
- OpenTelemetry tracing across gRPC calls is enabled by setting `OTEL_EXPORTER_OTLP_ENDPOINT` (nothing is exported otherwise).
- gRPC between microservices is plaintext by default. Set `FIHUB_GRPC_TLS_ENABLED=true` with `FIHUB_GRPC_TLS_CERT_FILE`,
  `FIHUB_GRPC_TLS_KEY_FILE` and `FIHUB_GRPC_TLS_CA_FILE` to enable TLS, `FIHUB_GRPC_TLS_CLIENT_AUTH=true` for mutual TLS
  and `FIHUB_GRPC_TLS_SERVER_NAME` to override the verified server name. The monolith serves in memory and ignores them.
- `.env.example` lists every variable; copy it to `.env`.

### Make targets

Every target uses the monolith by default; add `MODE=microservices` to use the `microservices` compose profile instead
(e.g. `make dev-bd MODE=microservices`).

| Target                                 | What it does                                                     |
|----------------------------------------|------------------------------------------------------------------|
| `make build` / `make build-plain`      | Build the images (`build-plain`: verbose output)                  |
| `make db`                              | Start only PostgreSQL and Redis (detached, `infra` profile)       |
| `make dev` / `dev-d` / `dev-b` / `dev-bd` | Development images with [Air](https://github.com/air-verse/air) hot reload (`d`: detached, `b`: build first) |
| `make prod` / `prod-d` / `prod-b` / `prod-bd` | Production images (same suffixes)                           |
| `make monolith` / `make monolith-bd`   | Production monolith, whatever `MODE` is                           |
| `make build-monolith`                  | Build the monolith binary into `bin/fihub`                        |
| `make build-all`                       | Build every binary into `bin/`                                    |
| `make clean`                           | Remove `bin/`, `tmp/`, `*.exe` and `coverage.out`                 |
| `make run-monolith`                    | `go run ./cmd/fihub` (with `config/fihub-monolith.toml`)          |

### Running without Docker

Start the databases with Docker (`docker compose --profile dev up -d` publishes PostgreSQL on `127.0.0.1:5432`), then:

- **Monolith**: run the single process.
  ```bash
  FIHUB_APP_ENV=development go run ./cmd/fihub
  ```
- **Microservices**: run each service in its own terminal with `FIHUB_DEPLOYMENT_MODE=microservices`, e.g.
  `go run ./cmd/user`, `go run ./cmd/auth`, ... and `go run ./cmd/api` last. Each one reads
  `config/fihub-<service>.toml`; set the `*_MICROSERVICE_HOST` variables to `localhost` since the defaults are the
  Docker service names.

Environment variables must point to the databases on the host (`FIHUB_POSTGRES_HOST=localhost`, ...); check the
`config/*.toml` file of what you run for the keys it needs.

#### IDE - GoLand

- Create a `Go build` configuration.
- Set the `Package path` to `github.com/Zapharaos/fihub-backend/cmd/fihub` (or `cmd/<service>` for one microservice).
- Enable `Run after build`.
- Set the `Working directory` to the root of the project `fihub-backend`.
- Add `Environment variables` to override any config variables that you need (`FIHUB_` prefix, `FIHUB_APP_ENV=development`).

### Tests

```bash
go test ./...
```

### Generation

#### Protobuf & gRPC

When editing the proto files, you need to regenerate the Go files. To do this, run the following command:

```bash
make proto-gen
```

#### Mocks

When editing the code (proto, repository, ...), you may need to regenerate the mocks. To do this, run the following command:
```bash
make mocks
```

#### Swagger

Generate the swagger file (reused by frontend).

```bash
make swagger
```

### Migrations - PostgreSQL

To create a new migration file
```bash
goose create file_name sql
```

To apply the migrations
```bash
goose -dir migrations postgres "host=localhost port=5432 user=postgres password=postgres dbname=fihub sslmode=disable" up
```

### GeoIP (session country)

The auth and security services resolve the country of an IP with an offline MaxMind-format database
(`oschwald/maxminddb-golang`), read from `GEOIP_DB_PATH` (default `data/geoip/ip-to-country.mmdb`, copied into the
Docker images). The `.mmdb` file is git-ignored: drop an IP-to-country database there (for example DB-IP "IP to
Country Lite", CC BY 4.0). Without it the country stays empty and nothing else breaks.

Loopback and private addresses (every request in local Docker) resolve to `GEOIP_DEV_COUNTRY` (for example
`FIHUB_GEOIP_DEV_COUNTRY=FR` in `.env`) so that the session map and the audit log can be tried locally.

### Two-factor authentication (TOTP)

Users can enable optional two-factor authentication with any authenticator app (RFC 6238 TOTP, fully self-hosted:
secrets, codes and QR codes are generated by the auth service, no third-party service is called). The TOTP secrets are
encrypted with `ENCRYPTION_KEY`, which is therefore **required by the auth service in production**. Design, flows,
endpoints and configuration: [cmd/auth/two-factor-authentication.md](cmd/auth/two-factor-authentication.md).

### Bank connections (Enable Banking, BYOK)

Users can link their bank accounts through [Enable Banking](https://enablebanking.com) (PSD2 aggregator). The model is
**bring your own key**: each user creates their own Enable Banking application and enters its application ID and private
key (`.pem`) in the UI (*Settings → Bank connections*, user guide at `/help/bank-connections`). fihub holds no aggregator contract.

**Overview**

- `PUT/GET/DELETE /api/v1/bank/credentials`: per-user credentials. The private key is checked against Enable Banking,
  then stored with the envelope encryption of `internal/crypto` (AES-256-GCM) and never returned (only a `hint`).
- `GET /api/v1/bank/aspsps?country=FR`: banks of a country. `POST /api/v1/bank/connections` returns the bank
  authorization URL; the bank redirects to the public `GET /api/v1/bank/callback`, which redirects the browser to
  `BANK_UI_REDIRECT_URL?bank=connected` or `?bank=error&reason=<code>`.
- `GET /api/v1/bank/connections`, `POST .../{id}/renew`, `POST .../{id}/sync`, `DELETE .../{id}?archive_accounts=bool`.
- Statuses: `pending`, `active`, `expiring`, `expired`, `revoked`, `error`. PSD2 consents last 90 to 180 days depending on
  the bank; users get `bank_consent_expiring` notifications 14, 7 and 1 days before expiry and `bank_consent_expired` afterwards.
- Error codes: `bank-credentials-invalid`, `bank-credentials-missing`, `bank-private-key-invalid`,
  `bank-environment-invalid`, `bank-session-expired`, `bank-state-invalid`, `bank-country-invalid`,
  `bank-aspsp-invalid`; `503` when Enable Banking or the bank fails.

**Migration**: `migrations/20261221100000_bank_connections.sql` (tables `provider_credentials` and `bank_connections`).
Apply it with goose like the other migrations (see above).

**Encryption**: `ENCRYPTION_KEY` (32 bytes, base64, e.g. `openssl rand -base64 32`) is **required in production** for the
transaction service (it refuses to start without it). Provide it as `FIHUB_ENCRYPTION_KEY`, never commit it. Rotation:
bump `ENCRYPTION_KEY_VERSION` and keep the old keys in `FIHUB_ENCRYPTION_PREVIOUS_KEYS`. Losing the key makes the stored
bank credentials unreadable (users must enter them again).

**Scheduler**: the transaction service runs two jobs, the synchronization of the active connections (`BANK_SYNC_PERIOD`)
and the consent expiry check with the reminders (`BANK_EXPIRY_CHECK_PERIOD`). Each run takes a Postgres advisory lock
(`pg_try_advisory_lock`), so with several instances only one runs a job at a time; the others skip that tick.

**Configuration** (TOML keys; override any of them with the `FIHUB_` prefix, e.g. `FIHUB_BANK_REDIRECT_URL`)

| Service | Key | Default | Description |
|---|---|---|---|
| transaction | `BANK_REDIRECT_URL` | `http://localhost:8080/api/v1/bank/callback` | Public callback URL of the API gateway. Every user registers it in their Enable Banking application. |
| transaction | `BANK_API_BASE_URL` | `https://api.enablebanking.com` | Enable Banking API (sandbox and production applications share it). |
| transaction | `BANK_REQUEST_TIMEOUT` | `30s` | Timeout of the requests to Enable Banking. |
| transaction | `BANK_SYNC_PERIOD` | `6h` | Period of the automatic synchronization. |
| transaction | `BANK_EXPIRY_CHECK_PERIOD` | `24h` | Period of the consent expiry check. |
| transaction | `BANK_REMINDER_DAYS` | `[14, 7, 1]` | Reminder days before expiry (env var: space separated, `"14 7 1"`). |
| transaction | `BANK_STATE_TTL` | `15m` | Lifetime of the single-use authorization state of the callback. |
| transaction | `BANK_SYNC_OVERLAP` | `120h` | Window fetched again before the last sync (deduplicated on external ids). |
| api | `BANK_RATE_LIMIT` | `10` | Requests per window on the `/bank` routes (per user) and the callback (per IP). |
| api | `BANK_RATE_WINDOW` | `1m` | Rate limit window. |
| api | `BANK_UI_REDIRECT_URL` | `http://localhost:4200/dashboard/accounts` | UI page the callback redirects to. |

In monolith mode all these keys live in `config/fihub-monolith.toml`.

**Sandbox walkthrough**

1. Start the stack and apply the migrations; set `FIHUB_ENCRYPTION_KEY` (optional outside production).
2. On the [Enable Banking Control Panel](https://enablebanking.com/cp/applications), register a **Sandbox** application,
   let it generate the key pair, download the `.pem`, and add `http://localhost:8080/api/v1/bank/callback`
   (your `BANK_REDIRECT_URL`) to the allowed redirect URLs.
3. In the UI, open *Settings → Bank connections*, enter the application ID, upload the `.pem`, choose *Sandbox*, save.
4. Click *Add a bank*, choose a country (e.g. Finland) and a mock bank (e.g. *Mock ASPSP*), and sign in with the
   sandbox credentials shown by Enable Banking.
5. You land on `/dashboard/accounts?bank=connected`; the accounts and transactions are imported. *Sync* triggers a
   synchronization immediately. To test the reminders, lower `BANK_EXPIRY_CHECK_PERIOD` (e.g. `1m`).

**Limitation (PSD2 scope)**: Enable Banking only sees what banks must expose under PSD2, i.e. *payment accounts*
(current accounts). Savings accounts (Livret A, LEP, LDDS…) are returned only if the bank chooses to expose them;
securities accounts (PEA, CTO) and life insurance are outside PSD2 and never available. Use the file import or a
broker sync for those.

## Production

To self-host with the prebuilt images, follow [deploy/README.md](deploy/README.md).

To run production images built from source instead: use the same `.env` as in development, with the required secrets
set and without `FIHUB_APP_ENV=development`, then:

```bash
make prod-bd                      # monolith (default)
make prod-bd MODE=microservices   # one container per service
```