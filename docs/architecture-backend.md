# Architecture backend BookStorage

Guide pour les contributeurs et agents : où placer du code neuf, et comment le découpage limite les régressions lors des mises à jour.

## Carte des packages

```
cmd/bookstorage/          → point d’entrée HTTP
internal/
  server/                 → HTTP, sessions, jobs, import/export, rendu templates
  catalog/                → clients externes (AniList, MangaDex, Open Library, BnF, Google Books)
  database/               → SQLite / PostgreSQL, schéma, migrations
  config/                 → Settings, .env, site.json
  i18n/                   → locales JSON
  mail/                   → envoi email (reset password)
  oauthgoogle/            → OAuth Google
  recommend/              → recommandations
  vision/                 → analyse de photos de bibliothèque (Claude API ou Ollama)
```

Dépendances typiques : `server` → `catalog` + `database` + `config`.  
Ne pas créer de cycles (ex. `catalog` ne doit pas importer `server`).

## Index agents

Le dossier `.cursor/` est ignoré par Git (voir `.gitignore`) : l’index n’est **pas versionné** et n’existe qu’en local, après génération avec `repomap build`.

Si l’index a été généré, lire avant de chercher dans le code :

1. `.cursor/index/MANIFEST.md`
2. `.cursor/index/SYMBOLS.md`
3. `.cursor/index/ENDPOINTS.md`

Après ajout / renommage / déplacement de symboles ou routes, le régénérer avec `repomap build`. Sinon, se référer à la structure des packages ci-dessus et à [`openapi.yaml`](./openapi.yaml) pour les routes de l’API.

## Conventions de nommage (`internal/server`)

Tout reste dans **`package server`** (pas de sous-packages pour l’instant).

| Préfixe / motif | Rôle |
|-----------------|------|
| `handlers_*.go` | Handlers HTTP HTML |
| `routes_*.go` | Enregistrement des routes par module (manga, anime, bd, tools) |
| `paths_*.go` | Constantes d’URL |
| `*_row.go` | Types ligne DB + `Scan` |
| `import_export_*_parse.go` | Parsing pur (CSV, XML, JSON) |
| `import_export_*_handlers.go` | Handlers HTTP import/export |
| `*_cover_resolve.go` / `*_cover_job.go` | Résolution covers + file d’enrichissement |
| `cover_job_controller.go` | Contrôleur de file partagé anime/BD |
| `webhooks_store.go` / `_worker.go` / `_handlers.go` | Feature webhooks découpée |
| `api*.go` | API REST JSON |
| `*_test.go` | Tests à côté du fichier source |

Dans `internal/database` : `sqlite_schema.go` (DDL SQLite), `migrations_list.go` (liste), `migrations.go` (runner).

Dans `internal/config` : `settings.go` (struct + validation), `config_load.go` (`Load`).

Modèle de référence déjà en place : `webauthn.go` + `webauthn_handlers.go` + `webauthn_store.go`, et `password_reset.go` + `handlers_password_reset.go`.

## Règle d’or pour les MAJ

**Nouveau code → nouveau fichier thématique**, pas dans un fichier déjà volumineux qui mélange HTTP + SQL + parsing.

Exemples :

- Nouveau format d’import BD → `import_export_bd_parse.go` (parse) + handlers existants.
- Nouveau job background → fichier `*_job.go` dédié, pas dans un handler admin.
- Nouvelle route module → `paths_*.go` + `routes_*.go` + `handlers_*.go`.

## Modules domaine (manga / anime / BD)

Chaque module suit :

```
paths_<module>.go
routes_<module>.go
handlers_<module>_*.go
*_row.go                 (si modèle DB dédié)
import_export_<module>*.go
```

## Bibliothèque physique

Meubles, étagères et rangements des tomes physiques (manga papier et BD).

| Fichier | Rôle |
|---------|------|
| `paths_library.go` / `routes_library.go` | URLs et routes HTML |
| `handlers_library.go` | Pages (accueil, meuble, configuration, non rangés) |
| `handlers_library_api.go` | API JSON des rangements (`/api/library/...`) |
| `library_row.go` | Types ligne DB |
| `library_scan.go` | Scan par photo : rapprochement avec la collection, page de revue, validation (ajout des tomes manquants, rangement dans un meuble neuf ou existant à partir d'une étagère / case) |
| `library_scan_jobs.go` | File des scans (`library_scan_jobs`, `library_scan_photos`) : un worker traite les scans un par un, reprise après redémarrage, API `/api/library/scan/jobs`, Admin › File de scans |
| `library_scan_resolve.go` | Recherche des tranches inconnues : AniList → MangaDex (manga), Open Library (BD), attente et nouvel essai sur limite d'API, cache 24 h ; puis identification par l'IA en dernier recours |
| `admin_vision.go` | Admin › Scan photo : réglages du fournisseur (priorité sur les variables d'environnement), test de connexion |
| `app_settings.go` | Table clé/valeur `app_settings` pour les réglages d'instance modifiables depuis l'admin |

Côté front : `static/js/library-grid.js` / `library-edit.js` (pages), `library-scene.js` (vue 3D, module ES chargé à la demande, repli sur la vue CSS) et `library-scan.js` (scan par photo, liste des scans en cours), `admin-scans.js` (file d'attente côté admin).
three.js est embarqué dans `static/lib/three/` (pas de CDN, compatible avec la CSP `script-src 'self'`).

`internal/vision` expose une interface `Analyzer` avec deux implémentations (`anthropic.go`, `ollama.go`) choisies par `BOOKSTORAGE_VISION_PROVIDER`. Les tests du serveur injectent un faux analyseur via `visionOverride`.

## Hors package `server`

- Clients HTTP externes → `internal/catalog/` (modèles de vision → `internal/vision/`)
- DDL / migrations → `internal/database/`
- Variables d’environnement → `internal/config/`

## Vérifications après un découpage

```bash
go test ./...
repomap build   # optionnel : régénère l’index local .cursor/index/
```

Comportement inchangé : déplacements mécaniques uniquement (pas de refactor logique dans le même commit si possible).
