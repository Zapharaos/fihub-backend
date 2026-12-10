# Dépannage

| Symptôme | Cause probable | Solution |
|---|---|---|
| Un service refuse de démarrer (secret manquant) | `APP_ENV` vaut `production` par défaut | Définir `FIHUB_JWT_SIGNING_KEY`, `FIHUB_INTERNAL_SERVICE_TOKEN`, `FIHUB_ENCRYPTION_KEY`, `FIHUB_REDIS_PASSWORD`, ou `FIHUB_APP_ENV=development` en local |
| Erreurs SQL « relation does not exist » | Migrations non appliquées | Lancer `goose ... up` (PostgreSQL publié via `docker-compose.local.yml`) |
| `goose` n'atteint pas `localhost:5432` | PostgreSQL non publié par défaut | Ajouter `-f docker-compose.local.yml` |
| Connexion refusée à `postgres`/`redis`/`auth`... hors Docker | Hôtes par défaut = noms Docker | `FIHUB_POSTGRES_HOST=localhost`, `FIHUB_REDIS_HOST=localhost`, `FIHUB_*_MICROSERVICE_HOST=localhost` |
| `401 Unauthorized` | Jeton absent, expiré ou révoqué | Se reconnecter ; envoyer `Authorization: Bearer <jeton>` |
| `403` sur POST/PUT/DELETE depuis un navigateur | En-tête CSRF absent avec cookie | Ajouter `X-Requested-With: fihub` |
| `401` avec un jeton MCP sur `/user/me/sessions`, `/mcp`, `/password` | Interdit aux jetons personnels | Utiliser un JWT de session |
| `429 Too Many Requests` | Limite de débit | Attendre la fenêtre ; derrière un proxy, régler `HTTP_SERVER_API_TRUSTED_PROXIES` |
| Erreur CORS dans le navigateur | Origine non autorisée | `FIHUB_CORS_ALLOWED_ORIGIN` |
| Cookie non conservé en HTTP local | `Secure` actif | `FIHUB_APP_ENV=development` ou `FIHUB_AUTH_COOKIE_SECURE=false` |
| Aucun e-mail OTP reçu | Clé SendGrid/Brevo invalide | Configurer `EMAIL_PROVIDER` et la clé correspondante |
| Pays des sessions vide | Base GeoIP absente ou IP locale | Déposer `data/geoip/ip-to-country.mmdb` ; `FIHUB_GEOIP_DEV_COUNTRY=FR` en local |
| Fournisseur Ethereum absent de `/sync/providers` | Pas de clé Etherscan | `FIHUB_ETHERSCAN_API_KEY` |
| Prix manquants / alerte « prix manquant » | Actif non trouvé chez Yahoo/CoinGecko, quota | Vérifier l'alias de l'actif, rafraîchir, ou saisir un prix manuel ; clé CoinGecko optionnelle |
| Import : `preset undetected` | En-têtes non reconnus | Choisir un preset explicite ou `generic` avec `mapping` |
| Portefeuille pas à jour | Recalcul asynchrone en cours | `GET /portfolio/status`, puis `POST /portfolio/refresh` |
| Impossible de déchiffrer des identifiants après rotation | Ancienne clé retirée | Renseigner `FIHUB_ENCRYPTION_PREVIOUS_KEYS` |
| Routes d'administration refusées | Aucun rôle attribué | Attribuer `superadmin` (voir [Authentification](authentification.md#rôles-et-permissions)) |

Pour plus de détails, passez `FIHUB_LOGGER_LEVEL=debug` et consultez les logs (`docker compose logs -f`).
