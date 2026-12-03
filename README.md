# BookStorage

**BookStorage** is a personal reading tracker web application. Track your novels, manga, webtoons, light novels and more.

_🇫🇷 [Version française](./README.fr.md)_

![Go](https://img.shields.io/badge/Go-1.25+-00ADD8?logo=go&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-3-003B57?logo=sqlite&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-green)

---

## About

BookStorage is a **self-hosted** web app to catalogue what you read and follow your progress over time. Ratings, notes, statistics, community libraries, dark mode, PWA, keyboard shortcuts — everything runs on **your** machine with a **SQLite** or **PostgreSQL** database.

### Key features

- Multi-format library (novels, manga, webtoons, light novels…)
- Ratings, notes, statistics, public community libraries
- Physical library: bookcases in 3D, shelf codes for every volume, optional setup from a photo
- Dark mode, multilingual UI (EN/FR/DE/ES/IT/PT), installable PWA
- Mobile PWA with simplified dashboard and quick chapter +/-
- Export/import (CSV, JSON) + MyAnimeList and AniList import
- AniList-powered recommendations, catalog integration
- Admin panel, Prometheus metrics, Google OAuth

---

## Quick start

**Requirements:** Go 1.25+, GCC (CGO for SQLite).

```bash
git clone https://github.com/LGARRABOS/BookStorage.git
cd BookStorage
go run ./cmd/bookstorage
```

Open **http://127.0.0.1:5000**

---

## Production (Linux)

```bash
git clone https://github.com/LGARRABOS/BookStorage.git
cd BookStorage
sudo ./deploy/install.sh
bsctl start
```

`install.sh` generates `.env` with `BOOKSTORAGE_ENV=production`, a random secret key, and a random superadmin password (shown once). Also verify:

| Variable | Recommendation |
|----------|----------------|
| `BOOKSTORAGE_ENABLE_HSTS` | `true` behind HTTPS |
| `BOOKSTORAGE_TRUST_PROXY` | `true` when behind a trusted reverse proxy |
| `BOOKSTORAGE_POSTGRES_URL` | `sslmode=require` if the DB is on the public Internet; `disable` OK on private LAN IPs |

Post-install: rotate the superadmin password if needed, enable HSTS, run `./scripts/ci/security_smoke.sh` against the instance.

**Git history (`database.db`)** — if `database.db` was ever committed, purging it from history is a **manual operator action** (e.g. `git filter-repo` or BFG). Do not rewrite history from CI or install scripts; rotate secrets and restrict file permissions (`chmod 600`) on deployed hosts instead.


### Bookcase photo scan (optional)

The physical library can create or complete a piece of furniture from photos of a bookcase. It is off until a provider is set.

1. A vision model reads the spines. When the series name is not printed, it identifies the series from the volume title, authors, publisher or design.
2. BookStorage matches them with your collection. Volumes you don't own yet are looked up on AniList and MangaDex (manga) or Open Library (BD), then proposed for addition.
3. Only what no catalogue knows (artbooks, rare editions) goes back to the model, as a last resort, and is marked "to check".
4. You review the result in 3D. Validating adds the missing volumes to the collection and places everything.

Scans run in a background queue that respects each API's rate limit (the scan waits and resumes on its own). They are stored on the server, so you can take the photos with your phone and review them later from your computer. A large bookcase can be photographed cubby by cubby: each scan can be placed in an existing bookcase from a given shelf and cubby, and missing shelves and cubbies are created. Admins can follow the queue under **Administration › Scan queue**.

| Variable | Description |
|----------|-------------|
| `BOOKSTORAGE_VISION_PROVIDER` | `anthropic` (Claude API) or `ollama` (local model). Empty = disabled |
| `BOOKSTORAGE_ANTHROPIC_API_KEY` | API key for `anthropic` (falls back to `ANTHROPIC_API_KEY`) |
| `BOOKSTORAGE_OLLAMA_URL` | Ollama server, default `http://127.0.0.1:11434` |
| `BOOKSTORAGE_VISION_MODEL` | Model override. Defaults: `claude-opus-5-5` / `qwen2.5vl:7b` |
| `BOOKSTORAGE_VISION_SHARED` | `true` lets every account use the server's provider. Default `false` |

With `anthropic`, photos are sent to the Anthropic API, and the last-resort identification can search the web (about $0.01 per search, only for spines no catalogue found). With `ollama`, they never leave your network and the model answers from memory. When the model fails (invalid key, no credit…), the review shows its error message.

By default the server's provider is not shared: each account enters its own Claude API key under **Profile › Integrations**, and its scans are billed to that key. An admin can share the server's provider with every account (option off by default); a personal key still wins over it.

Admins can also set all of this from the web UI, under **Administration › Photo scan** (with a connection test). Values saved there override the environment variables and apply without a restart.

---

## Documentation

Full documentation is available on the **[Wiki](https://github.com/LGARRABOS/BookStorage/wiki)**:

- [Installation](https://github.com/LGARRABOS/BookStorage/wiki/Installation) — development and production setup
- [Configuration](https://github.com/LGARRABOS/BookStorage/wiki/Configuration) — environment variables, OAuth, PostgreSQL
- [Usage](https://github.com/LGARRABOS/BookStorage/wiki/Usage) — dashboard, PWA, export/import, shortcuts
- [API Reference](https://github.com/LGARRABOS/BookStorage/wiki/API-Reference) — REST API endpoints
- [OpenAPI spec](./docs/openapi.yaml) — machine-readable API schema (Bearer tokens, bulk, webhooks)
- [Backend layout](./docs/architecture-backend.md) — Go packages, file naming, where to add code
- [Architecture](https://github.com/LGARRABOS/BookStorage/wiki/Architecture) — tech stack, project structure
- [Database](https://github.com/LGARRABOS/BookStorage/wiki/Database) — schema, migrations, full-text search
- [Authentication & Security](https://github.com/LGARRABOS/BookStorage/wiki/Authentication-and-Security) — auth, sessions, hardening
- [CI / CD](https://github.com/LGARRABOS/BookStorage/wiki/CI-CD) — pipeline, deployment, bsctl CLI
- [Troubleshooting](https://github.com/LGARRABOS/BookStorage/wiki/Troubleshooting) — common issues and solutions

---

## Optional integrations

- **[BookStorage-Discord](https://github.com/LGARRABOS/BookStorage-Discord)** — optional Discord bot for quick reading actions (`/reading`, `/stats`, `/chapter`). Not required to install or run BookStorage.

---

## License

[MIT License](./LICENSE)
