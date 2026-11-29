# F4 — Interface React, terminal intégré, coquille Tauri — Plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Servir une interface React unique depuis le cœur, ouvrir un terminal réel par projet, et fournir une coquille Tauri qui ouvre cette interface avec le jeton injecté.

**Architecture:** Le cœur embarque les assets construits (`go:embed`) et les sert sur `/`. Le terminal est un PTY `creack/pty` exposé par WebSocket, avec le même jeton que l'API. L'UI React consomme l'API et le WebSocket d'événements, et affiche les écrans Accueil, Projet, Réglages et Connexion. Tauri reste une coquille mince : santé du cœur, lecture du jeton, injection `initialization_script`, fenêtre externe.

**Tech Stack:** Go 1.26, `creack/pty` v1.1.24, `coder/websocket`, React 19, TypeScript 5.9, Vite 8, Tailwind 4, Radix UI, xterm.js 6, Tauri 2.

**Spec:** `docs/superpowers/specs/2026-11-29-f3-f4-design.md`

## Global Constraints

- Le cœur reste sur `127.0.0.1` ; l'UI est servie par le cœur, sans CORS supplémentaire.
- Toutes les routes API et le terminal exigent le jeton ; `/api/health` et les assets statiques sont publics.
- Aucun jeton dans l'URL. Tauri injecte `window.__JARVIS_TOKEN__` ; le navigateur utilise `sessionStorage`.
- Design noir et blanc : tokens CSS, aucun codage en dur, aucune ombre, aucun dégradé.
- Le terminal vit tant que la page projet est ouverte ; le fermer ferme le shell.
- Le terminal hérite de l'environnement du projet, puis `PORT`, `SERVER_PORT`, `JARVIS_PROJECT_*`, `TERM` écrasent.
- `go test ./...`, `npm run typecheck`, `npm run build` doivent passer.
- Tauri n'est pas compilable sur cette machine (Rust et webkit2gtk absents) : sources + prérequis + note explicite.

## Review Focus

- PTY : la fermeture du WebSocket tue le shell et ses enfants ; pas de fuite de goroutine.
- Terminal : une saisie contenant des octets UTF-8 ou des séquences d'échappement traverse sans corruption.
- UI : un jeton absent ou invalide mène à l'écran de connexion, jamais à une page vide.
- Événements : la reconnexion ne duplique pas les lignes de journal et ne casse pas le terminal.
- Assets : une route `/api/inconnue` renvoie du JSON 404, pas `index.html`.
- Tauri : aucun jeton dans l'URL ; le cœur lancé survit à la fermeture de la fenêtre.

---

### Task 1: Terminal PTY

**Files:**
- Create: `core/internal/terminal/terminal.go`
- Test: `core/internal/terminal/terminal_test.go`

**Interfaces:**
- Produces: `type Config struct { Dir string; Env []string; Shell string; Cols, Rows uint16 }`
- Produces: `func Start(cfg Config) (*Session, error)`
- Produces: `func (s *Session) Read(p []byte) (int, error)`
- Produces: `func (s *Session) Write(p []byte) (int, error)`
- Produces: `func (s *Session) Resize(cols, rows uint16) error`
- Produces: `func (s *Session) Close() error`
- Produces: `func (s *Session) WaitCode() int`
- Produces: `func DefaultShell() string`

- [ ] **Step 1: Write the failing test**

Test `TestSessionEcho`: start `/bin/sh`, write `echo jarvis-pty`, read until the marker appears within 5 s, resize to 100×40, write `exit`, assert `WaitCode() == 0`, close.
Test `TestDefaultShell`: non-empty and executable.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/terminal -v`
Expected: FAIL (package/identifiers absent).

- [ ] **Step 3: Implement**

`pty.StartWithSize(exec.Command(shell), &pty.Winsize{Cols: cols, Rows: rows})`, `cmd.Dir`, `cmd.Env`.
`Close` envoie SIGHUP au groupe (`syscall.Kill(-pid, SIGHUP)`), ferme le maître, puis SIGKILL après 300 ms si nécessaire.
`WaitCode` attend la fin du process et renvoie son code.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/terminal -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add core/internal/terminal
git commit -m "feat(terminal): ouvrir un PTY par projet"
```

---

### Task 2: Environnement partagé et API terminal

**Files:**
- Modify: `core/internal/proc/supervisor.go` (export `BuildEnv`, ajouter `TERM`)
- Modify: `core/internal/core/app.go`
- Modify: `core/internal/api/server.go`
- Test: `core/internal/core/terminal_test.go`
- Test: `core/internal/proc/supervisor_test.go` (si nécessaire)

**Interfaces:**
- Produces: `func proc.BuildEnv(p project.Project) []string` avec `TERM=xterm-256color`.
- Produces: `Service.Terminal(ctx, id string, cols, rows uint16) (*terminal.Session, error)`
- Produces: route `GET /api/projects/{id}/terminal`.

- [ ] **Step 1: Write the failing API test**

Créer un projet, ouvrir `ws://…/api/projects/{id}/terminal?token=…`, envoyer `{"type":"input","data":"echo terminal-ok\n"}`, lire les messages binaires jusqu'à voir `terminal-ok`, fermer.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/core -run TestTerminalWebSocket -v`
Expected: FAIL (route absente).

- [ ] **Step 3: Implement**

- Renommer `buildEnv` en `BuildEnv`, ajouter `TERM` aux clés réservées et à la sortie.
- `App.Terminal` vérifie l'id, choisit le shell, appelle `terminal.Start`.
- Handler WebSocket : accepte après autorisation, parse `cols`/`rows` (défauts 80×24, bornes 20–500 / 5–300), un goroutine PTY→binaire, boucle WS→PTY (`input`, `resize`), message JSON `exit` à la fin, fermeture du PTY au retour.
- Route ajoutée avec auth manuelle comme `/api/events`.
- `/api/` inconnu renvoie un 404 JSON.

- [ ] **Step 4: Run tests**

Run: `cd core && go test ./internal/core ./internal/proc -v && go test ./...`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add core/internal/proc core/internal/core core/internal/api
git commit -m "feat(api): exposer un terminal WebSocket par projet"
```

---

### Task 3: Assets UI embarqués

**Files:**
- Create: `core/internal/web/web.go`
- Create: `core/internal/web/web_test.go`
- Create: `core/internal/web/dist/.gitkeep`
- Modify: `core/internal/api/server.go`
- Modify: `core/.gitignore`

**Interfaces:**
- Produces: `func web.Handler() http.Handler`
- Produces: fallback HTML si `dist/index.html` est absent.
- Produces: assets `/assets/*` avec cache immutable, index sans cache.

- [ ] **Step 1: Write the failing test**

`GET /` → 200, `text/html`, contient `Jarvis`.
`GET /inconnu` → 200 avec le fallback (SPA).
`GET /assets/absent.js` → 404.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/web -v`
Expected: FAIL.

- [ ] **Step 3: Implement**

`//go:embed all:dist`, `fs.Sub`, résolution du chemin, fallback `index.html` puis HTML inline si absent. Ignorer `core/internal/web/dist/index.html` et `dist/assets/` dans git.

- [ ] **Step 4: Brancher dans l'API**

`mux.Handle("/", web.Handler())` après les routes API, et `mux.HandleFunc("/api/", …404 JSON)`.

- [ ] **Step 5: Run tests**

Run: `cd core && go test ./internal/web ./internal/core && go test ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add core/internal/web core/internal/api/server.go core/.gitignore
git commit -m "feat(web): servir l'interface embarquée"
```

---

### Task 4: Socle React, design system, auth et événements

**Files:**
- Create: `ui/package.json`, `ui/vite.config.ts`, `ui/tsconfig.json`, `ui/tsconfig.app.json`, `ui/index.html`
- Create: `ui/src/main.tsx`, `ui/src/styles.css`, `ui/src/types.ts`, `ui/src/api.ts`, `ui/src/auth.tsx`, `ui/src/events.tsx`, `ui/src/ui.tsx`
- Create: `ui/src/App.tsx` (squelette de routage)
- Modify: `core/Makefile` (cible `ui`)

**Interfaces:**
- Produces: `api` avec `list/get/create/update/remove/start/stop/restart/logs/info/rootCA`.
- Produces: `AuthProvider`/`useAuth`, `EventsProvider`/`useEvents`, `useToast`.
- Produces: classes utilitaires `Button`, `StatusBadge`, `Input`, `Field`, `Modal`.

- [ ] **Step 1: Scaffold**

Créer `ui/` avec Vite React TS, Tailwind 4 (`@tailwindcss/vite`), Radix Dialog/Tabs, xterm et fontsource IBM Plex. `build.outDir = ../core/internal/web/dist`, `emptyOutDir: false`.

- [ ] **Step 2: Design system**

Tokens clair/sombre, `text-sm/md/lg`, rayons 4/6, focus 2 px, mouvement 120 ms, `prefers-reduced-motion`. Aucune couleur hors noir/blanc/gris.

- [ ] **Step 3: API et auth**

`api.ts` lit le jeton injecté ou `sessionStorage`, ajoute `Authorization`, gère 401, et construit les URL WebSocket. `auth.tsx` vérifie le jeton via `/api/info` avant d'afficher l'application.

- [ ] **Step 4: Événements**

WebSocket partagé `/api/events`, reconnexion 1/2/5 s, mise à jour des statuts, abonnements aux lignes de journal.

- [ ] **Step 5: Vérifier**

Run: `cd ui && npm install && npm run typecheck && npm run build`
Expected: PASS, `core/internal/web/dist/index.html` présent.

- [ ] **Step 6: Commit**

```bash
git add ui core/Makefile core/internal/web/dist/.gitkeep
git commit -m "feat(ui): poser le socle React et le design system"
```

---

### Task 5: Écrans Accueil, Projet, Réglages, Connexion

**Files:**
- Create: `ui/src/pages/Login.tsx`, `Home.tsx`, `Project.tsx`, `Settings.tsx`
- Create: `ui/src/components/LogViewer.tsx`, `TerminalPane.tsx`, `ProjectForm.tsx`
- Modify: `ui/src/App.tsx`

**Interfaces:**
- Consumes: `api`, `useAuth`, `useEvents`, `useToast`.
- Produces: navigation par hash `#/`, `#/p/{id}`, `#/settings`.

- [ ] **Step 1: Connexion**

Jeton, aide `jarvis --print-token`, erreur inline.

- [ ] **Step 2: Accueil**

Liste, résumé des statuts, création par dossier, état vide, actions démarrer/arrêter/redémarrer, lien domaine.

- [ ] **Step 3: Projet**

En-tête, domaine, port, actions, onglets Journaux / Terminal / Configuration. Journal initial + direct. Terminal xterm avec fit, resize, reconnexion. Formulaire complet avec domaine, régénération, suppression confirmée.

- [ ] **Step 4: Réglages**

Version, écoute, données, suffixe, ports, état du proxy, téléchargement CA, chemin DNS, commandes, déconnexion.

- [ ] **Step 5: Vérifier**

Run: `cd ui && npm run typecheck && npm run build`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add ui
git commit -m "feat(ui): livrer les écrans projets, terminal et réglages"
```

---

### Task 6: Coquille Tauri, scripts et documentation

**Files:**
- Create: `desktop/src-tauri/Cargo.toml`, `build.rs`, `tauri.conf.json`, `src/main.rs`, `src/lib.rs`
- Create: `desktop/README.md`
- Modify: `README.md`, `core/README.md`

**Interfaces:**
- Produces: fenêtre 1280×800 (min 960×640), URL `http://127.0.0.1:3777`.
- Produces: `window.__JARVIS_TOKEN__` injecté.
- Produces: lancement détaché de `jarvis` si la santé échoue.

- [ ] **Step 1: Écrire la coquille**

Santé TCP, lancement `JARVIS_BIN`/`jarvis`, lecture `<data-dir>/token`, injection JSON, dialogue d'erreur. Ne jamais tuer le cœur à la fermeture.

- [ ] **Step 2: Configurer Tauri 2**

`identifier`, `frontendDist`, fenêtre créée par code, `tauri-plugin-dialog`.

- [ ] **Step 3: Documenter**

Prérequis Linux, commandes `cargo tauri dev/build`, `JARVIS_BIN`, note « compilation non vérifiée sur cette machine ».

- [ ] **Step 4: Commit**

```bash
git add desktop README.md core/README.md
git commit -m "feat(desktop): ajouter la coquille Tauri"
```

---

### Task 7: Vérification F4

- [ ] `cd core && go test ./...`
- [ ] `cd core && go build -trimpath -o bin/jarvis ./cmd/jarvis`
- [ ] `cd ui && npm run typecheck && npm run build`
- [ ] Reconstruire le binaire après le build UI, lancer, créer un projet, vérifier l'interface, les logs, le terminal et `https://<domaine>`.
- [ ] Documenter que Tauri n'a pas pu être compilé ici.
