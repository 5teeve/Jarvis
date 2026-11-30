# Sélecteur de dossier projet — Design

## Objectif

Permettre de choisir un dossier projet en naviguant dans l’arborescence, tout en conservant la saisie manuelle du chemin.

## Portée

- Écrans : modale « Ajouter un projet » (`ui/src/pages/Home.tsx`) et formulaire de configuration projet (`ui/src/components/ProjectForm.tsx`).
- Pas de changement du modèle projet ni du comportement d’inférence du cœur.

## API core

- `GET /api/fs/directories?path=<chemin>` protégée par Bearer, comme les routes `/api/*`.
- Sans `path` : démarre à `os.UserHomeDir()` ; si indisponible, `/`.
- Réponse 200 :

```json
{
  "path": "/chemin/absolu",
  "parent": "/chemin" | null,
  "entries": [{ "name": "src", "path": "/chemin/absolu/src" }]
}
```

- `entries` contient uniquement les sous-dossiers directs de `path`, triés par nom insensible à la casse, dossiers cachés inclus. `.` et `..` exclus.
- Erreurs API claires en français : chemin absent/non lisible/non dossier → 400/403/404 selon le cas.
- Aucune restriction à `$HOME` ; l’endpoint liste uniquement des répertoires. Auth Bearer obligatoire.

## UI

- Composant réutilisable (ex. `DirectoryPickerModal`) avec : chemin courant, bouton « Dossier parent » désactivé si `parent == null`, liste cliquable des sous-dossiers, actions « Annuler » / « Sélectionner ce dossier ».
- Bouton « Parcourir… » à côté du champ `Dossier` dans les deux écrans. Le champ texte reste éditable.
- Point de départ : dernier chemin valide en `sessionStorage`, sinon valeur du champ si plausible, sinon défaut API (home).
- Après sélection : écrit le chemin dans le champ et le mémorise en `sessionStorage`.

## Tests

- Core : listing, défaut home, parent null à la racine, chemin invalide/non dossier/non lisible, uniquement dossiers.
- UI : `npm run typecheck` + `npm run build`.
- Final : `go test ./...`, `go build ./...`, `npm run typecheck`, `npm run build`.
