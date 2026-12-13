# Self-hosting fihub

Prebuilt images are published on GHCR (GitHub Container Registry). Nothing is built on your server: it runs fixed tags.

| Image | Content |
|---|---|
| `ghcr.io/zapharaos/fihub` | Backend (API and every service, one process) |
| `ghcr.io/zapharaos/fihub-migrate` | Database migrations of the **same version** |
| `ghcr.io/zapharaos/fihub-ui` | Web app (Angular SSR), also forwards `/api` to the backend |

Tags: `vX.Y.Z` for releases, `sha-<commit>` for every commit on `main`. There is no `latest`: always pin a version.

## Install

Requirements: Docker with Compose v2, and a reverse proxy with HTTPS in front of the app (the auth cookie is `Secure`).

```sh
git clone https://github.com/Zapharaos/fihub-backend.git
cd fihub-backend/deploy
cp .env.example .env && chmod 600 .env
openssl rand -base64 48   # for POSTGRES_PASSWORD, FIHUB_REDIS_PASSWORD, FIHUB_JWT_SIGNING_KEY, FIHUB_INTERNAL_SERVICE_TOKEN
openssl rand -base64 32   # for FIHUB_ENCRYPTION_KEY
```

Fill in `.env` (public URL, secrets, version), then:

```sh
./deploy.sh v0.1.0
```

The app listens on `FIHUB_PORT` (default `8080`). Point your reverse proxy to it.

**Back up `FIHUB_ENCRYPTION_KEY` outside the server.** Without it the stored bank credentials cannot be read, even from a backup.

## How it starts

1. `postgres` and `redis` start and become healthy.
2. `migrate` applies the migrations of the deployed version once, then exits.
3. `fihub` starts only if the migrations succeeded.
4. `fihub-ui` starts once `fihub` is healthy, and serves the whole app (`/api` included) on one port.

## Update

```sh
./deploy.sh v0.4.2           # same tag for backend and UI
./deploy.sh v0.4.2 v0.4.1    # different UI tag
```

Each run first dumps the database to `backups/` (the last 20 are kept), records the current tags, then pulls and restarts.

## Roll back

```sh
./deploy.sh rollback                                   # previous tags
./deploy.sh restore backups/fihub-...-v0.4.1.sql.gz    # if the bad version migrated the database
```

Migrations are not reverted automatically: restore the dump taken right before the bad deployment.

## Configuration

- Everything in `config/fihub-monolith.toml` can be overridden from `.env` with the `FIHUB_` prefix
  (e.g. `FIHUB_LOGGER_LEVEL=info`). You never need to edit the TOML file.
- `FIHUB_TRUSTED_PROXIES`: number of proxies in front of the API, the UI included. With one reverse proxy it is `2`.
  Add 1 per extra proxy (tunnel, CDN). A wrong value breaks the per-IP rate limits (login, bank callback).
- Bank connections (Enable Banking): declare `<FIHUB_PUBLIC_URL>/api/v1/bank/callback` as redirect URL in your
  Enable Banking application. This route must be reachable without any extra authentication layer.
- `postgres` and `redis` are pinned to a major version. Upgrading Postgres to a new major needs a dump and a restore.
  If you run an image auto-updater, exclude this stack: the tag in `.env` is the source of truth.

## Host-specific settings

`docker compose` automatically merges a `compose.override.yml` placed next to `compose.yml`. It is ignored by git:
put there what only concerns your server (reverse proxy labels and networks, no published port...). Example:

```yaml
services:
  fihub-ui:
    ports: !reset []          # reached through the reverse proxy network only
    networks: [proxy]
networks:
  proxy:
    external: true
```

## Private images

Only needed if you publish the images from a private fork: create a GitHub token (classic) with the `read:packages`
scope only, then `docker login ghcr.io -u <github-user>` with the token as password.
