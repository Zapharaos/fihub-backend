# Authentification et sécurité

Toutes les routes sauf `/health` et `/auth/*` exigent un jeton (sauf si `HTTP_SERVER_API_ENABLE_SECURITY=false`).

## Inscription (OTP par e-mail)

1. `POST /api/v1/auth/register/otp?lang=fr` avec `{"email": "..."}` -> renvoie un `request_id` et `expires_at` ;
   un code est envoyé par e-mail.
2. `POST /api/v1/auth/register/otp/validate` avec `{"identifier": "<request_id>", "otp": "123456"}`.
3. `POST /api/v1/auth/register/` avec `email`, `password`, `confirmation`, `checkbox: true` (acceptation des
   conditions) et `otp_request_id`.

## Connexion

```bash
curl -X POST http://localhost:8080/api/v1/auth/token \
  -H 'Content-Type: application/json' \
  -d '{"email":"moi@exemple.fr","password":"..."}'
```

La réponse contient le JWT (chaîne JSON) et pose aussi un cookie HttpOnly `fihub_token`.

- **Clients API** : envoyez `Authorization: Bearer <jeton>` (le préfixe `Bearer` est facultatif). Le jeton dans
  l'URL n'est pas accepté.
- **Navigateurs** : le cookie suffit, mais toute requête modifiante (POST, PUT, DELETE...) authentifiée par cookie
  doit porter l'en-tête `X-Requested-With: fihub`, sinon réponse `403` (protection CSRF).

`POST /api/v1/auth/logout` révoque la session courante et efface le cookie.

## Mot de passe

- **Oublié** : `POST /auth/password/reset/otp` -> `POST /auth/password/reset/otp/validate` ->
  `PUT /auth/password/reset` (`user_id`, `otp_request_id`, `password`, `confirmation`).
- **Changement (connecté)** : même séquence sous `/user/me/password/otp`, `/otp/validate`, puis `PUT /user/me/password`.

Les demandes et saisies d'OTP sont limitées par IP (voir [Configuration](configuration.md)).

## Sessions

- `GET /user/me/sessions` : appareils connectés (user-agent, IP, pays via GeoIP).
- `DELETE /user/me/sessions/{id}` : révoque une session ; `DELETE /user/me/sessions` : toutes les autres.
- Les connexions inhabituelles (nouveau pays...) génèrent des alertes ; voir `/audit/suspicious-logins`.

## Jetons MCP (accès personnel pour assistants IA)

- `POST /user/me/mcp/tokens` avec `{"name": "Claude Desktop", "expires_days": 90}` (`0` = sans expiration,
  omis = 90 jours, max 365). Le jeton en clair n'est renvoyé **qu'une seule fois**.
- `GET /user/me/mcp/tokens`, `DELETE /user/me/mcp/tokens/{id}`.
- Un jeton personnel s'utilise comme un JWT (`Authorization: Bearer`) mais ne peut jamais accéder aux routes de
  gestion des identifiants : `/user/me/sessions`, `/user/me/mcp`, `/user/me/password`.

## Rôles et permissions

Les droits d'administration reposent sur des permissions (ex. `admin.roles.read`, `admin.sync.read`) regroupées en
rôles. La migration initiale crée le rôle `superadmin` avec une permission joker, mais ne l'attribue à personne.
Pour désigner le premier administrateur, insérez la ligne en base :

```sql
INSERT INTO user_roles (user_id, role_id)
VALUES ('<uuid de l'utilisateur>', 'd2b1a126-f340-476d-a369-0d44d7af9f3f');
```

Ensuite, gérez rôles et permissions via `/security/role`, `/security/permission` et `/security/role/user/{id}`
(voir [API](api.md)). Une permission manquante renvoie `401`/`403`.

## Audit

Les actions sensibles (connexion, inscription, déconnexion, réinitialisation...) sont journalisées :
`GET /audit/events`, `/audit/suspicious-logins`, `/audit/logins-by-country`. Rétention : `AUDIT_RETENTION_DAYS`.
