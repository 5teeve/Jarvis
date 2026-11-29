# Jarvis

Application desktop pour Ubuntu qui regroupe la gestion des projets de développement exécutés en local.

Jarvis lance et arrête des projets PHP, Node ou Java, attribue un port à chacun, leur donne un domaine local avec HTTPS (par exemple `projet.mg`) et ouvre un terminal dans leur dossier. Il permet aussi d'administrer les bases de données MySQL, PostgreSQL et SQLite déjà installées, d'ouvrir les projets depuis un téléphone ou un autre PC du réseau local, et d'afficher un récap de la journée.

Le cœur est un service en Go qui continue de faire tourner les projets quand la fenêtre est fermée. L'interface est en React, la fenêtre desktop en Tauri, et le proxy HTTPS repose sur Caddy embarqué.

## État

- **F1** — fiches projets, ports, export/import : livré.
- **F2** — démarrage, arrêt, supervision, journaux en direct : livré.
- **F3** — domaines locaux, HTTPS Caddy, autorité locale, DNS dnsmasq : livré.
- **F4** — interface React, terminal intégré, coquille Tauri : en cours.
- F5 à F8 : à venir.

Le cahier des charges est dans [`docs/jarvis-cahier-des-charges.md`](docs/jarvis-cahier-des-charges.md).

## Démarrage rapide

```bash
cd core
make test
make build
./bin/jarvis --print-token
```

Le cœur écoute sur `http://127.0.0.1:3777`. Le jeton est dans `~/.local/share/jarvis/token`.

## Interface desktop

La coquille Tauri ouvre l'interface servie par le cœur et le démarre si besoin ; le cœur survive à la fermeture de la fenêtre.

```bash
npm --prefix ui install && npm --prefix ui run build
cd desktop/src-tauri && cargo tauri dev
```

Voir [`desktop/README.md`](desktop/README.md) pour les prérequis Linux, `cargo tauri build` et `JARVIS_BIN`.

Pour les domaines HTTPS locaux :

```bash
# Une fois : autoriser les ports 80/443 sans root permanent
sudo setcap cap_net_bind_service=+ep core/bin/jarvis

# Une fois : installer l'autorité locale
./scripts/trust-ca.sh

# Une fois : installer le fragment dnsmasq (résolution locale)
./scripts/setup-dns.sh
```

Un projet créé sans domaine reçoit `slug.mg`. Il répond sur `https://slug.mg` dès que le projet tourne. Si les ports 80/443 sont pris, le proxy bascule sur 8080/8443 et l'interface affiche les ports réels.

En F3, le cœur et Caddy n'écoutent que sur la boucle locale ; l'accès depuis les autres appareils arrive en F6. Si `systemd-resolved` occupe le port 53, ajoutez les domaines dans `/etc/hosts` ou configurez resolved pour interroger dnsmasq.

## Documentation

- [`core/README.md`](core/README.md) — API, configuration, domaine, HTTPS, modules.
- [`desktop/README.md`](desktop/README.md) — coquille Tauri, prérequis et lancement.
- [`docs/jarvis-cahier-des-charges.md`](docs/jarvis-cahier-des-charges.md) — produit.
- [`docs/superpowers/specs/2026-11-29-f3-f4-design.md`](docs/superpowers/specs/2026-11-29-f3-f4-design.md) — conception F3/F4.
