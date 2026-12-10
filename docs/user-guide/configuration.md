# Configuration

## Principe

- Chaque processus lit son fichier TOML : `config/fihub-monolith.toml` (monolithe) ou `config/fihub-<service>.toml`.
  Ces fichiers documentent chaque clé et sa valeur par défaut. **Ne les modifiez pas pour votre environnement.**
- Toute clé peut être surchargée par une variable d'environnement préfixée `FIHUB_` (ex. `HTTP_SERVER_PORT` ->
  `FIHUB_HTTP_SERVER_PORT`), typiquement dans le fichier `.env` à la racine.
- Le `.env` contient aussi les réglages des conteneurs : `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`,
  `POSTGRES_HOST`, `POSTGRES_PORT`, `FIHUB_REDIS_PASSWORD`.
- Les durées utilisent le format Go (`30s`, `15m`, `6h`).

## Secrets obligatoires en production

Hors `APP_ENV=development`, les services refusent de démarrer sans eux. Ne les commitez jamais.

| Variable | Rôle | Génération |
|---|---|---|
| `FIHUB_JWT_SIGNING_KEY` | Signature HS256 des JWT (auth), >= 32 octets, identique sur toutes les instances | `openssl rand -base64 48` |
| `FIHUB_INTERNAL_SERVICE_TOKEN` | Authentifie les appels gRPC entre services, >= 32 octets, même valeur partout | `openssl rand -base64 48` |
| `FIHUB_ENCRYPTION_KEY` | Chiffre (AES-256-GCM) les identifiants de comptes (clés API d'exchange), 32 octets en base64 | `openssl rand -base64 32` |
| `FIHUB_REDIS_PASSWORD` | Mot de passe Redis (aussi utilisé par le conteneur) | |

Rotation de la clé de chiffrement : incrémentez `FIHUB_ENCRYPTION_KEY_VERSION` et placez les anciennes clés dans
`FIHUB_ENCRYPTION_PREVIOUS_KEYS` (`version:clebase64,...`) tant que des secrets en dépendent.

## Variables principales

### Général et serveur HTTP

| Clé | Défaut | Description |
|---|---|---|
| `APP_ENV` | `production` | `production` ou `development` |
| `LOGGER_LEVEL` | `debug` | `debug`, `info`, `warn`, `error` |
| `DEFAULT_LANGUAGE` | `en` | Langue par défaut (traductions `en`, `fr`) |
| `DEPLOYMENT_MODE` | `monolith` | `monolith` ou `microservices` |
| `API_BASE_PATH` | `/api/v1` | Préfixe des routes |
| `HTTP_SERVER_PORT` | `8080` | Port HTTP |
| `HTTP_SERVER_ENABLE_TLS`, `HTTP_SERVER_TLS_FILE_CRT`, `HTTP_SERVER_TLS_FILE_KEY` | `false` | TLS natif |
| `HTTP_SERVER_API_ENABLE_CORS` / `CORS_ALLOWED_ORIGIN` | `true` / `http://localhost:4200` | Origines autorisées (séparées par des virgules) |
| `HTTP_SERVER_API_ENABLE_SECURITY` | `true` | `false` désactive toute authentification (à éviter) |
| `HTTP_SERVER_API_ENABLE_GATEWAY_MODE` | `false` | Le JWT n'est plus validé : uniquement derrière une passerelle qui le valide |
| `HTTP_SERVER_API_TRUSTED_PROXIES` | `0` | Nombre de reverse proxies de confiance (IP réelle pour le rate limiting) |
| `AUTH_COOKIE_SECURE` / `AUTH_COOKIE_SAMESITE` / `AUTH_COOKIE_DOMAIN` | auto / `strict` / vide | Cookie d'authentification |

### Limites de débit

| Clés | Défaut | Portée |
|---|---|---|
| `LOGIN_RATE_LIMIT` / `LOGIN_RATE_WINDOW` | 10 / `1m` | `POST /auth/token`, par IP |
| `OTP_REQUEST_RATE_LIMIT` / `_WINDOW` | 3 / `24h` | Demandes d'OTP, par IP |
| `OTP_INPUT_ATTEMPT_LIMIT` / `_WINDOW` | 5 / `30m` | Saisies d'OTP, par IP |
| `PORTFOLIO_RATE_LIMIT` / `_WINDOW` | 6 / `1m` | `POST /portfolio/refresh`, par utilisateur |
| `PRICING_RATE_LIMIT` / `_WINDOW` | 30 / `1m` | Rafraîchissement des prix, recherche d'actifs |
| `SYNC_RATE_LIMIT` / `_WINDOW` | 6 / `1m` | `sync/run` et `sync/test` |

### Bases de données

`POSTGRES_HOST` (`postgres`), `POSTGRES_PORT`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` (`fihub`),
`POSTGRES_MAX_OPEN_CONNS`, `POSTGRES_MAX_IDLE_CONNS`, `POSTGRES_MAX_IDLE_TIME` ;
`REDIS_HOST` (`redis`), `REDIS_PORT`, `REDIS_PASSWORD`, `REDIS_DB`, `REDIS_POOL_SIZE`.
Hors Docker, utilisez `localhost` pour les hôtes.

### OTP et e-mails

`OTP_LENGTH` (6), `OTP_DURATION` (`30m`), `OTP_FINAL_REQUEST_DURATION` (`15m`).
`EMAIL_PROVIDER` : `sendgrid` (`SENDGRID_API_KEY`, `SENDGRID_SENDER_NAME`, `SENDGRID_SENDER_EMAIL`) ou `brevo`
(`BREVO_API_KEY`, `BREVO_SENDER_NAME`, `BREVO_SENDER_EMAIL`). Sans clé valide, les OTP ne peuvent pas être envoyés.

### GeoIP

`GEOIP_DB_PATH` (`data/geoip/ip-to-country.mmdb`) : base pays au format MaxMind (ex. DB-IP « IP to Country Lite »),
non versionnée. Sans elle, le pays des sessions reste vide. `GEOIP_DEV_COUNTRY` (ex. `FR`) attribue un pays aux IP
locales/privées pour tester en développement.

### Audit

`AUDIT_RETENTION_DAYS` (365) : purge quotidienne des événements plus anciens.

### Synchronisation (service sync)

| Clé | Défaut | Description |
|---|---|---|
| `SYNC_WORKERS` | 2 | Synchronisations simultanées |
| `SYNC_INTERVAL` | `6h` | Délai entre deux synchronisations automatiques (`auto_sync`) |
| `SYNC_SCHEDULER_PERIOD` / `SYNC_POLL_INTERVAL` | `1m` / `5s` | Planificateur / file d'attente |
| `SYNC_RUN_TIMEOUT` | `1h` | Durée max d'une synchronisation |
| `SYNC_OVERLAP` | `24h` | Recouvrement pour récupérer les enregistrements tardifs (dédupliqués) |
| `BINANCE_BASE_URL`, `BINANCE_HISTORY_START` | `2017-07-01` | Binance |
| `ESPLORA_BASE_URL` | `https://mempool.space/api` | Portefeuilles Bitcoin |
| `ETHERSCAN_BASE_URL`, `ETHERSCAN_API_KEY` | vide | Portefeuilles EVM ; **le fournisseur Ethereum est indisponible sans clé** |

### Prix (service pricing)

`PRICING_REFRESH_HOUR` (22, UTC) : rafraîchissement quotidien des cours et taux de change.
`PRICING_SCHEDULER_PERIOD`, `PRICING_PENDING_PERIOD`/`_BATCH`/`_LEASE`, `PRICING_STARTUP_DELAY`,
`PRICING_RUN_TIMEOUT`, `PRICING_ON_DEMAND_HISTORY_DAYS`, `PRICING_REQUEST_TIMEOUT`.
Fournisseurs : Yahoo Finance (`PRICING_YAHOO_BASE_URL`, `PRICING_YAHOO_MIN_INTERVAL`) et CoinGecko
(`PRICING_COINGECKO_BASE_URL`, `PRICING_COINGECKO_API_KEY` optionnelle, `PRICING_COINGECKO_MIN_INTERVAL`,
`PRICING_COINGECKO_HISTORY_DAYS`).

### Change (service transaction)

`FX_BASE_URL` (`https://api.frankfurter.dev/v1`, taux BCE gratuits sans clé), `FX_REQUEST_TIMEOUT_SECONDS` (10).

### Portefeuille et alertes (service portfolio)

`PORTFOLIO_POLL_PERIOD` (`10s`), `PORTFOLIO_BATCH_SIZE` (20), `PORTFOLIO_CLAIM_LEASE`, `PORTFOLIO_RUN_TIMEOUT`.
Alertes : `PORTFOLIO_ALERT_SYNC_FAILURES` (3 échecs consécutifs), `PORTFOLIO_ALERT_SYNC_MAX_AGE` (`48h`),
`PORTFOLIO_ALERT_PRICE_MAX_AGE` (`168h`), `PORTFOLIO_ALERT_MOVE_LOOKBACK_DAYS` (3). Le seuil de « forte variation »
est une préférence de l'utilisateur (5 % par défaut).

### Microservices

`<SERVICE>_MICROSERVICE_HOST` / `_PORT` pour `HEALTH` (50001), `USER` (50002), `AUTH` (50003), `SECURITY` (50004),
`BROKER` (50005), `TRANSACTION` (50006), `SYNC` (50007), `PRICING` (50008), `PORTFOLIO` (50009).
Ignorées en mode monolithe.
