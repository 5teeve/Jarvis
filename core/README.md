# Jarvis — cœur

Service local, en Go, pour la fiche d'un projet et son cycle de vie. C'est l'étape 1 du cahier des charges (F1, F2). L'interface, Caddy, le terminal, les bases de données, l'accès réseau et le récap du jour ne sont pas dans cette archive.

Le cœur tourne sous l'utilisateur. Il ne demande pas root. Il n'écoute que sur la machine locale.

## F1 — fiche projet

Chaque projet a un nom, un dossier, un type (`php`, `node`, `java`, `other`), une commande, des variables d'environnement et un port. Le port est choisi dans la plage 8000–8999, en évitant ceux déjà pris.

`POST /api/projects` n'exige que le dossier. Le nom, le type et la commande sont déduits des fichiers présents (`artisan`, `composer.json`, `package.json`, `pom.xml`, `gradlew`…), puis modifiables.

## F2 — cycle de vie

Démarrer, arrêter, redémarrer. L'arrêt envoie d'abord SIGTERM au groupe du processus et à ses descendants (y compris un enfant passé par `setsid`), puis SIGKILL après le délai (`--stop-grace`, 5 s par défaut).

Le statut (`stopped`, `starting`, `running`, `error`) et les journaux partent en direct sur le WebSocket `/api/events`. Un arrêt imprévu passe le projet en erreur sans toucher aux autres, ni au cœur. Au redémarrage du cœur, un processus encore vivant est repris ; sinon la session est marquée en erreur.

`PORT` et `SERVER_PORT` sont injectés et ne peuvent pas être fixés dans la fiche. La commande est exécutée par `/bin/sh -c` dans le dossier du projet, avec `stdbuf -oL -eL` lorsqu'il est là, pour limiter le tampon des programmes C. Node.js bufferise parfois quand même : le terminal interactif (F4) apportera un PTY.

## Construire

Go 1.22 ou plus récent. Pas de CGO.

```bash
cd jarvis-core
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

`0.0.0.0` est refusé. L'ouverture au réseau, avec authentification, est l'étape F6.

Le jeton d'API est créé au premier lancement dans `<data-dir>/token` (fichier `0600`). Toutes les routes sauf `GET /api/health` exigent `Authorization: Bearer <jeton>`. Le WebSocket, qui ne peut pas poser cet en-tête depuis un navigateur, accepte aussi `?token=`.

La base est `<data-dir>/jarvis.db` (SQLite, pilote Go pur). Les journaux sont `<data-dir>/logs/<id>.log`, rotés au démarrage au-delà de 5 Mo.

## API

Les erreurs ont la forme `{"code":"…","message":"…"}`.

| Méthode | Chemin | Rôle |
|---|---|---|
| GET | `/api/health` | `{"status":"ok","version":"0.1.0"}`, sans jeton |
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

Création : `dir` obligatoire. `name`, `type` (`php`|`node`|`java`|`other`), `command`, `env` (objet de chaînes), `port` sont facultatifs.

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

Domaines et HTTPS (F3), interface et terminal (F4), bases de données (F5), accès depuis le réseau local (F6), récap du jour (F7), tunnel (F8). Le cœur ne lance pas MySQL, PostgreSQL ou dnsmasq, et n'installe aucun runtime.
