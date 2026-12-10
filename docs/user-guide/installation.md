# Installation et lancement

## Prérequis

- Docker avec Compose, et `make` (sous Windows, privilégier WSL).
- Go 1.27 pour lancer ou tester hors Docker.
- [goose](https://github.com/pressly/goose) pour les migrations : `go install github.com/pressly/goose/v3/cmd/goose@latest`.
- Optionnel (développement) : `protoc` + plugins gRPC (`make proto-gen`), `mockgen` (`make mocks`), `swag` (`make swagger`).

## Deux modes de déploiement

Le backend est découpé en services (`cmd/<service>`) : `api` (passerelle HTTP), `auth`, `user`, `security`,
`health`, `broker`, `transaction`, `sync`, `pricing`, `portfolio`. Ils communiquent toujours en gRPC.

| | Monolithe (défaut) | Microservices |
|---|---|---|
| Processus | un seul `fihub` (`cmd/fihub`) | un par service |
| Configuration | `config/fihub-monolith.toml` | `config/fihub-<service>.toml` |
| Compose | `docker-compose.monolith.yml` (+ `.monolith.dev.yml`) | `docker-compose.yml` (+ `.dev.yml`) |
| Make | `make <cible>` | `make <cible> MODE=microservices` |

Le mode est choisi par `DEPLOYMENT_MODE` (`monolith` ou `microservices`). Dans les deux cas, seule l'API HTTP est
exposée, sur le port `8080`.

## Démarrage rapide (monolithe, Docker)

1. Créez un fichier `.env` à la racine (voir [Configuration](configuration.md)). Minimum en local :
   ```env
   FIHUB_APP_ENV=development
   POSTGRES_USER=postgres
   POSTGRES_PASSWORD=postgres
   POSTGRES_DB=fihub
   FIHUB_REDIS_PASSWORD=change-me
   ```
2. Lancez PostgreSQL, Redis et le backend avec rechargement à chaud (Air) :
   ```bash
   make dev-bd
   ```
3. Appliquez les migrations. PostgreSQL n'est pas publié sur l'hôte par défaut : ajoutez l'override local
   `docker-compose.local.yml` (publie `127.0.0.1:5432`), puis :
   ```bash
   goose -dir migrations postgres "host=localhost port=5432 user=postgres password=postgres dbname=fihub sslmode=disable" up
   ```
   À refaire après chaque nouvelle migration.
4. Vérifiez : `curl http://localhost:8080/api/v1/health`.

L'interface web (dépôt `fihub-ui`) se lance avec `npm install && npm start` et s'ouvre sur http://localhost:4200.

## Cibles Make

| Cible | Effet |
|---|---|
| `make build` / `build-plain` | Construit les images |
| `make db` | Démarre seulement PostgreSQL et Redis |
| `make dev` / `dev-d` / `dev-b` / `dev-bd` | Images de dev avec Air (`d` : détaché, `b` : build avant) |
| `make prod` / `prod-d` / `prod-b` / `prod-bd` | Images de production |
| `make monolith` / `monolith-bd` | Monolithe de production quel que soit `MODE` |
| `make build-monolith` | Binaire `bin/fihub` |
| `make run-monolith` | `go run ./cmd/fihub` |
| `make proto-gen`, `make mocks`, `make swagger` | Génération de code / de la doc OpenAPI |

## Sans Docker

Démarrez les bases (`make db` + `docker-compose.local.yml`), puis :

- **Monolithe** : `FIHUB_APP_ENV=development FIHUB_POSTGRES_HOST=localhost FIHUB_REDIS_HOST=localhost go run ./cmd/fihub`
- **Microservices** : chaque service dans son terminal avec `FIHUB_DEPLOYMENT_MODE=microservices`
  (`go run ./cmd/user`, `go run ./cmd/auth`, ..., `go run ./cmd/api` en dernier) et les variables
  `FIHUB_*_MICROSERVICE_HOST=localhost` (les valeurs par défaut sont les noms de services Docker).

Lancez toujours depuis la racine du dépôt : les fichiers `config/` et `data/geoip/` sont lus en chemin relatif.

## Production

Même `.env`, sans `FIHUB_APP_ENV=development`, avec les secrets obligatoires (voir [Configuration](configuration.md)) :

```bash
make prod-bd                      # monolithe
make prod-bd MODE=microservices   # un conteneur par service
```

## Tests

```bash
go test ./...
```
