# F5 — Bases de données — Plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ajouter un module `databases` autonome permettant de déclarer des connexions réutilisables et de lister/créer/supprimer/importer/exporter des bases SQLite, MySQL et PostgreSQL depuis l'interface.

**Architecture:** Le module vit dans `core/internal/modules/databases`, implémente `module.Module` et n'est branché que par une ligne dans `cmd/jarvis/main.go`. Ses métadonnées sont dans deux tables préfixées du SQLite partagé ; les opérations sur les bases passent par `database/sql` et des pilotes Go embarqués. L'import de dumps > 1 Mo est découpé en tranches de 512 Ko par le client et assemblé par le module, afin de respecter le plafond du cœur sans le modifier.

**Tech Stack:** Go 1.26 (`modernc.org/sqlite`, `go-sql-driver/mysql`, `pgx/v5/stdlib`), React 19 + TypeScript + Tailwind v4 (tokens CSS existants).

**Spec:** `docs/superpowers/specs/2026-11-29-f5-bases-de-donnees-design.md`

## Global Constraints

- ID du module : `databases` ; préfixe de routes : `/api/modules/databases/`.
- Deux tables dans le SQLite partagé : `databases_connections`, `databases_project_connections` ; jamais d'écriture dans `projects` ou `sessions`.
- Appeler `host.DB()` à chaque usage (une restauration peut rouvrir le fichier) ; ne pas conserver de `*sql.DB` dans le module.
- Aucun secret dans les réponses, URLs ou logs : les réponses exposent `hasPassword: boolean`, jamais `password`.
- Aucun binaire externe ni runtime à installer ; uniquement les pilotes Go listés ci-dessus.
- Le cœur n'est modifié qu'à une seule ligne : l'enregistrement du module dans `core/cmd/jarvis/main.go`.
- Toutes les routes REST du module passent par `wrapHandler` du cœur : Bearer obligatoire, `?token=` refusé.
- Plafond du cœur : 1 Mo par requête (`api.limitBody`) ; tranches d'import ≤ 512 Ko.
- Format de dump : `jarvis-db-dump-v1` ; limites : 100 Mo assemblés, 10 000 lignes par lot en mémoire.
- Bases système jamais supprimées ni écrasées : `mysql`, `information_schema`, `performance_schema`, `sys`, `postgres`, `template0`, `template1`.
- Mode `overwrite` : `confirmName` doit être strictement égal au nom de la base cible.
- Interface en français, tokens CSS existants uniquement, pas de couleur, ombre ou dégradé.
- `go test ./...`, `npm run typecheck` et `npm run build` doivent passer. Il n'existe pas de framework de test UI : la correction de l'UI est prouvée par typecheck + build.

## Review Focus

- **Dump > 1 Mo** : l'import doit réussir par tranches sans toucher au cœur → test `TestChunkedUploadAssembly` (tâche 4) et `TestApplyRefusesOversizedDump` (tâche 3).
- **Mot de passe à l'édition** : un champ vide doit conserver l'ancien secret et aucune réponse ne doit contenir le mot de passe → tests `TestConnectionCRUDHidesPassword` (tâche 1) et `TestModuleRoutesBearerOnly` (tâche 4).
- **Base système** : supprimer ou écraser `mysql`/`postgres`/`template1` doit échouer avant toute connexion → tests `TestDropSystemDatabaseRejected` (tâche 2) et `TestImportOverwriteRequiresConfirmName` (tâche 3).
- **SQLite `path` dossier** : créer/lister/supprimer une base agit sur `<nom>.db` sans créer le dossier parent → test `TestSQLiteDatabaseLifecycle` (tâche 2).
- **`overwrite` sans confirmation exacte** : refus et base existante intacte → test `TestImportOverwriteRequiresConfirmName` (tâche 3).

---

### Task 1 : Squelette du module, schéma et connexions

**Files:**
- Create: `core/internal/modules/databases/module.go`
- Create: `core/internal/modules/databases/connections.go`
- Create: `core/internal/modules/databases/module_test.go`
- Modify: `core/cmd/jarvis/main.go:33-35`

**Interfaces:**
- Consumes : `module.Module`, `module.Host` (`core/internal/module/module.go`), `fail.New`/`fail.Wrap`/`fail.As` (`core/internal/fail/fail.go`), `store.NewID` (`core/internal/store/store.go`).
- Produces :
  - `const ID = "databases"`
  - `type Module struct{...}` ; `func New() *Module`
  - `func (m *Module) ID() string` ; `Mount(mux *http.ServeMux)` ; `Start(ctx context.Context, host module.Host) error` ; `Stop(ctx context.Context) error`
  - `type Engine string` ; `const EngineSQLite Engine = "sqlite"`, `EngineMySQL`, `EnginePostgres`
  - `type Connection struct` avec champs `ID, Name string`, `Engine Engine`, `Host string`, `Port int`, `User, Password, Database, Path, CreatedAt, UpdatedAt string`, `HasPassword bool` ; tags JSON en camelCase, `password` absent (`json:"-"`)
  - `type ConnectionInput struct{ Name string; Engine Engine; Host, User, Password, Database, Path string; Port int }`
  - `func createConnection(ctx context.Context, host module.Host, in ConnectionInput) (Connection, error)`
  - `func listConnections(ctx context.Context, host module.Host, projectID string) ([]Connection, error)`
  - `func getConnection(ctx context.Context, host module.Host, id string) (Connection, error)`
  - `func updateConnection(ctx context.Context, host module.Host, id string, in ConnectionInput) (Connection, error)`
  - `func deleteConnection(ctx context.Context, host module.Host, id string) error`
  - `func linkProject(ctx context.Context, host module.Host, connectionID, projectID string) error`
  - `func unlinkProject(ctx context.Context, host module.Host, connectionID, projectID string) error`
  - `func writeErr(w http.ResponseWriter, err error)` et `func decode(r *http.Request, dst any) error` (utilitaires du module, calqués sur `core/internal/api/server.go:521-543`)

- [ ] **Step 1 : Écrire les tests qui échouent**

Dans `core/internal/modules/databases/module_test.go` (`package databases`), définir un `fakeHost` avec `DataDir() string`, `Logger() *slog.Logger`, `DB() *sql.DB` pointant sur un fichier `file:<t.TempDir()>/jarvis.db?_pragma=busy_timeout(5000)` ouvert avec le driver `sqlite` de `modernc.org/sqlite`. Tests :

```go
func TestStartCreatesOnlyModuleTables(t *testing.T) {
    // Start puis request sur sqlite_master :
    // databases_connections et databases_project_connections présentes ;
    // aucune table importée ne porte un autre préfixe databases_.
}

func TestConnectionCRUDHidesPassword(t *testing.T) {
    in := ConnectionInput{Name: "local", Engine: "postgres", Host: "127.0.0.1",
        Port: 5432, User: "jarvis", Password: "secret", Database: "app"}
    c, err := createConnection(ctx, host, in)
    // c.HasPassword == true ; marshal JSON de c ne contient pas "secret" ni "password"
    _, err = getConnection(ctx, host, c.ID) // HasPassword true
    // updateConnection avec in.Password == "" conserve le secret :
    // un second getConnection a encore HasPassword true
    _, err = getConnection(ctx, host, "inconnu") // erreur 404 fail.Error
}

func TestDeleteConnectionRemovesLinks(t *testing.T) {
    // créer 2 connexions + linkProject sur la même ; deleteConnection ;
    // listConnections(ctx, host, projectID) ne renvoie plus cette connexion.
}

func TestRecreateTablesAfterRestore(t *testing.T) {
    // après Start, DROP TABLE databases_connections (snapshot plus ancien que le module) ;
    // appeler Start à nouveau ; les deux tables existent et les données restantes
    // de databases_project_connections sont intactes.
}

func TestOrphanLinksAreFiltered(t *testing.T) {
    // insérer une liaison vers un project_id inexistant directement en SQL ;
    // listConnections(ctx, host, "projet-inexistant") renvoie une liste vide.
}
```

- [ ] **Step 2 : Vérifier que les tests échouent**

Run : `cd core && go test ./internal/modules/databases/ -run 'TestStartCreatesOnlyModuleTables|TestConnectionCRUDHidesPassword|TestDeleteConnectionRemovesLinks|TestRecreateTablesAfterRestore|TestOrphanLinksAreFiltered' -count=1`
Expected : FAIL, paquet absent / symboles non définis.

- [ ] **Step 3 : Implémenter le module et le store**

`module.go` : `New()` retourne `*Module` ; `ID()` retourne `ID` ; `Start` appelle `host.DB()` et exécute les deux `CREATE TABLE IF NOT EXISTS` (horodatages RFC3339Nano via `time.Now().UTC().Format(time.RFC3339Nano)`), conserve uniquement `host` dans le module ; `Stop` retourne `nil` pour l'instant (la tâche 4 y ajoutera le nettoyage des sessions d'import). `Mount` enregistre les routes de connexion et de liaison (les routes bases/dump/upload seront ajoutées aux tâches 2 à 4) :

```
GET    /connections
POST   /connections
GET    /connections/{id}
PATCH  /connections/{id}
DELETE /connections/{id}
POST   /connections/{id}/projects/{projectId}
DELETE /connections/{id}/projects/{projectId}
```

`connections.go` : IDs générés par `store.NewID("conn_")` ; `UNIQUE(name)` ; suppression en cascade manuelle des liaisons dans une transaction ; `HasPassword` dérivé de `password <> ''` ; sur PATCH, un `Password` vide conserve la valeur stockée. `listConnections` joint la table `projects` du cœur en lecture seule pour ignorer les liaisons orphelines (jamais d'écriture dans cette table). Erreurs `fail.New` : 400 champs invalides, 404 introuvable, 409 nom déjà pris.

`cmd/jarvis/main.go` : importer `jarvis.local/core/internal/modules/databases` et remplacer `core.Open(cfg, log, nil)` par `core.Open(cfg, log, []module.Module{databases.New()})` (ajout de l'import `module`). Aucune autre ligne du cœur.

- [ ] **Step 4 : Vérifier que les tests passent**

Run : `cd core && go test ./internal/modules/databases/ -count=1 && go build ./...`
Expected : PASS.

- [ ] **Step 5 : Commit**

```bash
git add core/internal/modules/databases core/cmd/jarvis/main.go
git commit -m "feat(f5): add databases module skeleton and connections"
```

---

### Task 2 : Moteurs, test de connexion et cycle de vie des bases

**Files:**
- Create: `core/internal/modules/databases/engines.go`
- Create: `core/internal/modules/databases/engines_test.go`
- Modify: `core/internal/modules/databases/module.go`
- Modify: `core/go.mod:5-9`

**Interfaces:**
- Consumes : `Connection`, `Engine*`, `getConnection`, `writeErr`, `decode` (tâche 1).
- Produces :
  - `type DatabaseInfo struct{ Name string `json:"name"`; Tables int `json:"tables"` }`
  - `type connectorFactory func(c Connection, database string, admin bool) (driver.Connector, error)`
  - `var makeConnector connectorFactory = newConnector` (injectable en test)
  - `func newConnector(c Connection, database string, admin bool) (driver.Connector, error)`
  - `func openEngineDB(ctx context.Context, c Connection, database string, admin bool) (*sql.DB, error)`
  - `func validateDatabaseName(name string) error` ; `func systemDatabase(engine Engine, name string) bool`
  - `func quoteIdent(engine Engine, name string) (string, error)`
  - `func listDatabases(ctx context.Context, c Connection) ([]DatabaseInfo, error)`
  - `func createDatabase(ctx context.Context, c Connection, name string) error`
  - `func dropDatabase(ctx context.Context, c Connection, name string) error`
  - `func pingConnection(ctx context.Context, c Connection) error`

- [ ] **Step 1 : Écrire les tests qui échouent**

```go
func TestValidateAndSystemDatabases(t *testing.T) {
    for _, bad := range []string{"", "../x", "a/b", "a b", "x;DROP"} {
        if err := validateDatabaseName(bad); err == nil { t.Fatalf("nom accepté : %q", bad) }
    }
    if err := validateDatabaseName("app_123"); err != nil { t.Fatal(err) }
    for _, engine := range []Engine{EngineMySQL, EnginePostgres} {
        for _, sys := range []string{"mysql", "information_schema", "performance_schema",
            "sys", "postgres", "template0", "template1"} {
            if !systemDatabase(engine, sys) { t.Fatalf("base système non reconnue : %s", sys) }
        }
    }
    if systemDatabase(EngineSQLite, "app") { t.Fatal("SQLite ne doit pas marquer app comme système") }
}

func TestSQLiteDatabaseLifecycle(t *testing.T) {
    dir := t.TempDir()
    c := Connection{Engine: EngineSQLite, Path: dir}
    if err := createDatabase(ctx, c, "app"); err != nil { t.Fatal(err) }
    // fichier dir/app.db existe ; listDatabases contient {Name:"app", Tables:0}
    // créer une table dans app via openEngineDB ; listDatabases donne Tables:1
    if err := dropDatabase(ctx, c, "app"); err != nil { t.Fatal(err) }
    // fichier supprimé ; listDatabases vide
    c.Path = filepath.Join(dir, "absent")
    if err := createDatabase(ctx, c, "app"); err == nil { t.Fatal("dossier parent créé") }
}

func TestConnectorSelection(t *testing.T) {
    // Remplacer makeConnector par une fonction qui capture (engine, database, admin) et
    // renvoie un connecteur factice ; appeler openEngineDB(admin=true/false).
    // MySQL admin : database == "" ; MySQL données : database == "app"
    // Postgres admin : database == "postgres" ; données : "app"
    // SQLite données : database == "app" et le DSN se termine par app.db
}

func TestDropSystemDatabaseRejected(t *testing.T) {
    c := Connection{Engine: EnginePostgres, Host: "127.0.0.1", Port: 5432}
    makeConnector = func(...) { t.Fatal("connecteur ouvert pour une base système") ; return nil }
    if err := dropDatabase(ctx, c, "postgres"); err == nil { t.Fatal("refus attendu") }
}
```

- [ ] **Step 2 : Vérifier que les tests échouent**

Run : `cd core && go test ./internal/modules/databases/ -run 'TestValidateAndSystemDatabases|TestSQLiteDatabaseLifecycle|TestConnectorSelection|TestDropSystemDatabaseRejected' -count=1`
Expected : FAIL, symboles non définis.

- [ ] **Step 3 : Implémenter les pilotes et les opérations**

Dans `core/go.mod`, promouvoir `github.com/go-sql-driver/mysql v1.10.1` et `github.com/jackc/pgx/v5 v5.11.0` de `// indirect` vers le bloc `require` direct (versions inchangées, déjà dans le module cache).

`engines.go` :
- SQLite : `sqlite.NewConnector("file:" + filepath.Join(c.Path, database+".db") + "?_pragma=busy_timeout(5000)")` ; refuser un `database` vide ; `listDatabases` lit `os.ReadDir(c.Path)` et retient les `.db`, compte `SELECT count(*) FROM sqlite_master WHERE type='table'` ; `createDatabase` ouvre/ferme le fichier sans créer le dossier parent ; `dropDatabase` ferme puis `os.Remove`.
- MySQL : `mysql.NewConnector(&mysql.Config{User: c.User, Passwd: c.Password, Net: "tcp", Addr: net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), DBName: database, AllowNativePasswords: true, Timeout: 5*time.Second, ReadTimeout: 10*time.Second})`.
- PostgreSQL : `cfg, _ := pgx.ParseConfig("")`, puis renseigner `cfg.Host`, `cfg.Port = uint16(c.Port)`, `cfg.User`, `cfg.Password`, `cfg.Database` ; `stdlib.GetConnector(*cfg)`. Cible d'administration : `database = "postgres"`.
- `quoteIdent` : validation + guillemets `"` pour SQLite/PostgreSQL, backticks pour MySQL ; jamais d'interpolation brute.
- `pingConnection` : `db.PingContext` avec un timeout de 5 s sur la cible d'administration (ou vérification que `c.Path` est un dossier pour SQLite).
- Bases système : refus dans `createDatabase`/`dropDatabase` pour MySQL/PostgreSQL avant tout appel à `makeConnector`.

Ajouter dans `module.go` les routes :

```
POST /connections/{id}/test
GET  /connections/{id}/databases
POST /connections/{id}/databases
DELETE /connections/{id}/databases/{name}
```

`POST .../databases` lit `{name}` ; `DELETE` lit `{confirmName}` dans le corps et exige l'égalité stricte avec `{name}` (nom de base, pas encore le mode d'import). Réponses : `{"databases": [...]}`, `{"ok": true}`.

- [ ] **Step 4 : Vérifier que les tests passent**

Run : `cd core && go test ./internal/modules/databases/ -count=1 && go mod tidy && git diff --exit-code go.sum`
Expected : PASS, `go.sum` inchangé (les dépendances existaient déjà).

- [ ] **Step 5 : Commit**

```bash
git add core/go.mod core/internal/modules/databases
git commit -m "feat(f5): add engine drivers and database lifecycle"
```

---

### Task 3 : Export et import du dump `jarvis-db-dump-v1`

**Files:**
- Create: `core/internal/modules/databases/dump.go`
- Create: `core/internal/modules/databases/dump_test.go`
- Modify: `core/internal/modules/databases/module.go`

**Interfaces:**
- Consumes : `Connection`, `DatabaseInfo`, `openEngineDB`, `createDatabase`, `dropDatabase`, `quoteIdent`, `systemDatabase`, `validateDatabaseName` (tâches 1 et 2).
- Produces :
  - `const DumpFormat = "jarvis-db-dump-v1"`, `const MaxDumpBytes = 100 << 20`, `const MaxRowsPerBatch = 10000`
  - `type Dump struct{ Format string `json:"format"`; Source DumpSource `json:"source"`; Tables []DumpTable `json:"tables"` }`
  - `type DumpSource struct{ Engine Engine `json:"engine"`; Database string `json:"database"`; ExportedAt string `json:"exportedAt"` }`
  - `type DumpTable struct{ Name string `json:"name"`; Columns []DumpColumn `json:"columns"`; Rows [][]any `json:"rows"` }`
  - `type DumpColumn struct{ Name string `json:"name"`; Type string `json:"type"`; Nullable bool `json:"nullable"`; PrimaryKey bool `json:"primaryKey"` }`
  - `func exportDump(ctx context.Context, c Connection, database string) (Dump, error)`
  - `func applyDump(ctx context.Context, c Connection, dump Dump, target, mode, confirmName string) error`
  - `func columnDDL(engine Engine, col DumpColumn) string`
  - Les deux fonctions ouvrent et ferment elles-mêmes la base : `applyDump` doit pouvoir créer/supprimer la base cible avant d'y écrire.
  - Types logiques acceptés : `int`, `bigint`, `real`, `text`, `blob`, `bool`, `timestamp` ; `blob` sérialisé en base64 par `encoding/json` (`[]byte`).

- [ ] **Step 1 : Écrire les tests qui échouent**

```go
func TestExportImportRoundTripSQLite(t *testing.T) {
    // c1 := Connection{Engine: EngineSQLite, Path: t.TempDir()} ; createDatabase(ctx, c1, "app") ;
    // table users(id INTEGER PRIMARY KEY, name TEXT NOT NULL, note REAL,
    // avatar BLOB, active BOOLEAN, created_at TIMESTAMP) avec 2 lignes.
    d, err := exportDump(ctx, c1, "app")
    // d.Format == DumpFormat ; len(d.Tables) == 1 ; 2 lignes ; blob décodé en []byte
    c2 := Connection{Engine: EngineSQLite, Path: t.TempDir()}
    if err := applyDump(ctx, c2, d, "copy", "create", ""); err != nil { t.Fatal(err) }
    // réexporter c2/"copy" et comparer les lignes et les colonnes (types logiques + nullable + PK)
}

func TestImportCreateRefusesExistingTarget(t *testing.T) {
    // c := Connection{Engine: EngineSQLite, Path: t.TempDir()} ; createDatabase(ctx, c, "app") ;
    // table "users" avec 1 ligne ; applyDump(ctx, c, d, "app", "create", "") doit échouer
    // et la ligne existante doit rester intacte.
}

func TestImportOverwriteRequiresConfirmName(t *testing.T) {
    // base "app" avec une table existante contenant 1 ligne.
    // applyDump(ctx, c, d, "app", "overwrite", "") → erreur, données intactes
    // applyDump(ctx, c, d, "app", "overwrite", "autre") → erreur, données intactes
    // applyDump(ctx, c, d, "app", "overwrite", "app") → succès, 2 lignes du dump
}

func TestApplyRefusesOversizedDump(t *testing.T) {
    d := Dump{Format: DumpFormat, Tables: []DumpTable{{Name: "t",
        Rows: [][]any{make([]any, MaxRowsPerBatch+1)}}}}
    c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
    if err := applyDump(ctx, c, d, "t", "create", ""); err == nil { t.Fatal("lot trop gros accepté") }
    d.Format = "autre"
    // erreur immédiate sur le format
}

func TestLogicalTypeDDL(t *testing.T) {
    // table de référence : pour chaque type logique et chaque moteur,
    // columnDDL contient le fragment attendu (INTEGER/BIGINT/REAL/TEXT/BLOB/BOOLEAN/TIMESTAMP
    // pour SQLite ; INT/BIGINT/DOUBLE/TEXT/BLOB/BOOLEAN/DATETIME pour MySQL).
}
```

- [ ] **Step 2 : Vérifier que les tests échouent**

Run : `cd core && go test ./internal/modules/databases/ -run 'TestExportImportRoundTripSQLite|TestImportCreateRefusesExistingTarget|TestImportOverwriteRequiresConfirmName|TestApplyRefusesOversizedDump|TestLogicalTypeDDL' -count=1`
Expected : FAIL, symboles non définis.

- [ ] **Step 3 : Implémenter le dump**

`exportDump` : ouvrir la base `database` via `openEngineDB`, lister les tables via `SELECT name FROM sqlite_master WHERE type='table'` (SQLite) ou `information_schema.tables` / `pg_catalog.pg_tables` (MySQL/PostgreSQL) ; pour chaque table lire les colonnes via `information_schema.columns` ou `PRAGMA table_info`, puis les lignes par lots de `MaxRowsPerBatch` avec `rows.Scan` dans `[]any` (convertir `[]byte` en copie) ; ignorer les tables système ; erreur si le dump dépasse `MaxDumpBytes`.

`applyDump` : valider `dump.Format == DumpFormat`, `target` via `validateDatabaseName`, `systemDatabase(c.Engine, target)` et `mode` dans `{create, overwrite}` (défaut `create` si vide) ; pour `overwrite`, exiger `confirmName == target` ; préparer la base cible avec `createDatabase` (mode `create`, qui refuse une base existante) ou `dropDatabase` + `createDatabase` (mode `overwrite`) ; ouvrir la base cible via `openEngineDB` ; créer chaque table avec `columnDDL` et insérer les lignes par lots de `MaxRowsPerBatch` dans une transaction par table ; décoder les `blob` en base64.

`columnDDL` : mapper les types logiques vers le DDL de chaque moteur, ajouter `PRIMARY KEY` et `NOT NULL` selon `DumpColumn`. Ne pas tenter de reproduire index, triggers, vues ou contraintes exotiques.

`module.go` : ajouter `GET /connections/{id}/databases/{name}/export` — `exportDump` sérialise dans un fichier temporaire du data-dir puis le renomme avant envoi (évite une réponse partielle) ; répondre avec `Content-Type: application/json`, `Content-Disposition: attachment; filename="<name>.json"` ; le corps de la réponse n'est pas soumis à `api.limitBody`.

- [ ] **Step 4 : Vérifier que les tests passent**

Run : `cd core && go test ./internal/modules/databases/ -count=1`
Expected : PASS.

- [ ] **Step 5 : Commit**

```bash
git add core/internal/modules/databases
git commit -m "feat(f5): add portable JSON dump export and import"
```

---

### Task 4 : Import par tranches, routage final et sécurité

**Files:**
- Create: `core/internal/modules/databases/upload.go`
- Create: `core/internal/modules/databases/upload_test.go`
- Create: `core/internal/modules/databases/http_test.go`
- Modify: `core/internal/modules/databases/module.go`
- Modify: `core/internal/core/app_test.go:196-217`
- Modify: `core/internal/core/security_test.go:15-29`

**Interfaces:**
- Consumes : `applyDump`, `DumpFormat`, `MaxDumpBytes` (tâche 3) ; `exportDump` ; `newServer` (`core_test`).
- Produces :
  - `const ChunkSize = 512 << 10`
  - `type uploadSession struct{ ID string; Path string; Size int64; Expires time.Time }`
  - `func newUploadSession(host module.Host) (uploadSession, error)`
  - `func appendChunk(host module.Host, s *uploadSession, chunk []byte) error`
  - `func findUploadSession(host module.Host, id string) (uploadSession, bool)`
  - `func cleanupUploads(host module.Host, now time.Time, ttl time.Duration)`
  - `func readDumpFile(path string) (Dump, error)` (valide `format` et taille ≤ `MaxDumpBytes`)

- [ ] **Step 1 : Écrire les tests qui échouent**

```go
func TestChunkedUploadAssembly(t *testing.T) {
    // newUploadSession(host) ; 3 appendChunk de 512 Ko, 512 Ko, 100 octets ;
    // le fichier <session.Path> contient exactement la concaténation (comparer taille et hash).
    // appendChunk avec len(chunk) > ChunkSize doit échouer sans écrire.
    // findUploadSession renvoie la session ; cleanupUploads(host, now, 0) la supprime.
}

func TestUploadedDumpApplies(t *testing.T) {
    // assembler un dump SQLite valide par tranches, puis applyDump sur le fichier assemblé :
    // la base cible contient les lignes attendues.
}

func TestModuleRoutesBearerOnly(t *testing.T) { // dans core_test
    // newServer enregistre désormais databases.New() ;
    // GET /api/modules/databases/connections?token=<token> → 401
    // GET avec Bearer → 200 et corps {"connections":[]}
    // POST /api/modules/databases/connections avec Bearer et un corps contenant
    // "password" : la réponse 201 ne contient ni le mot de passe ni "password".
}
```

- [ ] **Step 2 : Vérifier que les tests échouent**

Run : `cd core && go test ./internal/modules/databases/ ./internal/core/ -run 'TestChunkedUploadAssembly|TestUploadedDumpApplies|TestModuleRoutesBearerOnly' -count=1`
Expected : FAIL, symboles non définis / route 404.

- [ ] **Step 3 : Implémenter l'assemblage et câbler les routes**

`upload.go` : registre `sync.Map` sur `*Module` ; `newUploadSession` crée `os.CreateTemp(host.DataDir(), "jarvis-db-import-*")`, ID `hex` de 8 bytes aléatoires, `Expires = now.Add(24*time.Hour)` ; `appendChunk` refuse `len(chunk) > ChunkSize` avant toute écriture, met à jour `Size` ; `findUploadSession` ignore les sessions expirées ; `cleanupUploads` supprime fichiers et entrées expirés, appelé au début de chaque upload et dans `Stop`. Aucune nouvelle table SQLite.

`module.go` : ajouter

```
POST /connections/{id}/databases/{name}/import/upload
POST /connections/{id}/databases/{name}/import/{sessionId}/apply
```

`upload` lit l'en-tête `X-Jarvis-Upload-Session` (ID `[A-Za-z0-9_-]{8,64}`, généré côté client), crée la session au premier appel, lit le corps avec `io.LimitReader(r.Body, ChunkSize+1)` et refuse au-delà ; répond `{"size": <total>}`. `apply` lit `{mode, targetName?, confirmName?}` (défaut `targetName` = `{name}`), récupère la session par `{sessionId}`, lit le dump via `readDumpFile`, appelle `applyDump`, puis supprime la session. Les erreurs passent par `writeErr`.

`core/internal/core/app_test.go` : ajouter `databases.New()` au slice de `core.Open` dans `newServer` et l'import correspondant. `core/internal/core/security_test.go` : ajouter `/api/modules/databases/connections` à la liste des chemins testés avec `?token=` et Bearer.

- [ ] **Step 4 : Vérifier que les tests passent**

Run : `cd core && go test ./... -count=1`
Expected : PASS.

- [ ] **Step 5 : Commit**

```bash
git add core/internal/modules/databases core/internal/core
git commit -m "feat(f5): add chunked import and secure module routes"
```

---

### Task 5 : Types et client API côté interface

**Files:**
- Modify: `ui/src/types.ts`
- Modify: `ui/src/api.ts:74`
- Create: `ui/src/dbApi.ts`

**Interfaces:**
- Consumes : `request<T>` de `api.ts`, `ApiError` (déjà exporté).
- Produces :
  - `DatabaseEngine`, `DatabaseConnection`, `DatabaseConnectionInput`, `DatabaseInfo`, `DumpColumn`, `DumpTable`, `DatabaseDump`, `ImportMode`, `ImportApplyInput` dans `types.ts`
  - `export` de `request<T>(path: string, init?: RequestInit): Promise<T>` dans `api.ts`
  - `export const dbApi` avec : `list(projectId?)`, `create(input)`, `get(id)`, `update(id, input)`, `remove(id)`, `test(id)`, `link(id, projectId)`, `unlink(id, projectId)`, `listDatabases(id)`, `createDatabase(id, name)`, `deleteDatabase(id, name, confirmName)`, `exportDatabase(id, name)`, `uploadChunk(id, name, sessionId, chunk)`, `applyImport(id, name, sessionId, input)`.

- [ ] **Step 1 : Écrire `dbApi.ts` et observer l'échec du typecheck**

Aucun test UI n'existe : le signal est le typecheck. Créer `ui/src/dbApi.ts` en important les types listés dans **Interfaces** (pas encore définis) et `request` (pas encore exporté), et en écrivant toutes les méthodes de `dbApi`. Tous les chemins sont préfixés `/modules/databases` ; `list` ajoute `?projectId=` si fourni ; `uploadChunk` envoie le `Uint8Array` en corps avec l'en-tête `X-Jarvis-Upload-Session` (sans `JSON.stringify`) ; `exportDatabase` retourne `request<string>` ; encoder chaque segment d'URL avec `encodeURIComponent`.

Run : `cd ui && npm run typecheck`
Expected : FAIL sur les imports manquants.

- [ ] **Step 2 : Ajouter les types et adapter `request`**

Dans `types.ts`, ajouter les interfaces avec les champs exacts : `DatabaseConnection` = `{id, name, engine, host, port, user, database, path, hasPassword, createdAt, updatedAt}` (pas de `password`) ; `DatabaseConnectionInput` = `{name, engine, host, port, user, password, database, path}` ; `DatabaseInfo` = `{name, tables}` ; `DatabaseDump` = `{format, source: {engine, database, exportedAt}, tables}` ; `DumpTable` = `{name, columns: DumpColumn[], rows: unknown[][]}` ; `DumpColumn` = `{name, type, nullable, primaryKey}` ; `ImportMode = 'create' | 'overwrite'` ; `ImportApplyInput = {mode, targetName?, confirmName?}`.

Dans `api.ts` (ligne 78), deux modifications : exporter `request` (`export async function request<T>`) et ne poser `Content-Type: application/json` que si `typeof init.body === 'string'`, afin que les tranches binaires ne soient pas étiquetées JSON. Aucune autre ligne.

- [ ] **Step 3 : Vérifier**

Run : `cd ui && npm run typecheck`
Expected : PASS.

- [ ] **Step 4 : Commit**

```bash
git add ui/src/types.ts ui/src/api.ts ui/src/dbApi.ts
git commit -m "feat(f5): add database API client and types"
```

---

### Task 6 : Gestion des connexions dans les réglages

**Files:**
- Create: `ui/src/components/ConnectionsPanel.tsx`
- Modify: `ui/src/pages/Settings.tsx`

**Interfaces:**
- Consumes : `dbApi`, `DatabaseConnection`, `DatabaseConnectionInput`, `DatabaseEngine`, `api.list()` (`ProjectView[]`), composants `Button`, `Field`, `Input`, `Modal`, `useToast`, `inputClass`, `cx` de `ui.tsx`, `errorMessage` de `helpers.ts`.
- Produces : composant par défaut `ConnectionsPanel` sans props, monté dans `Settings`.

- [ ] **Step 1 : Écrire le composant**

`ConnectionsPanel` : chargement de `dbApi.list()` et `api.list()` au montage ; tableau/listes des connexions avec moteur, hôte/chemin, base par défaut et projets associés ; boutons « Ajouter », « Modifier », « Tester », « Supprimer ». Formulaire dans un `Modal` (`Field`/`Input`) avec `name`, `engine` (`<select className={inputClass()}>`), `host`, `port`, `user`, `password` (type `password` + bouton bascule « Afficher »), `database`, `path` (visible seulement pour `sqlite`). À l'édition, le mot de passe démarre vide et n'est envoyé que s'il est saisi. Le test affiche « Connexion OK » / « Connexion impossible » via `toast`. La suppression passe par un `Modal` de confirmation. Les associations projets sont des cases à cocher qui appellent `dbApi.link`/`unlink`. Textes en français. Aucune classe de couleur, ombre ou dégradé : uniquement les tokens existants (`border-border`, `bg-bg-surface`, `text-text-muted`, etc.).

- [ ] **Step 2 : Monter le panneau dans Réglages**

Dans `Settings.tsx`, importer `ConnectionsPanel` et insérer `<ConnectionsPanel />` dans le `<div className="mt-6 grid gap-4">`, après la section « Cœur ».

- [ ] **Step 3 : Vérifier**

Run : `cd ui && npm run typecheck && npm run build`
Expected : PASS.

- [ ] **Step 4 : Commit**

```bash
git add ui/src/components/ConnectionsPanel.tsx ui/src/pages/Settings.tsx
git commit -m "feat(f5): add connections settings panel"
```

---

### Task 7 : Onglet Bases de données dans la page projet

**Files:**
- Create: `ui/src/components/DatabasesPanel.tsx`
- Modify: `ui/src/pages/Project.tsx:13,21,168-186`

**Interfaces:**
- Consumes : `dbApi`, `DatabaseConnection`, `DatabaseInfo`, `ImportMode`, `errorMessage`, `Button`, `Field`, `Input`, `Modal`, `useToast`, `inputClass`.
- Produces : `DatabasesPanel({ projectId }: { projectId: string })` ; nouvel onglet `'databases'` dans `Tab` et `VALID_TABS` de `Project.tsx`.

- [ ] **Step 1 : Écrire le panneau projet**

`DatabasesPanel` : charger `dbApi.list(projectId)` ; pour chaque connexion associée, un sélecteur de connexion puis `dbApi.listDatabases(id)` affichant `{name, tables}`. Actions : « Créer » (`Modal` avec nom), « Supprimer » (`Modal` avec saisie du nom — `confirmName`), « Exporter » (télécharger via `URL.createObjectURL` + `setTimeout(() => URL.revokeObjectURL(url), 0)`), « Importer ».

Import : sélection de fichier `.json`, lecture via `file.arrayBuffer()`, génération d'un `sessionId` avec `crypto.randomUUID()`, envoi de tranches de `512 * 1024` octets via `dbApi.uploadChunk`, puis `dbApi.applyImport` avec `{mode, targetName, confirmName}`. Mode par défaut `create`. Le mode `overwrite` révèle un champ où l'utilisateur tape le nom exact de la base ; le bouton reste désactivé tant que la saisie diffère du nom cible. Afficher la progression (« Envoi… x % ») et le résultat via `toast`.

- [ ] **Step 2 : Ajouter l'onglet dans la page projet**

Dans `Project.tsx` : `type Tab = 'logs' | 'terminal' | 'config' | 'databases'` ; `VALID_TABS` inclut `'databases'` ; ajouter `<TabsTrigger value="databases">Bases de données</TabsTrigger>` après « Terminal » et `<TabsContent value="databases"><DatabasesPanel projectId={project.id} /></TabsContent>`. La route hash existante `#/p/{id}/{tab}` fonctionne sans modification de `App.tsx`.

- [ ] **Step 3 : Vérifier**

Run : `cd ui && npm run typecheck && npm run build`
Expected : PASS.

- [ ] **Step 4 : Commit**

```bash
git add ui/src/components/DatabasesPanel.tsx ui/src/pages/Project.tsx
git commit -m "feat(f5): add databases tab to project page"
```
