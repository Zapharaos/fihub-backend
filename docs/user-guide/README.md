# Guide utilisateur fihub-backend

Ce guide explique comment installer, configurer, lancer et utiliser le backend fihub (API REST `/api/v1`
et services gRPC internes).

| Page | Contenu |
|------|---------|
| [Installation et lancement](installation.md) | Prérequis, Docker, monolithe vs microservices, migrations, exécution sans Docker |
| [Configuration](configuration.md) | Fichiers `config/*.toml`, surcharge par `FIHUB_*`, secrets obligatoires, variables principales |
| [Authentification et sécurité](authentification.md) | Inscription par OTP, connexion JWT / cookie, CSRF, sessions, jetons MCP, rôles et permissions |
| [Référence de l'API](api.md) | Liste des routes par domaine |
| [Parcours courants](parcours.md) | Comptes, transactions, import de fichiers, synchronisation, prix, portefeuille, analyse |
| [Dépannage](depannage.md) | Problèmes fréquents et solutions |

La spécification OpenAPI complète se génère localement avec `make swagger` (sortie dans `docs/`, dossier non versionné).
