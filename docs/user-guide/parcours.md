# Parcours courants

Les exemples supposent `TOKEN` contenant votre JWT et `API=http://localhost:8080/api/v1`.

## 1. Préparer ses comptes

1. Choisissez un courtier : `GET $API/broker` (la création de courtiers est réservée aux administrateurs).
2. Créez un compte :
   ```bash
   curl -X POST $API/account -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
     -d '{"broker_id":"<uuid>","name":"PEA Boursorama","type":"pea","currency":"EUR","opened_at":"2020-01-31","track_cash":false}'
   ```
   Types : `bank`, `brokerage`, `exchange`, `wallet`, `other`, `pea`, `pea_pme`, `cto`, `assurance_vie`, `per`,
   `savings`. `track_cash` : `true` si les flux externes sont les dépôts/retraits, `false` si ce sont les achats/ventes.

## 2. Saisir des transactions

`POST $API/transaction` avec compte, actif, date, `transaction_type`, `quantity`, `price`, `currency`, `fee`,
`fee_currency`, `notes`. Types : `BUY`, `SELL`, `DEPOSIT`, `WITHDRAWAL`, `DIVIDEND`, `INTEREST`, `FEE`,
`TRANSFER_IN`, `TRANSFER_OUT`, `STAKING_REWARD`, `SPLIT`, `SAVEBACK`, `ROUND_UP`, `SAVINGS_PLAN`.
Les montants sont des chaînes décimales (`"0.5"`). Trouvez ou créez l'actif via `GET $API/assets/search?...` et
`POST $API/asset`. Export : `GET $API/transaction/export`.

## 3. Importer un fichier (CSV / XLSX)

1. Formats disponibles : `GET $API/import/presets` — `generic`, `binance_trades`, `binance_transactions`,
   `ledger_live`, `trade_republic` (ou `auto` pour la détection d'après les en-têtes).
2. Modèle générique : `GET $API/import/template?format=csv|xlsx&lang=fr`.
3. Prévisualisation (rien n'est encore enregistré) :
   ```bash
   curl -X POST $API/import/preview -H "Authorization: Bearer $TOKEN" \
     -F file=@export.csv -F account_id=<uuid> -F preset=auto
   ```
   Pour `generic` avec des colonnes non standard, ajoutez `-F mapping='<ImportMapping JSON>'`.
   Chaque ligne a un statut et éventuellement un code d'erreur (`date-invalid`, `quantity-invalid`,
   `type-unknown`, `asset-missing`, `currency-invalid`, `isin-invalid`...).
4. Validation : `POST $API/import/{id}/commit` (corps optionnel listant les lignes à ignorer).
5. Historique : `GET $API/import` ; annulation (supprime les transactions importées) : `DELETE $API/import/{id}`.

## 4. Synchroniser automatiquement

1. Fournisseurs : `GET $API/sync/providers`.
   | Fournisseur | Type de compte | Configuration |
   |---|---|---|
   | `binance` | `exchange` | Identifiants API (lecture seule recommandée) |
   | Bitcoin | `wallet` | Adresses |
   | Ethereum (EVM) | `wallet` | Adresses + chaînes ; nécessite `ETHERSCAN_API_KEY` côté serveur |
   | Agrégateur bancaire (PSD2) | `bank` | |
2. Identifiants (exchange) : `PUT $API/account/{id}/credentials` avec
   `{"kind":"api_key","api_key":"...","api_secret":"..."}`. Ils sont chiffrés et jamais renvoyés en clair.
3. Réglages : `PUT $API/account/{id}/sync` avec `{"provider":"bitcoin","config":{"addresses":["bc1..."]},"auto_sync":true}`.
4. `POST $API/account/{id}/sync/test` pour vérifier, puis `POST .../sync/run`.
5. Suivi : `GET $API/account/{id}/sync/runs`, `GET $API/sync/runs/{id}`, soldes `GET $API/account/{id}/balances`.

Avec `auto_sync`, une synchronisation est relancée `SYNC_INTERVAL` après le dernier succès. Les doublons sont
évités grâce aux identifiants externes.

## 5. Prix des actifs

Les cours de clôture et taux de change sont rafraîchis chaque jour après `PRICING_REFRESH_HOUR` (UTC), et
l'historique d'un actif est récupéré automatiquement après sa première transaction. Vous pouvez aussi :
`POST $API/asset/{id}/prices/refresh`, définir un prix manuel (`PUT $API/asset/{id}/prices`) pour un actif non
coté, ou le supprimer (`DELETE $API/asset/{id}/prices/{date}`).

## 6. Portefeuille et analyse

Le portefeuille est recalculé en tâche de fond après chaque changement (polling `PORTFOLIO_POLL_PERIOD`).
- État du calcul : `GET $API/portfolio/status` ; forcer : `POST $API/portfolio/refresh`.
- Positions, séries, allocation, performance, top/flop, revenus : `GET $API/portfolio/...`.
- Rapport fiscal annuel : `GET $API/portfolio/tax/2026`.
- Analyse : signaux, indices de référence, allocation cible, simulation de vente et rééquilibrage sous `/analysis`.
- La devise d'analyse se règle dans les préférences (`PUT $API/user/me/preferences`) ; les conversions utilisent
  les taux BCE (Frankfurter).

Des notifications (`/notification`) signalent synchronisations en échec, prix manquants et fortes variations.
