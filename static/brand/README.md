# Assets de marque BookStorage

Dossier central pour remplacer visuellement la marque sans modifier le code.

## Fichiers principaux (vos PNG propres)

| Fichier | Usage |
|---------|--------|
| `logos/logo.png` | Logo navbar : le hibou et son livre + ruban « BOOKSTORAGE » (source vectorielle : `logos/logo.svg`) |
| `banners/banners.png` | Ancienne bannière avec le duo, plus affichée ni mise en cache |
| `mascots/hibou/hibou-*.svg` | **Mascotte actuelle** : le hibou bibliothécaire (voir ci-dessous) |
| `mascots/hero-female.png`, `mascots/hero-male.png` | Ancien duo, mis de côté (plus affiché) en attendant sa nouvelle version |
| `mascots/femmal.png`, `mascots/male.png` | Anciens avatars du duo, non utilisés |
| `pwa/app-icon.png` | **Icône PWA** — hibou sur fond indigo clair (source : `pwa/app-icon.svg`) |
| `favicon/favicon.svg` | Favicon vectoriel (tête du hibou), prioritaire dans les navigateurs récents |
| `source/ancien-duo/` | Ancien logo et ancienne icône avec le duo, gardés pour la future version |
| `pwa/icon-192.png` | Généré depuis `app-icon.png` |
| `pwa/icon-512.png` | Généré depuis `app-icon.png` |
| `favicon/favicon.png` | Optionnel — favicon navigateur (sinon dérivé de `app-icon.png`) |

Placez vos PNG **finis** (transparence, détourage, etc.) directement dans ces chemins. Aucun script ne retouche les mascottes ni l'icône source.

## Mascotte hibou

Une pose par situation, à insérer avec `{{ template "mascot" "<pose>" }}` (défini dans `templates/shared/brand.gohtml`, styles `.mascot` dans `static/css/brand.css`).

| Pose | Où |
|------|-----|
| `accueil` | Page d'accueil publique |
| `dodo` | Tableaux vides (Mangas, Anime, BD, Mangas physiques, bureau et mobile) |
| `perdu` | Erreur 404, filtres sans résultat |
| `stop` | Erreurs 401, 403, 405 |
| `panne` | Erreur 500 |
| `travaux` | Page de maintenance |
| `content` | Aucun doublon trouvé |

Les SVG sont générés par `node scripts/generate_owl_mascot.js static/brand/mascots/hibou` : modifiez le script plutôt que les fichiers.

## Fichiers générés (ne pas éditer à la main)

Après avoir mis à jour `app-icon.png` ou `logo.png`, exécutez :

```bash
python scripts/prepare_brand_assets.py
```

Cela crée ou met à jour uniquement les **dérivés redimensionnés** :

| Fichier | Usage |
|---------|--------|
| `favicon/favicon-16.png` | Onglet navigateur |
| `favicon/favicon-32.png` | Onglet navigateur |
| `favicon/favicon-64.png` | Source interne |
| `favicon/favicon.ico` | Compatibilité legacy |
| `pwa/icon-192.png` | PWA / Apple touch |
| `pwa/icon-512.png` | PWA install |
| `logos/logo-email.png` | Emails HTML (96×96) |

Le script redimensionne aussi `banners/banners.png` si sa largeur dépasse 1920 px.

## Ancien kit source (découpe auto)

`source/brand-kit.png` + `scripts/crop_brand_kit.py` : conservés pour archive, non utilisés si vous fournissez les PNG propres.

## Configuration email

Dans `config/site.json` :

```json
"mail": {
  "logo_url": "/static/brand/logos/logo-email.png"
}
```
