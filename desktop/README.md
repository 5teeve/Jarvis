# Jarvis — coquille desktop

Fenêtre Tauri 2 qui affiche l'interface servie par le cœur Go sur `http://127.0.0.1:3777` (1280×800, minimum 960×640). Le cœur continue de tourner après la fermeture de la fenêtre : la coquille ne l'arrête jamais.

Au démarrage, la coquille :

1. teste le port `127.0.0.1:3777` ;
2. si rien ne répond, lance `jarvis` (ou le binaire désigné par `JARVIS_BIN`) de façon détachée et attend jusqu'à 5 secondes ;
3. lit `<data-dir>/token` (`JARVIS_DATA_DIR` ou `~/.local/share/jarvis`) et l'injecte dans la page via `initialization_script` : `window.__JARVIS_TOKEN__ = "…";`. Le jeton n'apparaît jamais dans l'URL ;
4. en cas d'échec, affiche un dialogue natif indiquant la commande à lancer.

L'interface conserve le jeton en mémoire ; à défaut, elle affiche l'écran de connexion.

## Prérequis Linux (Ubuntu/Debian)

Rust, les bibliothèques système de Tauri (WebKitGTK 4.1), Go pour le cœur et Node.js pour l'interface :

```bash
sudo apt update
sudo apt install -y build-essential curl wget file \
  libwebkit2gtk-4.1-dev librsvg2-dev libayatana-appindicator3-dev libxdo-dev
curl --proto '=https' --tlsv1.2 -sSf https://sh.rustup.rs | sh
cargo install tauri-cli --version '^2' --locked
```

La coquille utilise Tauri 2 ; Rust 1.77 ou plus récent est requis.

## Construire et lancer

Depuis la racine du dépôt :

```bash
cd core && make build && cd ..
npm --prefix ui install
npm --prefix ui run build
cd desktop/src-tauri
cargo tauri dev     # fenêtre de développement
cargo tauri build   # paquet installable
```

`cargo tauri` lit `tauri.conf.json` ; `frontendDist` pointe sur `../../core/internal/web/dist`, le dossier produit par Vite (voir `ui/vite.config.ts`). La fenêtre est créée en Rust, pas depuis la configuration (`windows: []`). Aucune URL `devUrl` n'est définie : la cible reste le cœur local.

## `JARVIS_BIN`

Par défaut la coquille cherche `jarvis` dans le `PATH`. Pour utiliser le binaire compilé ici ou un chemin personnalisé :

```bash
JARVIS_BIN=$PWD/core/bin/jarvis cargo tauri dev
```

Si le cœur utilise un dossier de données personnalisé, définissez le même `JARVIS_DATA_DIR` pour le cœur et pour la coquille afin que le jeton soit trouvé.

## Vérification

La compilation a été vérifiée sur cette machine avec les prérequis ci-dessus et les assets UI réellement produits par Vite. Depuis `desktop/src-tauri`, la commande `cargo tauri build` (CLI Tauri 2.13.0, Rust 1.100.1) a produit le binaire `target/release/jarvis-desktop` et les paquets deb, rpm, AppImage et pacman. Le lancement graphique complet de la fenêtre n'a pas été testé ici.
