# Sélecteur de dossier projet — Plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Permettre de choisir un dossier projet en naviguant dans l’arborescence via une modale réutilisable, tout en conservant la saisie manuelle du chemin.

**Architecture:** Un endpoint core `GET /api/fs/directories` liste uniquement les sous-dossiers directs d’un chemin, derrière Bearer. L’UI ajoute un composant `DirectoryPickerModal` réutilisé par `Home.tsx` et `ProjectForm.tsx`, avec mémorisation du dernier chemin valide en `sessionStorage`.

**Tech Stack:** Go 1.26, React 19 + TypeScript + Tailwind v4, composants UI existants (`Modal`, `Field`, `Input`, `Button`).

**Spec:** `docs/superpowers/specs/2026-11-30-project-directory-picker-design.md`

## Global Constraints

- Endpoint core : `GET /api/fs/directories?path=...`, protégé par Bearer via `wrap`, jamais de `?token=` pour REST.
- Sans `path` (ou vide) : `os.UserHomeDir()`, sinon `/`.
- Réponse 200 : `{ "path": "<abs>", "parent": "<abs>|null", "entries": [{ "name": "...", "path": "<abs>" }] }`.
- `entries` = sous-dossiers directs uniquement, triés par nom insensible à la casse, dossiers cachés inclus, `.`/`..` exclus.
- Erreurs claires en français : absent → 404, non dossier → 400, non lisible → 403.
- Pas de restriction à `$HOME` ; lister uniquement des répertoires.
- UI en français, tokens CSS existants, pas de couleur/ombre/dégradé.
- Le champ texte `Dossier` reste éditable dans `Home.tsx` et `ProjectForm.tsx`.
- Dernier chemin valide mémorisé en `sessionStorage` sous `jarvis.lastProjectDir`.

---

### Task 1 : Types et contrat API core

**Files:**
- Modify: `core/internal/api/server.go`
- Modify: `core/internal/core/app.go`

**Interfaces:**
- Produces dans `core/internal/api/server.go` :
  - `type DirectoryEntry struct { Name string \`json:"name"\`; Path string \`json:"path"\` }`
  - `type DirectoryListing struct { Path string \`json:"path"\`; Parent *string \`json:"parent"\`; Entries []DirectoryEntry \`json:"entries"\` }`
  - `Service.ListDirectories(ctx context.Context, path string) (DirectoryListing, error)`
  - Handler `GET /api/fs/directories` enregistré via `h.wrap(h.listDirectories)`

- [ ] **Step 1 : Écrire le test d’échec**

Ajouter dans `core/internal/core/app_test.go` :

```go
func TestListDirectories(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()

	root := t.TempDir()
	sub := filepath.Join(root, "Sub")
	hidden := filepath.Join(root, ".hidden")
	file := filepath.Join(root, "file.txt")
	if err := os.Mkdir(sub, 0o755); err != nil { t.Fatal(err) }
	if err := os.Mkdir(hidden, 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil { t.Fatal(err) }

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(root), token, nil)
	if res.StatusCode != 200 { t.Fatalf("status %d %s", res.StatusCode, res.Body) }
	var got struct {
		Path    string  `json:"path"`
		Parent  *string `json:"parent"`
		Entries []struct{ Name, Path string } `json:"entries"`
	}
	decode(t, res, &got)
	if got.Path != root { t.Fatalf("path=%q", got.Path) }
	if got.Parent == nil || *got.Parent != filepath.Dir(root) { t.Fatalf("parent=%v", got.Parent) }
	if len(got.Entries) != 2 { t.Fatalf("entries=%+v", got.Entries) }
	if got.Entries[0].Name != ".hidden" || got.Entries[1].Name != "Sub" { t.Fatalf("entries=%+v", got.Entries) }
	if got.Entries[1].Path != sub { t.Fatalf("entry path=%q", got.Entries[1].Path) }
}
```

Ajouter les imports `net/url` dans le test si absent.

- [ ] **Step 2 : Vérifier l’échec**

Run: `cd core && go test ./internal/core -run TestListDirectories -count=1`
Expected: FAIL (route inexistante / méthode interface manquante).

- [ ] **Step 3 : Implémenter le contrat minimal**

Dans `core/internal/api/server.go`, ajouter les types et la méthode d’interface :

```go
type DirectoryEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type DirectoryListing struct {
	Path    string           `json:"path"`
	Parent  *string          `json:"parent"`
	Entries []DirectoryEntry `json:"entries"`
}
```

Dans `Service` :

```go
ListDirectories(ctx context.Context, path string) (DirectoryListing, error)
```

Enregistrer la route dans `New` :

```go
mux.HandleFunc("GET /api/fs/directories", h.wrap(h.listDirectories))
```

Ajouter le handler :

```go
func (h *handler) listDirectories(w http.ResponseWriter, r *http.Request) {
	listing, err := h.d.Svc.ListDirectories(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listing)
}
```

Dans `core/internal/core/app.go`, ajouter une implémentation temporaire qui compile :

```go
func (a *App) ListDirectories(ctx context.Context, path string) (api.DirectoryListing, error) {
	return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "not_implemented", "Non implémenté.")
}
```

- [ ] **Step 4 : Vérifier que ça compile mais échoue sur le comportement**

Run: `cd core && go test ./internal/core -run TestListDirectories -count=1`
Expected: FAIL avec statut/erreur fonctionnelle, pas erreur de compilation.

- [ ] **Step 5 : Commit**

```bash
git add core/internal/api/server.go core/internal/core/app.go core/internal/core/app_test.go
git commit -m "feat(core): add directory listing api contract"
```

---

### Task 2 : Implémentation ListDirectories dans le cœur

**Files:**
- Modify: `core/internal/core/app.go`
- Modify: `core/internal/core/app_test.go`

- [ ] **Step 1 : Écrire les tests d’échec pour cas limites**

Ajouter dans `core/internal/core/app_test.go` :

```go
func TestListDirectoriesErrors(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	root := t.TempDir()
	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil { t.Fatal(err) }

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(filepath.Join(root, "missing")), token, nil)
	if res.StatusCode != 404 { t.Fatalf("missing %d %s", res.StatusCode, res.Body) }

	res = do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(file), token, nil)
	if res.StatusCode != 400 { t.Fatalf("file %d %s", res.StatusCode, res.Body) }
}

func TestListDirectoriesDefaultHome(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	home, err := os.UserHomeDir()
	if err != nil || home == "" { t.Skip("home indisponible") }

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories", token, nil)
	if res.StatusCode != 200 { t.Fatalf("status %d %s", res.StatusCode, res.Body) }
	var got struct{ Path string `json:"path"` }
	decode(t, res, &got)
	if got.Path != filepath.Clean(home) { t.Fatalf("path=%q home=%q", got.Path, home) }
}

func TestListDirectoriesRequiresAuth(t *testing.T) {
	_, srv := newServer(t)
	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories", "", nil)
	if res.StatusCode != 401 { t.Fatalf("status %d", res.StatusCode) }
}
```

- [ ] **Step 2 : Lancer les tests ciblés**

Run: `cd core && go test ./internal/core -run 'TestListDirectories|TestListDirectoriesErrors|TestListDirectoriesDefaultHome|TestListDirectoriesRequiresAuth' -count=1`
Expected: FAIL sur comportement par défaut/erreurs.

- [ ] **Step 3 : Implémenter ListDirectories**

Dans `core/internal/core/app.go`, ajouter imports nécessaires (`errors`, `io/fs`, `sort`, `strings` déjà présents ou à ajouter). Ajouter constante :

```go
httpStatusForbidden = 403
```

Remplacer l’implémentation temporaire :

```go
func (a *App) ListDirectories(ctx context.Context, path string) (api.DirectoryListing, error) {
	_ = ctx
	if strings.TrimSpace(path) == "" {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			path = string(os.PathSeparator)
		} else {
			path = home
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_invalid", "Le chemin indiqué est invalide.")
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return api.DirectoryListing{}, fail.New(httpStatusNotFound, "dir_missing", "Le dossier demandé est introuvable.")
		}
		if errors.Is(err, fs.ErrPermission) {
			return api.DirectoryListing{}, fail.New(httpStatusForbidden, "dir_forbidden", "Accès au dossier refusé.")
		}
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_invalid", "Le chemin indiqué est invalide.")
	}
	if !info.IsDir() {
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_not_directory", "Le chemin indiqué n'est pas un dossier.")
	}
	raw, err := os.ReadDir(abs)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return api.DirectoryListing{}, fail.New(httpStatusForbidden, "dir_forbidden", "Accès au dossier refusé.")
		}
		return api.DirectoryListing{}, fail.New(httpStatusBadRequest, "dir_unreadable", "Le dossier ne peut pas être lu.")
	}
	entries := make([]api.DirectoryEntry, 0, len(raw))
	for _, entry := range raw {
		name := entry.Name()
		if name == "." || name == ".." {
			continue
		}
		full := filepath.Join(abs, name)
		isDir := entry.IsDir()
		if !isDir && entry.Type()&fs.ModeSymlink != 0 {
			if st, statErr := os.Stat(full); statErr == nil && st.IsDir() {
				isDir = true
			}
		}
		if !isDir {
			continue
		}
		entries = append(entries, api.DirectoryEntry{Name: name, Path: full})
	}
	sort.Slice(entries, func(i, j int) bool {
		li := strings.ToLower(entries[i].Name)
		lj := strings.ToLower(entries[j].Name)
		if li == lj {
			return entries[i].Name < entries[j].Name
		}
		return li < lj
	})
	var parent *string
	if dir := filepath.Dir(abs); dir != abs {
		parent = &dir
	}
	return api.DirectoryListing{Path: abs, Parent: parent, Entries: entries}, nil
}
```

- [ ] **Step 4 : Lancer les tests ciblés**

Run: `cd core && go test ./internal/core -run 'TestListDirectories' -count=1`
Expected: PASS.

- [ ] **Step 5 : Commit**

```bash
git add core/internal/core/app.go core/internal/core/app_test.go
git commit -m "feat(core): implement directory listing endpoint"
```

---

### Task 3 : Client API et types UI

**Files:**
- Modify: `ui/src/types.ts`
- Modify: `ui/src/api.ts`

- [ ] **Step 1 : Ajouter les types**

Dans `ui/src/types.ts` :

```ts
export interface DirectoryEntry {
  name: string;
  path: string;
}

export interface DirectoryListing {
  path: string;
  parent: string | null;
  entries: DirectoryEntry[];
}
```

- [ ] **Step 2 : Ajouter le client**

Dans `ui/src/api.ts`, importer `DirectoryListing` et ajouter :

```ts
listDirectories: (path?: string): Promise<DirectoryListing> => {
  const params = path?.trim() ? `?path=${encodeURIComponent(path)}` : '';
  return request<DirectoryListing>(`/fs/directories${params}`);
},
```

- [ ] **Step 3 : Vérifier le typage**

Run: `cd ui && npm run typecheck`
Expected: PASS.

- [ ] **Step 4 : Commit**

```bash
git add ui/src/types.ts ui/src/api.ts
git commit -m "feat(ui): add directory listing api client"
```

---

### Task 4 : Composant DirectoryPickerModal

**Files:**
- Create: `ui/src/components/DirectoryPickerModal.tsx`

- [ ] **Step 1 : Créer le composant**

Implémenter `DirectoryPickerModal` avec props :

```ts
interface DirectoryPickerModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialPath?: string;
  onSelect: (path: string) => void;
}
```

Comportement :
- Constante `const STORAGE_KEY = 'jarvis.lastProjectDir';`
- À l’ouverture, déterminer le chemin de départ : `initialPath?.trim()` plausible sinon `sessionStorage.getItem(STORAGE_KEY)` sinon `undefined` (laisse l’API choisir home).
- Charger avec `api.listDirectories(path)`. État local : `currentPath`, `parent`, `entries`, `loading`, `error`.
- Bouton « Dossier parent » désactivé si `parent == null` ou chargement.
- Liste cliquable des entrées (boutons `type="button"` plein largeur, texte mono pour path/name selon lisibilité) qui charge le dossier cliqué.
- Footer : « Annuler » et « Sélectionner ce dossier » (désactivé si pas de `currentPath` ou chargement).
- Sur sélection : `sessionStorage.setItem(STORAGE_KEY, currentPath)`, `onSelect(currentPath)`, fermer.
- Erreurs affichées avec `role="alert"`.

Squelette attendu :

```tsx
import { useEffect, useState } from 'react';
import { api } from '../api';
import { errorMessage } from '../helpers';
import type { DirectoryEntry } from '../types';
import { Button, Modal } from '../ui';

const STORAGE_KEY = 'jarvis.lastProjectDir';

export function readLastProjectDir(): string | undefined {
  try { return sessionStorage.getItem(STORAGE_KEY) ?? undefined; } catch { return undefined; }
}

export function writeLastProjectDir(path: string): void {
  try { sessionStorage.setItem(STORAGE_KEY, path); } catch { /* ignore */ }
}

export interface DirectoryPickerModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialPath?: string;
  onSelect: (path: string) => void;
}

export function DirectoryPickerModal({ open, onOpenChange, initialPath, onSelect }: DirectoryPickerModalProps) {
  const [currentPath, setCurrentPath] = useState('');
  const [parent, setParent] = useState<string | null>(null);
  const [entries, setEntries] = useState<DirectoryEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | undefined>();

  const load = async (path?: string) => {
    setLoading(true);
    setError(undefined);
    try {
      const listing = await api.listDirectories(path);
      setCurrentPath(listing.path);
      setParent(listing.parent);
      setEntries(listing.entries);
      writeLastProjectDir(listing.path);
    } catch (cause: unknown) {
      setError(errorMessage(cause));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    const start = initialPath?.trim() || readLastProjectDir() || undefined;
    void load(start);
  }, [open, initialPath]);

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title="Choisir un dossier"
      description="Naviguez dans l’arborescence puis sélectionnez le dossier du projet."
      footer={
        <>
          <Button variant="secondary" onClick={() => onOpenChange(false)}>Annuler</Button>
          <Button
            disabled={!currentPath || loading}
            onClick={() => {
              if (!currentPath) return;
              writeLastProjectDir(currentPath);
              onSelect(currentPath);
              onOpenChange(false);
            }}
          >
            Sélectionner ce dossier
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <div className="flex items-center gap-2">
          <Button size="sm" variant="secondary" disabled={parent == null || loading} onClick={() => parent && void load(parent)}>
            Dossier parent
          </Button>
          <p className="min-w-0 truncate font-mono text-sm text-text-muted" title={currentPath}>{currentPath || '…'}</p>
        </div>
        {error && <p role="alert" className="text-sm">{error}</p>}
        <div className="max-h-72 overflow-auto rounded-control border border-border">
          {loading ? (
            <p className="p-3 text-sm text-text-muted" role="status">Chargement…</p>
          ) : entries.length === 0 ? (
            <p className="p-3 text-sm text-text-muted">Aucun sous-dossier.</p>
          ) : (
            <ul>
              {entries.map((entry) => (
                <li key={entry.path}>
                  <button
                    type="button"
                    className="action-motion w-full px-3 py-2 text-left text-sm hover:bg-bg-surface"
                    onClick={() => void load(entry.path)}
                  >
                    <span className="font-mono">{entry.name}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </Modal>
  );
}
```

- [ ] **Step 2 : Vérifier le typage**

Run: `cd ui && npm run typecheck`
Expected: PASS.

- [ ] **Step 3 : Commit**

```bash
git add ui/src/components/DirectoryPickerModal.tsx
git commit -m "feat(ui): add directory picker modal"
```

---

### Task 5 : Intégration dans Home et ProjectForm

**Files:**
- Modify: `ui/src/pages/Home.tsx`
- Modify: `ui/src/components/ProjectForm.tsx`

- [ ] **Step 1 : Intégrer dans Home.tsx**

Importer :

```ts
import { DirectoryPickerModal, writeLastProjectDir } from '../components/DirectoryPickerModal';
```

Ajouter état :

```ts
const [dirPickerOpen, setDirPickerOpen] = useState(false);
```

Remplacer le champ Dossier (Field `new-dir`) par un layout avec bouton Parcourir :

```tsx
<Field label="Dossier" htmlFor="new-dir" error={createError} required>
  <div className="flex gap-2">
    <Input
      id="new-dir"
      value={newDir}
      onChange={(event) => setNewDir(event.target.value)}
      placeholder="/chemin/vers/le/projet"
      className="font-mono"
      autoFocus
    />
    <Button type="button" variant="secondary" onClick={() => setDirPickerOpen(true)}>
      Parcourir…
    </Button>
  </div>
</Field>
```

Ajouter la modale près de la fin du composant (dans la section, hors du Modal de création ou à côté, mais un seul Portal actif à la fois est ok ; la placer après le Modal existant) :

```tsx
<DirectoryPickerModal
  open={dirPickerOpen}
  onOpenChange={setDirPickerOpen}
  initialPath={newDir.trim() || undefined}
  onSelect={(path) => {
    setNewDir(path);
    writeLastProjectDir(path);
  }}
/>
```

- [ ] **Step 2 : Intégrer dans ProjectForm.tsx**

Importer :

```ts
import { DirectoryPickerModal, writeLastProjectDir } from './DirectoryPickerModal';
```

Ajouter état :

```ts
const [dirPickerOpen, setDirPickerOpen] = useState(false);
```

Remplacer le champ Dossier :

```tsx
<Field label="Dossier" htmlFor="config-dir" required>
  <div className="flex gap-2">
    <Input
      id="config-dir"
      value={dir}
      onChange={(event) => setDir(event.target.value)}
      className="font-mono"
    />
    <Button type="button" variant="secondary" onClick={() => setDirPickerOpen(true)}>
      Parcourir…
    </Button>
  </div>
</Field>
```

Ajouter la modale avant la fermeture de la section :

```tsx
<DirectoryPickerModal
  open={dirPickerOpen}
  onOpenChange={setDirPickerOpen}
  initialPath={dir.trim() || undefined}
  onSelect={(path) => {
    setDir(path);
    writeLastProjectDir(path);
  }}
/>
```

- [ ] **Step 3 : Vérifier le typage et le build**

Run: `cd ui && npm run typecheck && npm run build`
Expected: PASS.

- [ ] **Step 4 : Commit**

```bash
git add ui/src/pages/Home.tsx ui/src/components/ProjectForm.tsx
git commit -m "feat(ui): add directory picker to project forms"
```

---

### Task 6 : Vérification complète

**Files:**
- No code changes expected.

- [ ] **Step 1 : Vérifications core**

Run: `cd core && go test ./... && go build ./...`
Expected: PASS.

- [ ] **Step 2 : Vérifications UI**

Run: `cd ui && npm run typecheck && npm run build`
Expected: PASS.

- [ ] **Step 3 : Vérifier le statut git**

Run: `git status --short`
Expected: propre ou uniquement fichiers non liés connus (`docs/jarvis-design-system.md` non suivi à ne pas committer).

- [ ] **Step 4 : Commit final si nécessaire**

S’il y a des ajustements de vérification, committer avec un message précis. Sinon aucun commit.

