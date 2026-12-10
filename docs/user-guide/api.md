# Référence de l'API

Préfixe : `/api/v1`. Format JSON. La documentation détaillée (schémas, paramètres) se génère avec `make swagger` (fichiers `docs/swagger.yaml` et client Angular `docs/angular/`, non versionnés).

## Public

| Méthode | Route | Rôle |
|---|---|---|
| GET | `/health` | État des services |
| POST | `/auth/token` | Connexion |
| POST | `/auth/logout` | Déconnexion |
| POST | `/auth/register/otp`, `/auth/register/otp/validate`, `/auth/register/` | Inscription |
| POST/PUT | `/auth/password/reset/otp`, `/otp/validate`, `/auth/password/reset/` | Mot de passe oublié |

## Utilisateur

| Méthode | Route | Rôle |
|---|---|---|
| GET/PUT/DELETE | `/user/me` | Profil (suppression du compte incluse) |
| PUT | `/user/me/preferences` | Préférences (devise d'analyse, seuils d'alerte...) |
| GET/POST/DELETE | `/user/me/avatar` | Avatar |
| GET/DELETE | `/user/me/sessions`, `/user/me/sessions/{id}` | Sessions |
| GET/POST/DELETE | `/user/me/mcp/tokens`, `/{id}` | Jetons MCP |
| POST/PUT | `/user/me/password/otp`, `/otp/validate`, `/user/me/password` | Changement de mot de passe |
| GET | `/user/{id}` | Utilisateur par id |

## Notifications et audit

| Méthode | Route |
|---|---|
| GET | `/notification`, `/notification/unread-count` |
| PUT | `/notification/read-all`, `/notification/{id}/read` |
| DELETE | `/notification/{id}` |
| GET | `/audit/events`, `/audit/suspicious-logins`, `/audit/logins-by-country` |

## Courtiers (brokers)

| Méthode | Route | Rôle |
|---|---|---|
| GET/POST | `/broker` | Lister / créer (admin) |
| GET/PUT/DELETE | `/broker/{id}` | Détail / modifier / supprimer |
| POST, GET/PUT/DELETE | `/broker/{id}/image`, `/broker/{id}/image/{image_id}` | Logo |
| GET/POST | `/broker/user` | Courtiers de l'utilisateur |
| DELETE | `/broker/{id}/user` | Retirer un courtier de l'utilisateur |

## Comptes

| Méthode | Route | Rôle |
|---|---|---|
| GET/POST | `/account` | Lister / créer |
| GET/PUT/DELETE | `/account/{id}` | Détail / modifier / supprimer |
| GET/PUT/DELETE | `/account/{id}/credentials` | Identifiants chiffrés (clés API) |
| GET/PUT/DELETE | `/account/{id}/sync` | Réglages de synchronisation |
| POST | `/account/{id}/sync/run`, `/account/{id}/sync/test` | Lancer / tester |
| GET | `/account/{id}/sync/runs`, `/account/{id}/balances` | Historique, soldes |
| GET | `/sync/providers`, `/sync/runs`, `/sync/runs/{id}` | Fournisseurs et historique global |
| GET | `/admin/sync/runs`, `/admin/sync/stats` | Admin (`admin.sync.read`) |

## Transactions et imports

| Méthode | Route | Rôle |
|---|---|---|
| GET/POST | `/transaction` | Lister / créer |
| GET | `/transaction/export`, `/transaction/stats` | Export, statistiques |
| GET/PUT/DELETE | `/transaction/{id}`, GET `/transaction/{id}/detail` | Détail / modifier / supprimer |
| GET | `/import`, `/import/presets`, `/import/template` | Historique, formats, modèle |
| POST | `/import/preview`, `/import/{id}/commit` | Prévisualiser / valider |
| DELETE | `/import/{id}` | Annuler un import |

## Actifs et prix

| Méthode | Route | Rôle |
|---|---|---|
| GET | `/assets/search` | Recherche (Yahoo / CoinGecko) |
| GET/POST | `/asset`, GET `/asset/aliases` | Lister / créer, alias |
| GET/PUT/DELETE | `/asset/{id}`, PUT `/asset/{id}/alias` | Détail, alias |
| GET/PUT | `/asset/{id}/prices` | Historique / prix manuel |
| DELETE | `/asset/{id}/prices/{date}` | Supprimer un prix manuel |
| POST | `/asset/{id}/prices/refresh`, `/asset/prices/refresh` | Rafraîchir |

## Portefeuille et analyse

| Méthode | Route |
|---|---|
| GET | `/portfolio/status`, `/portfolio/positions`, `/portfolio/positions/{id}` |
| POST | `/portfolio/refresh` |
| GET | `/portfolio/series`, `/allocation`, `/performance`, `/top-flop`, `/income` |
| GET | `/portfolio/tax/{year}` (rapport fiscal) |
| GET | `/portfolio/accounts`, `/portfolio/accounts/{id}`, `/portfolio/brokers` |
| GET | `/analysis/positions`, `/analysis/portfolio`, `/analysis/signals` |
| GET/PUT | `/analysis/settings`, `/analysis/targets` |
| GET, PUT | `/analysis/benchmarks`, `/analysis/benchmarks/{asset_id}` |
| POST | `/analysis/simulate-sale`, `/analysis/rebalance` |


## Sécurité (admin)

| Méthode | Route |
|---|---|
| GET/POST, GET/PUT/DELETE | `/security/permission`, `/security/permission/{id}` |
| GET/POST, GET/PUT/DELETE | `/security/role`, `/security/role/{id}` |
| GET/PUT | `/security/role/{id}/permission` |
| GET/PUT/DELETE | `/security/role/{id}/user` |
| GET, GET/PUT | `/security/role/user`, `/security/role/user/{id}` |
