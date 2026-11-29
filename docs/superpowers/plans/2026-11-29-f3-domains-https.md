# F3 — Domaines locaux et HTTPS — Plan d'implémentation

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Donner à chaque projet un domaine local unique (`slug.mg`) proxifié en HTTPS par Caddy, avec une autorité de certification locale téléchargeable et une configuration dnsmasq générée.

**Architecture:** Le domaine devient une colonne de la fiche projet, générée depuis le nom et validée avant toute injection. Un gestionnaire `internal/proxy` construit un Caddyfile, l'adapte en JSON et recharge Caddy embarqué à chaque mutation. Le cœur expose l'état du proxy, le certificat racine et le chemin DNS via l'API ; il continue de fonctionner si Caddy échoue.

**Tech Stack:** Go 1.26+, Caddy v2.11.9 embarqué, SQLite (`modernc.org/sqlite`), dnsmasq.

**Spec:** `docs/superpowers/specs/2026-11-29-f3-f4-design.md`

## Global Constraints

- Le cœur et Caddy écoutent uniquement sur la boucle locale.
- Les routes API restent protégées par le jeton, sauf `GET /api/health`.
- Aucun domaine invalide ne doit être injecté dans un Caddyfile.
- Les ports 80/443 sont le défaut ; en cas d'échec d'écoute, repli sur 8080/8443.
- Le cœur ne doit pas refuser de démarrer si Caddy échoue.
- Les erreurs publiques utilisent `fail.New(status, code, message)` et les messages sont en français.
- Les tests Go s'exécutent avec `cd core && go test ./...`.

## Review Focus

- Domaine avec majuscules, accents ou caractères spéciaux : doit être rejeté ou slugifié, jamais injecté brut dans Caddy.
- Port 80/443 occupé : le proxy doit basculer sur 8080/8443 et `/api/info` doit exposer les ports réels.
- Certificat racine absent avant le premier certificat : `/api/tls/root` doit répondre 404 avec un message clair, sans panique.
- Projet renommé, supprimé ou re-porté : l'ancien domaine doit disparaître du Caddyfile au prochain `Sync`.
- Caddy en échec : les projets restent listables, créables et pilotables ; l'erreur est visible dans `/api/info`.

---

### Task 1: Domaine : slug, validation, construction

**Files:**
- Create: `core/internal/project/domain.go`
- Test: `core/internal/project/domain_test.go`

**Interfaces:**
- Produces: `func Slug(name string) string`
- Produces: `func DomainFor(name, suffix string) string`
- Produces: `func ValidateDomain(domain, suffix string) error`

- [ ] **Step 1: Write the failing tests**

```go
package project

import "testing"

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Mon Projet":          "mon-projet",
		"Café de l'été":       "cafe-de-l-ete",
		"  --Projet--  ":      "projet",
		"Projet_42":           "projet-42",
		"Étude & Développement": "etude-developpement",
		"---":                 "projet",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Fatalf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDomainFor(t *testing.T) {
	if got := DomainFor("Mon Projet", "mg"); got != "mon-projet.mg" {
		t.Fatalf("got %q", got)
	}
	if got := DomainFor("Mon Projet", ".mg"); got != "mon-projet.mg" {
		t.Fatalf("got %q", got)
	}
}

func TestValidateDomain(t *testing.T) {
	valid := []string{"demo.mg", "mon-projet.mg", "a.b.mg"}
	for _, d := range valid {
		if err := ValidateDomain(d, "mg"); err != nil {
			t.Fatalf("%q should be valid: %v", d, err)
		}
	}
	invalid := []string{"", "Demo.mg", "demo..mg", "demo.com", "demo mg", "-demo.mg", "demo-.mg"}
	for _, d := range invalid {
		if err := ValidateDomain(d, "mg"); err == nil {
			t.Fatalf("%q should be invalid", d)
		}
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/project -run 'TestSlug|TestDomainFor|TestValidateDomain' -v`
Expected: FAIL with `undefined: Slug` (et al.).

- [ ] **Step 3: Implement `domain.go`**

Signature exacte :

```go
func Slug(name string) string
func DomainFor(name, suffix string) string
func ValidateDomain(domain, suffix string) error
```

Règles : minuscules, translittération des accents français, caractères non `[a-z0-9]` remplacés par `-`, tirets consécutifs réduits, longueur max 40, repli `projet`. `DomainFor` ajoute `.` + suffixe sans doubler le point. `ValidateDomain` vérifie la regex `^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`, la longueur ≤ 253, et le suffixe `.<suffixe>`.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/project -run 'TestSlug|TestDomainFor|TestValidateDomain' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add core/internal/project/domain.go core/internal/project/domain_test.go
git commit -m "feat(domain): ajouter slug et validation des domaines locaux"
```

---

### Task 2: Persistance du domaine et migration SQLite

**Files:**
- Modify: `core/internal/project/project.go`
- Modify: `core/internal/store/store.go`
- Test: `core/internal/store/store_test.go`

**Interfaces:**
- Consumes: `project.Project`, `project.CreateRequest`, `project.UpdateRequest`
- Produces: champ `Domain string` sur `project.Project` (JSON `domain`)
- Produces: champs `Domain *string` sur `CreateRequest` et `UpdateRequest`
- Produces: `func (s *Store) DomainExists(domain, exceptID string) (bool, error)`
- Produces: migration ajoutant `domain TEXT NOT NULL DEFAULT ''` et l'index unique partiel `projects_domain`

- [ ] **Step 1: Write the failing tests**

```go
package store

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"jarvis.local/core/internal/project"
)

func TestStoreDomainRoundTrip(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil { t.Fatal(err) }
	defer s.Close()
	p, err := s.Insert(project.Project{Name: "alpha", Dir: "/tmp", Type: project.TypeOther, Port: 8001, Domain: "alpha.mg"})
	if err != nil { t.Fatal(err) }
	got, err := s.Get(p.ID)
	if err != nil || got.Domain != "alpha.mg" { t.Fatalf("got %+v err %v", got, err) }
	got.Domain = "beta.mg"
	if err := s.Save(got); err != nil { t.Fatal(err) }
	again, _ := s.Get(p.ID)
	if again.Domain != "beta.mg" { t.Fatalf("domain %q", again.Domain) }
}

func TestStoreDomainUnique(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil { t.Fatal(err) }
	defer s.Close()
	if _, err := s.Insert(project.Project{Name: "a", Dir: "/tmp", Type: project.TypeOther, Port: 8001, Domain: "same.mg"}); err != nil { t.Fatal(err) }
	if _, err := s.Insert(project.Project{Name: "b", Dir: "/tmp", Type: project.TypeOther, Port: 8002, Domain: "same.mg"}); err == nil {
		t.Fatal("expected unique domain error")
	}
	ok, err := s.DomainExists("same.mg", "")
	if err != nil || !ok { t.Fatalf("DomainExists = %v, %v", ok, err) }
}

func TestStoreMigrationAddsDomain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil { t.Fatal(err) }
	_, err = db.Exec(`CREATE TABLE projects (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, dir TEXT NOT NULL, type TEXT NOT NULL, command TEXT NOT NULL, env_json TEXT NOT NULL, port INTEGER NOT NULL UNIQUE, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
		INSERT INTO projects VALUES ('p_1','legacy','/tmp','other','','{}',8001,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');`)
	if err != nil { t.Fatal(err) }
	_ = db.Close()
	s, err := Open(path)
	if err != nil { t.Fatal(err) }
	defer s.Close()
	got, err := s.Get("p_1")
	if err != nil || got.Domain != "" { t.Fatalf("got %+v err %v", got, err) }
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/store -v`
Expected: FAIL (champ `Domain` inexistant, colonne absente).

- [ ] **Step 3: Implement the model and store changes**

- Ajouter `Domain string \`json:"domain"\`` à `project.Project`.
- Ajouter `Domain *string \`json:"domain"\`` à `CreateRequest` et `UpdateRequest`.
- Dans `schema`, ajouter `domain TEXT NOT NULL DEFAULT ''` et `CREATE UNIQUE INDEX IF NOT EXISTS projects_domain ON projects(domain) WHERE domain <> '';`.
- Dans `migrate`, appeler `ensureColumn("projects", "domain", "ALTER TABLE projects ADD COLUMN domain TEXT NOT NULL DEFAULT ''")` puis créer l'index.
- `ensureColumn` lit `PRAGMA table_info(projects)` et n'exécute l'ALTER que si la colonne manque.
- Ajouter `domain` à `projectCols`, `Insert`, `Save`, `scanProject`.
- Ajouter `DomainExists(domain, exceptID string) (bool, error)` avec `SELECT COUNT(*) FROM projects WHERE domain = ? AND id <> ?`.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/store -v`
Expected: PASS.

- [ ] **Step 5: Run the existing suite**

Run: `cd core && go test ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add core/internal/project/project.go core/internal/store/store.go core/internal/store/store_test.go
git commit -m "feat(store): persister le domaine et migrer les bases existantes"
```

---

### Task 3: Configuration du suffixe, des ports et du proxy

**Files:**
- Modify: `core/internal/config/config.go`
- Modify: `core/internal/config/config_test.go`
- Modify: `core/internal/core/app_test.go` (désactiver le proxy dans `newServer`)

**Interfaces:**
- Produces: `Config.DomainSuffix string`, `Config.HTTPPort int`, `Config.HTTPSPort int`, `Config.Proxy bool`, `Config.ProxyBind string`
- Produces: flags `--domain-suffix`, `--http-port`, `--https-port`, `--proxy`, `--proxy-bind`
- Produces: variables `JARVIS_DOMAIN_SUFFIX`, `JARVIS_HTTP_PORT`, `JARVIS_HTTPS_PORT`, `JARVIS_PROXY`, `JARVIS_PROXY_BIND`

- [ ] **Step 1: Write the failing tests**

```go
func TestProxyDefaults(t *testing.T) {
	cfg := Default()
	if !cfg.Proxy || cfg.DomainSuffix != "mg" || cfg.HTTPPort != 80 || cfg.HTTPSPort != 443 || cfg.ProxyBind != "127.0.0.1" {
		t.Fatalf("defaults %+v", cfg)
	}
}

func TestValidateProxyBindLoopback(t *testing.T) {
	cfg := Default()
	cfg.ProxyBind = "0.0.0.0"
	if err := cfg.Validate(); err == nil { t.Fatal("expected refusal") }
	cfg.ProxyBind = "127.0.0.1"
	if err := cfg.Validate(); err != nil { t.Fatal(err) }
	cfg.Proxy = false
	cfg.ProxyBind = "0.0.0.0"
	if err := cfg.Validate(); err != nil { t.Fatal(err) }
}

func TestParseProxyFlags(t *testing.T) {
	cfg, err := Parse([]string{"--proxy=false", "--domain-suffix", "local", "--http-port", "8080", "--https-port", "8443", "--proxy-bind", "localhost"}, io.Discard)
	if err != nil { t.Fatal(err) }
	if cfg.Proxy || cfg.DomainSuffix != "local" || cfg.HTTPPort != 8080 || cfg.HTTPSPort != 8443 || cfg.ProxyBind != "localhost" {
		t.Fatalf("got %+v", cfg)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/config -v`
Expected: FAIL (champs inconnus).

- [ ] **Step 3: Implement config**

- Ajouter les champs et les valeurs par défaut.
- Ajouter les flags et `envBool`.
- `Validate` : normaliser le suffixe sans point initial, refuser un suffixe vide ou contenant autre chose que `[a-z0-9.-]`, refuser un port hors `1..65535`, et si `Proxy` est vrai, exiger `loopback(ProxyBind)`.
- Dans `core/internal/core/app_test.go`, `newServer` doit mettre `cfg.Proxy = false`.

- [ ] **Step 4: Run tests**

Run: `cd core && go test ./internal/config ./internal/core -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add core/internal/config core/internal/core/app_test.go
git commit -m "feat(config): ajouter les réglages du proxy et du suffixe de domaine"
```

---

### Task 4: Gestionnaire Caddy

**Files:**
- Create: `core/internal/proxy/proxy.go`
- Create: `core/internal/proxy/caddyfile.go`
- Test: `core/internal/proxy/proxy_test.go`

**Interfaces:**
- Produces: `type Config struct { DataDir, Bind, DomainSuffix string; HTTPPort, HTTPSPort int }`
- Produces: `type Status struct { Enabled, OK bool; HTTPPort, HTTPSPort int; Error, RootCA string }` (tags JSON)
- Produces: `func New(cfg Config, log *slog.Logger) *Manager`
- Produces: `func (m *Manager) Sync(projects []project.Project) error`
- Produces: `func (m *Manager) Status() Status`
- Produces: `func (m *Manager) RootCA() ([]byte, error)`
- Produces: `func (m *Manager) Close() error`
- Produces (interne, testé) : `func buildCaddyfile(cfg Config, projects []project.Project, httpPort, httpsPort int) string`

- [ ] **Step 1: Write the failing unit tests**

```go
package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"jarvis.local/core/internal/project"
)

func TestBuildCaddyfile(t *testing.T) {
	cfg := Config{DataDir: "/data", Bind: "127.0.0.1", HTTPPort: 8080, HTTPSPort: 8443, DomainSuffix: "mg"}
	projects := []project.Project{
		{Domain: "alpha.mg", Port: 8001},
		{Domain: "beta.mg", Port: 8002},
		{Domain: "bad domain", Port: 8003},
	}
	body := buildCaddyfile(cfg, projects, 8080, 8443)
	for _, want := range []string{"admin off", "skip_install_trust", "local_certs", "https_port 8443", "bind 127.0.0.1", "reverse_proxy 127.0.0.1:8001", "https://alpha.mg", "https://beta.mg"} {
		if !strings.Contains(body, want) { t.Fatalf("missing %q in\n%s", want, body) }
	}
	if strings.Contains(body, "bad domain") { t.Fatal("invalid domain must be skipped") }
}

func TestRootCAMissing(t *testing.T) {
	m := New(Config{DataDir: t.TempDir(), Bind: "127.0.0.1", DomainSuffix: "mg"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer m.Close()
	if _, err := m.RootCA(); err == nil { t.Fatal("expected missing CA error") }
	if !strings.Contains(m.Status().RootCA, "root.crt") { t.Fatalf("status %+v", m.Status()) }
}

func TestCaddyProxiesHTTPS(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "backend-ok") }))
	defer backend.Close()
	backendPort := backend.Listener.Addr().(*net.TCPAddr).Port

	httpPort := freePort(t)
	httpsPort := freePort(t)
	m := New(Config{DataDir: t.TempDir(), Bind: "127.0.0.1", DomainSuffix: "test", HTTPPort: httpPort, HTTPSPort: httpsPort}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer m.Close()
	if err := m.Sync([]project.Project{{Domain: "demo.test", Port: backendPort}}); err != nil { t.Fatal(err) }
	ca, err := m.RootCA()
	if err != nil { t.Fatal(err) }
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) { t.Fatal("invalid CA") }
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "demo.test"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, fmt.Sprintf("127.0.0.1:%d", httpsPort))
		},
	}}
	deadline := time.Now().Add(8 * time.Second)
	for {
		res, err := client.Get("https://demo.test/")
		if err == nil {
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(body) != "backend-ok" { t.Fatalf("body %q", body) }
			break
		}
		if time.Now().After(deadline) { t.Fatalf("proxy not ready: %v", err) }
		time.Sleep(100 * time.Millisecond)
	}
	if st := m.Status(); !st.OK || st.HTTPSPort != httpsPort { t.Fatalf("status %+v", st) }
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil { t.Fatal(err) }
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestMain(m *testing.M) { os.Exit(m.Run()) }
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/proxy -v`
Expected: FAIL (package absent).

- [ ] **Step 3: Implement the Caddy manager**

Imports obligatoires :

```go
import (
	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	_ "github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	_ "github.com/caddyserver/caddy/v2/modules/standard"
)
```

- `buildCaddyfile` : bloc global `admin off`, `skip_install_trust`, `local_certs`, `storage file_system { root <data-dir>/caddy }`, `http_port`, `https_port`, `log` fichier `<data-dir>/caddy.log` (roll 5 MiB, keep 2). Pour chaque projet dont `project.ValidateDomain(p.Domain, cfg.DomainSuffix) == nil`, ajouter `https://<domaine> { bind <cfg.Bind>; reverse_proxy 127.0.0.1:<port> }`.
- Échapper les chemins avec `strconv.Quote`.
- `Sync` : verrou, construire, `adapter := caddyconfig.GetAdapter("caddyfile")`, `jsonCfg, _, err := adapter.Adapt(...)`, puis `caddy.Load(jsonCfg, true)`.
- Repli : si le premier chargement échoue et que les ports demandés sont 80/443, réessayer avec 8080/8443 ; ne le faire qu'au premier chargement. Mettre à jour `Status.HTTPPort/HTTPSPort` avec les ports réels.
- `Status` renvoie `Enabled: true`, `OK`, ports, `Error`, `RootCA` (`<data-dir>/caddy/pki/authorities/local/root.crt`).
- `RootCA` lit le fichier ; s'il manque, `fail.New(404, "ca_missing", "Le certificat local n'est pas encore généré. Démarrez un projet.")`.
- `Close` appelle `caddy.Stop()` et remet `started = false`.

- [ ] **Step 4: Run test to verify it passes**

Run: `cd core && go test ./internal/proxy -v`
Expected: PASS, y compris le proxy HTTPS réel.

- [ ] **Step 5: Commit**

```bash
git add core/internal/proxy
git commit -m "feat(proxy): embarquer Caddy et proxifier les domaines en HTTPS"
```

---

### Task 5: Brancher le proxy dans le cœur et exposer `/api/info` + `/api/tls/root`

**Files:**
- Modify: `core/internal/core/app.go`
- Modify: `core/internal/api/server.go`
- Modify: `core/internal/core/app_test.go`
- Test: `core/internal/core/domain_test.go`

**Interfaces:**
- Produces: `api.Info` avec `Version`, `Listen`, `DataDir`, `DomainSuffix`, `HTTPPort`, `HTTPSPort`, `Proxy proxy.Status`, `DNSConfigPath`
- Produces: `Service.Info(ctx context.Context) (Info, error)`
- Produces: `Service.RootCA(ctx context.Context) ([]byte, error)`
- Produces: `core.App.Info`, `core.App.RootCA`
- Produces: routes `GET /api/info`, `GET /api/tls/root`
- Produces (interne) : `ensureDomains`, `uniqueDomain`, `syncProxy`

- [ ] **Step 1: Write the failing tests**

```go
func TestCreateGeneratesDomain(t *testing.T) {
	_, srv := newServer(t)
	token := tokenOf(t, srv)
	dir := t.TempDir()
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": dir, "name": "Mon Projet"})
	if res.StatusCode != 201 { t.Fatalf("create %d %s", res.StatusCode, res.Body) }
	var p project.View
	decode(t, res, &p)
	if p.Domain != "mon-projet.mg" { t.Fatalf("domain %q", p.Domain) }
}

func TestCreateRejectsDomainOutsideSuffix(t *testing.T) {
	_, srv := newServer(t)
	token := tokenOf(t, srv)
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "domain": "demo.com"})
	if res.StatusCode != 400 { t.Fatalf("want 400, got %d %s", res.StatusCode, res.Body) }
}

func TestDomainCollision(t *testing.T) {
	_, srv := newServer(t)
	token := tokenOf(t, srv)
	if res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": "Alpha"}); res.StatusCode != 201 { t.Fatal(res.Body) }
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": "Beta", "domain": "alpha.mg"})
	if res.StatusCode != 409 { t.Fatalf("want 409, got %d %s", res.StatusCode, res.Body) }
}

func TestInfoAndRootCADisabled(t *testing.T) {
	_, srv := newServer(t)
	token := tokenOf(t, srv)
	res := do(t, http.MethodGet, srv.URL+"/api/info", token, nil)
	if res.StatusCode != 200 { t.Fatalf("info %d %s", res.StatusCode, res.Body) }
	var info api.Info
	decode(t, res, &info)
	if info.DomainSuffix != "mg" || info.Proxy.Enabled { t.Fatalf("info %+v", info) }
	res = do(t, http.MethodGet, srv.URL+"/api/tls/root", token, nil)
	if res.StatusCode != 404 { t.Fatalf("root ca %d %s", res.StatusCode, res.Body) }
}
```

Ajouter aussi `TestEnsureDomainsOnOpen` : créer une base avec `store.Open`, insérer un projet sans domaine, fermer, ouvrir `core.Open` avec `Proxy=false`, puis vérifier que `List` renvoie un domaine généré.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/core -run 'TestCreateGeneratesDomain|TestCreateRejectsDomainOutsideSuffix|TestDomainCollision|TestInfoAndRootCADisabled|TestEnsureDomainsOnOpen' -v`
Expected: FAIL.

- [ ] **Step 3: Implement the wiring**

- `core.App` ajoute `proxy *proxy.Manager` et `dnsPath string`.
- `core.Open` : après `sup.Reconcile()`, appeler `a.ensureDomains(cfg.DomainSuffix)`. Si `cfg.Proxy`, créer `proxy.New(...)` et appeler `Sync(store.List())` ; une erreur est journalisée mais ne bloque pas `Open`.
- `ensureDomains` : lister, collecter les domaines utilisés, générer un domaine pour chaque fiche vide via `uniqueDomain(p.Name)`, `store.Save`.
- `uniqueDomain(name string)` : `project.DomainFor(name, cfg.DomainSuffix)`, puis `-2`, `-3`… tant que `store.DomainExists` est vrai.
- `Create` : si `req.Domain != nil`, valider avec `project.ValidateDomain` et vérifier l'unicité ; sinon `uniqueDomain(name)`. Insérer avec le domaine.
- `Update` : si `req.Domain != nil`, valider et vérifier l'unicité (en excluant l'id), puis `p.Domain = domain`.
- Après `Create`, `Update`, `Delete`, `Import` : appeler `a.syncProxy()` (liste + `proxy.Sync`), sans faire échouer la mutation.
- `Info` : renvoyer les champs, `Proxy: a.proxy.Status()` ou `proxy.Status{Enabled:false}` si désactivé, `DNSConfigPath: filepath.Join(dataDir, "dnsmasq", "jarvis.conf")`.
- `RootCA` : si proxy absent, `fail.New(404, "proxy_disabled", "Le proxy local est désactivé.")` ; sinon `a.proxy.RootCA()`.
- `api.New` : ajouter les routes `GET /api/info` et `GET /api/tls/root` avec `h.wrap`.
- `api.Service` : ajouter `Info` et `RootCA`.
- `api.Info` : struct avec tags JSON exacts.
- `Run` et `Close` : appeler `a.proxy.Close()` avant `store.Close()`.

- [ ] **Step 4: Run tests**

Run: `cd core && go test ./internal/core ./internal/api -v`
Expected: PASS.

- [ ] **Step 5: Run the full suite**

Run: `cd core && go test ./...`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add core/internal/core core/internal/api
git commit -m "feat(core): générer les domaines et exposer l'état du proxy"
```

---

### Task 6: Configuration dnsmasq, scripts et documentation

**Files:**
- Modify: `core/internal/core/app.go`
- Test: `core/internal/core/domain_test.go`
- Create: `scripts/trust-ca.sh`
- Create: `scripts/setup-dns.sh`
- Modify: `core/README.md`
- Modify: `README.md`

**Interfaces:**
- Produces (interne) : `writeDNSConfig(projects []project.Project) error`
- Produces: `<data-dir>/dnsmasq/jarvis.conf`

- [ ] **Step 1: Write the failing test**

```go
func TestDNSConfig(t *testing.T) {
	app, srv := newServer(t)
	token := tokenOf(t, srv)
	for _, name := range []string{"Alpha", "Beta"} {
		if res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": name}); res.StatusCode != 201 { t.Fatal(res.Body) }
	}
	body, err := os.ReadFile(filepath.Join(app.DataDir(), "dnsmasq", "jarvis.conf"))
	if err != nil { t.Fatal(err) }
	text := string(body)
	for _, want := range []string{"address=/.mg/127.0.0.1", "address=/.mg/::1"} {
		if !strings.Contains(text, want) { t.Fatalf("missing %q in\n%s", want, text) }
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd core && go test ./internal/core -run TestDNSConfig -v`
Expected: FAIL (fichier absent).

- [ ] **Step 3: Implement DNS generation**

- `writeDNSConfig` : collecter les suffixes uniques des domaines des projets + `cfg.DomainSuffix`, écrire `<data-dir>/dnsmasq/jarvis.conf` en `0600`, avec une ligne `address=/.<suffixe>/127.0.0.1` et `address=/.<suffixe>/::1` par suffixe.
- Appeler `writeDNSConfig` après chaque `syncProxy` et au démarrage, même si le proxy est désactivé.
- Une erreur d'écriture est journalisée, pas fatale.

- [ ] **Step 4: Add the scripts**

`scripts/trust-ca.sh` : `set -euo pipefail`, `DATA_DIR="${JARVIS_DATA_DIR:-$HOME/.local/share/jarvis}"`, vérifier `<data-dir>/caddy/pki/authorities/local/root.crt`, `sudo cp` vers `/usr/local/share/ca-certificates/jarvis-local-ca.crt`, `sudo update-ca-certificates`, message pour Firefox et les autres appareils.

`scripts/setup-dns.sh` : vérifier `<data-dir>/dnsmasq/jarvis.conf`, `sudo cp` vers `/etc/dnsmasq.d/jarvis.conf`, `sudo systemctl restart dnsmasq`, message de vérification avec `dig`.

Rendre les deux exécutables (`chmod +x`).

- [ ] **Step 5: Update the documentation**

`core/README.md` : nouvelles options (`--domain-suffix`, `--http-port`, `--https-port`, `--proxy`, `--proxy-bind`), routes `/api/info` et `/api/tls/root`, domaine dans les fiches, HTTPS local, CA, dnsmasq, repli de ports.

`README.md` : mentionner F3 comme livré, le démarrage, `make setcap`, `scripts/trust-ca.sh`, `scripts/setup-dns.sh`, l'URL `https://<domaine>`.

- [ ] **Step 6: Run tests**

Run: `cd core && go test ./internal/core -run TestDNSConfig -v && go test ./...`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add core/internal/core scripts core/README.md README.md
git commit -m "feat(dns): générer la configuration dnsmasq et documenter HTTPS local"
```

---

### Task 7: Vérification F3 de bout en bout

- [ ] **Step 1: Run the full Go suite**

Run: `cd core && go test ./...`
Expected: PASS.

- [ ] **Step 2: Build the binary**

Run: `cd core && go build -trimpath -o bin/jarvis ./cmd/jarvis`
Expected: exit 0.

- [ ] **Step 3: Smoke test manual**

```bash
cd core
DATA=$(mktemp -d)
./bin/jarvis --data-dir "$DATA" --proxy --http-port 8080 --https-port 8443 --print-token &
# créer un projet avec un dossier de test, puis curl --resolve demo.mg:8443:127.0.0.1 --cacert "$DATA/caddy/pki/authorities/local/root.crt" https://demo.mg:8443/
```

Expected: le domaine répond via Caddy, le certificat est accepté avec la CA locale, `/api/info` renvoie les ports 8080/8443.

- [ ] **Step 4: Commit any fixes**

```bash
git add -A
git commit -m "test(f3): vérifier le proxy HTTPS de bout en bout"
```
