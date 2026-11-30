# BookStorage (FR)

**BookStorage** est une application web de suivi de lectures personnelles. Suivez vos romans, mangas, webtoons, light novels et plus encore.

_🇬🇧 [English version](./README.md)_

![Go](https://img.shields.io/badge/Go-1.25+-00ADD8?logo=go&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-3-003B57?logo=sqlite&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-green)

---

## Présentation

BookStorage est une application web **auto-hébergée** pour centraliser et suivre vos lectures. Évaluations, notes, statistiques, bibliothèques communautaires, mode sombre, PWA, raccourcis clavier — tout s'exécute **chez vous** avec une base **SQLite** ou **PostgreSQL**.

### Fonctionnalités

- Bibliothèque multi-formats (romans, mangas, webtoons, light novels…)
- Notes, statistiques, bibliothèques publiques
- Bibliothèque physique : meubles en 3D, emplacement de chaque tome, création possible à partir d'une photo
- Mode sombre, interface multilingue (FR/EN/DE/ES/IT/PT), PWA installable
- PWA mobile avec tableau de bord simplifié et chapitres +/-
- Export/import (CSV, JSON) + import MyAnimeList et AniList
- Recommandations AniList, intégration catalogue
- Panel admin, métriques Prometheus, Google OAuth

---

## Démarrage rapide

**Prérequis :** Go 1.25+, GCC (CGO pour SQLite).

```bash
git clone https://github.com/LGARRABOS/BookStorage.git
cd BookStorage
go run ./cmd/bookstorage
```

Ouvrez **http://127.0.0.1:5000**

---

## Production (Linux)

```bash
git clone https://github.com/LGARRABOS/BookStorage.git
cd BookStorage
sudo ./deploy/install.sh
bsctl start
```

`install.sh` génère un `.env` avec `BOOKSTORAGE_ENV=production`, une clé secrète et un mot de passe superadmin aléatoires (affiché une seule fois). Vérifiez aussi :

| Variable | Recommandation |
|----------|----------------|
| `BOOKSTORAGE_ENABLE_HSTS` | `true` derrière HTTPS |
| `BOOKSTORAGE_TRUST_PROXY` | `true` si reverse-proxy de confiance |
| `BOOKSTORAGE_POSTGRES_URL` | `sslmode=require` si la DB est sur Internet ; `disable` OK sur IP LAN privées |

Checklist post-install : changer le mot de passe superadmin si besoin, activer HSTS, lancer `./scripts/ci/security_smoke.sh` contre l’instance.


### Scan de bibliothèque par photo (optionnel)

La bibliothèque physique peut créer un meuble à partir de photos : un modèle de vision lit les tranches, BookStorage les rapproche de votre collection, et vous validez le résultat en 3D avant tout enregistrement. Désactivé tant qu'aucun fournisseur n'est configuré.

| Variable | Description |
|----------|-------------|
| `BOOKSTORAGE_VISION_PROVIDER` | `anthropic` (API Claude) ou `ollama` (modèle local). Vide = désactivé |
| `BOOKSTORAGE_ANTHROPIC_API_KEY` | Clé API pour `anthropic` (sinon `ANTHROPIC_API_KEY`) |
| `BOOKSTORAGE_OLLAMA_URL` | Serveur Ollama, par défaut `http://127.0.0.1:11434` |
| `BOOKSTORAGE_VISION_MODEL` | Modèle à utiliser. Par défaut : `claude-opus-5-5` / `qwen2.5vl:7b` |

Avec `anthropic`, les photos sont envoyées à l'API Anthropic. Avec `ollama`, elles ne quittent pas votre réseau.

Les administrateurs peuvent aussi tout régler depuis l'interface web, dans **Administration › Scan photo** (avec un test de connexion). Les valeurs enregistrées là remplacent les variables d'environnement et s'appliquent sans redémarrage.

---

## Documentation

La documentation complète est disponible sur le **[Wiki](https://github.com/LGARRABOS/BookStorage/wiki)** :

- [Installation](https://github.com/LGARRABOS/BookStorage/wiki/Installation) — mise en place développement et production
- [Configuration](https://github.com/LGARRABOS/BookStorage/wiki/Configuration) — variables d'environnement, OAuth, PostgreSQL
- [Usage](https://github.com/LGARRABOS/BookStorage/wiki/Usage) — tableau de bord, PWA, export/import, raccourcis
- [Référence API](https://github.com/LGARRABOS/BookStorage/wiki/API-Reference) — endpoints REST
- [Spécification OpenAPI](./docs/openapi.yaml) — schéma API (jetons Bearer, bulk, webhooks)
- [Organisation backend](./docs/architecture-backend.md) — packages Go, conventions de fichiers
- [Architecture](https://github.com/LGARRABOS/BookStorage/wiki/Architecture) — stack technique, structure du projet
- [Database](https://github.com/LGARRABOS/BookStorage/wiki/Database) — schéma, migrations, recherche plein texte
- [Authentication & Security](https://github.com/LGARRABOS/BookStorage/wiki/Authentication-and-Security) — authentification, sessions, sécurité
- [CI / CD](https://github.com/LGARRABOS/BookStorage/wiki/CI-CD) — pipeline, déploiement, CLI bsctl
- [Troubleshooting](https://github.com/LGARRABOS/BookStorage/wiki/Troubleshooting) — problèmes courants et solutions

---

## Intégrations optionnelles

- **[BookStorage-Discord](https://github.com/LGARRABOS/BookStorage-Discord)** — bot Discord optionnel pour actions rapides (`/reading`, `/stats`, `/chapter`). Non requis pour installer ou utiliser BookStorage.

---

## Licence

[MIT License](./LICENSE)
