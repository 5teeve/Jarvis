# Jarvis — cœur

Service local, en Go, pour la fiche d'un projet et son cycle de vie, ses domaines HTTPS locaux et l'interface. Ce dépôt couvre F1, F2 et F3 ; l'interface, le terminal et la coquille Tauri (F4) sont décrits dans le README racine et `desktop/README.md`.

Le cœur tourne sous l'utilisateur. Il ne demande pas root. Il n'écoute que sur la machine locale.

## F1 — fiche projet

Chaque projet a un nom, un dossier, un type (`php`, `node`, `java`, `other`), une commande, des variables d'environnement et un port. Le port est choisi dans la plage 8000–8999, en évitant ceux déjà pris.

`POST /api/projects` n'exige que le dossier. Le nom, le type et la commande sont déduits des fichiers présents (`artisan`, `composer.json`, `package.json`, `pom.xml`, `gradlew`…), puis modifiables.

## F2 — cycle de vie

Démarrer, arrêter, redémarrer. L'arrêt envoie d'abord SIGTERM au groupe du processus et à ses descendants (y compris un enfant passé par `setsid`), puis SIGKILL après le délai (`--stop-grace`, 5 s par défaut).

Le statut (`stopped`, `starting`, `running`, `error`) et les journaux partent en direct sur le WebSocket `/api/events`. Un arrêt imprévu passe le projet en erreur sans toucher aux autres, ni au cœur. Au redémarrage du cœur, un processus encore vivant est repris ; sinon la session est marquée en erreur.

`PORT` et `SERVER_PORT` sont injectés et ne peuvent pas être fixés dans la fiche. La commande est exécutée par `/bin/sh -c` dans le dossier du projet, avec `stdbuf -oL -eL` lorsqu'il est là, pour limiter le tampon des programmes C. Node.js bufferise parfois quand même : le terminal interactif (F4) apportera un PTY.

## F3 — domaines locaux et HTTPS

Chaque fiche reçoit un domaine unique, `slug.mg` par défaut. Le domaine est généré depuis le nom (accents français translittérés, caractères non autorisés remplacés), puis stocké en base. Il peut être changé ; il doit alors se terminer par le suffixe courant. Les collisions reçoivent `-2`, `-3`, etc.

Caddy est embarqué dans le binaire. À chaque création, modification, suppression ou restauration, le cœur régénère un Caddyfile et le recharge. Caddy n'écoute que sur `127.0.0.1` et sert chaque domaine en HTTPS avec une autorité locale. Si le port 80 ou 443 est indisponible, le proxy bascule une fois sur 8080/8443 ; les ports réels sont exposés par `/api/info`.

Si Caddy échoue, le cœur continue : les projets restent listables et pilotables sur `http://127.0.0.1:<port>`, et l'erreur apparaît dans `/api/info`. Le certificat racine est dans `<data-dir>/caddy/pki/authorities/local/root.crt` et se télécharge via `/api/tls/root` une fois généré.

```bash
# Autoriser les ports 80/443 sans root permanent (une fois)
sudo setcap cap_net_bind_service=+ep ./bin/jarvis

# Installer la CA locale (sudo ponctuel)
./scripts/trust-ca.sh

# Installer le fragment dnsmasq (sudo ponctuel, F3 local)
./scripts/setup-dns.sh
```

Le fichier dnsmasq est généré dans `<data-dir>/dnsmasq/jarvis.conf`. Il pointe chaque suffixe utilisé vers `127.0.0.1` et `::1`. En F3, la résolution est locale à la machine ; les autres appareils et l'écoute réseau arrivent en F6. Si `systemd-resolved` occupe le port 53, utilisez `/etc/hosts` ou configurez resolved pour interroger dnsmasq.

## Construire

Go 1.26 ou plus récent (Caddy embarqué). Pas de CGO.

```bash
cd core
go test ./...
go build -trimpath -o bin/jarvis ./cmd/jarvis
```

Ou `make test` et `make build`.

## Lancer

```bash
./bin/jarvis --print-token
```

| Réglage | Défaut | Variable |
|---|---|---|
| `--listen` | `127.0.0.1:3777` | `JARVIS_LISTEN` |
| `--data-dir` | `~/.local/share/jarvis` | `JARVIS_DATA_DIR` |
| `--port-min` / `--port-max` | 8000 / 8999 | `JARVIS_PORT_MIN`, `JARVIS_PORT_MAX` |
| `--stop-grace` | `5s` | — |
| `--print-token` | non | — |
| `--domain-suffix` | `mg` | `JARVIS_DOMAIN_SUFFIX` |
| `--http-port` | `80` | `JARVIS_HTTP_PORT` |
| `--https-port` | `443` | `JARVIS_HTTPS_PORT` |
| `--proxy` | activé | `JARVIS_PROXY` |
| `--proxy-bind` | `127.0.0.1` | `JARVIS_PROXY_BIND` |

`0.0.0.0` est refusé, pour le cœur comme pour le proxy. L'ouverture au réseau, avec authentification, est l'étape F6. `--proxy=false` désactive Caddy pour les tests ou un mode dégradé.

Le jeton d'API est créé au premier lancement dans `<data-dir>/token` (fichier `0600`). Toutes les routes sauf `GET /api/health` exigent `Authorization: Bearer <jeton>`. Le WebSocket, qui ne peut pas poser cet en-tête depuis un navigateur, accepte aussi `?token=`.

La coquille Tauri (`desktop/`) vérifie le port, démarre le cœur si nécessaire avec `JARVIS_BIN` (ou `jarvis` dans le `PATH`), puis injecte le jeton dans la page via `window.__JARVIS_TOKEN__` — jamais dans l'URL. Le cœur est lancé détaché : fermer la fenêtre ne l'arrête pas. Pour plus de détails, voir [`desktop/README.md`](../desktop/README.md).

La base est `<data-dir>/jarvis.db` (SQLite, pilote Go pur). Les journaux sont `<data-dir>/logs/<id>.log`, rotés au démarrage au-delà de 5 Mo.

## API

Les erreurs ont la forme `{"code":"…","message":"…"}`.

| Méthode | Chemin | Rôle |
|---|---|---|
| GET | `/api/health` | `{"status":"ok","version":"0.1.0"}`, sans jeton |
| GET | `/api/info` | Version, écoute, dossier de données, suffixe, ports, état du proxy, chemin DNS |
| GET | `/api/tls/root` | Certificat racine local en PEM |
| GET | `/api/projects` | Liste, avec le statut en direct |
| POST | `/api/projects` | Crée une fiche |
| GET | `/api/projects/{id}` | Détail |
| PATCH | `/api/projects/{id}` | Modifie. Dossier, commande, variables et port : projet arrêté seulement |
| DELETE | `/api/projects/{id}` | Supprime, projet arrêté seulement |
| POST | `/api/projects/{id}/start` | Démarre |
| POST | `/api/projects/{id}/stop` | Arrête, enfants compris |
| POST | `/api/projects/{id}/restart` | Redémarre |
| GET | `/api/projects/{id}/logs?after=&limit=` | Journal récent. `after` reprend après un numéro de séquence |
| GET | `/api/projects/{id}/sessions` | Historique des lancements |
| GET | `/api/events?projectId=` | WebSocket : `snapshot`, puis `status` et `log` |
| GET | `/api/export` | Copie cohérente de la base |
| POST | `/api/import` | Restaure cette copie. Refusé si un projet tourne |

Exemple :

```bash
TOKEN=$(cat ~/.local/share/jarvis/token)
curl -s -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"dir":"/chemin/du/projet"}' \
  http://127.0.0.1:3777/api/projects
```

Création : `dir` obligatoire. `name`, `type` (`php`|`node`|`java`|`other`), `command`, `env` (objet de chaînes), `port`, `domain` sont facultatifs. Sans `domain`, le cœur en génère un.

Chaque projet renvoie aussi `domain`. Une modification de `domain` est immédiate et ne demande pas l'arrêt du projet.

Un événement de journal a `stream` = `output` ou `system`. Un événement de statut a `status` = `starting` | `running` | `stopped` | `error`.

## Sauvegarde

`GET /api/export` télécharge un fichier SQLite. `POST /api/import` avec ce fichier en corps brut remplace la base. On peut aussi copier `jarvis.db` pendant que le cœur est arrêté. Les sessions encore ouvertes dans une sauvegarde sont closes à la restauration : les numéros de processus d'une autre exécution ne sont pas repris.

## Modules

Ajouter une fonction ne modifie pas la supervision ni le stockage des projets. Un module implémente `module.Module` et est passé à `core.Open` depuis `cmd/jarvis/main.go` :

```go
type hello struct{}

func (hello) ID() string { return "hello" }
func (hello) Mount(mux *http.ServeMux) {
    mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) {
        w.Write([]byte("pong"))
    })
}
func (hello) Start(ctx context.Context, h module.Host) error { return nil }
func (hello) Stop(ctx context.Context) error                 { return nil }
```

Il est alors servi sous `/api/modules/hello/`, derrière le même jeton. `Host` donne le dossier de données, le journal et la base SQLite. Un module crée ses propres tables et n'écrit pas dans `projects` ni `sessions`. L'identifiant matche `^[a-z][a-z0-9-]{0,31}$`.

## Ce qui reste dehors

Bases de données (F5), accès depuis le réseau local (F6), récap du jour (F7), tunnel (F8). Le cœur ne lance pas MySQL, PostgreSQL ou dnsmasq, et n'installe aucun runtime.
