package core_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jarvis.local/core/internal/api"
	"jarvis.local/core/internal/config"
	"jarvis.local/core/internal/core"
	"jarvis.local/core/internal/project"
	"jarvis.local/core/internal/store"
)

func TestCreateGeneratesDomain(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": "Mon Projet"})
	if res.StatusCode != 201 {
		t.Fatalf("create %d %s", res.StatusCode, res.Body)
	}
	var p project.View
	decode(t, res, &p)
	if p.Domain != "mon-projet.mg" {
		t.Fatalf("domain %q", p.Domain)
	}
}

func TestCreateRejectsDomainOutsideSuffix(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "domain": "demo.com"})
	if res.StatusCode != 400 {
		t.Fatalf("want 400, got %d %s", res.StatusCode, res.Body)
	}
}

func TestDomainCollision(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	if res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": "Alpha"}); res.StatusCode != 201 {
		t.Fatal(string(res.Body))
	}
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": "Beta", "domain": "alpha.mg"})
	if res.StatusCode != 409 {
		t.Fatalf("want 409, got %d %s", res.StatusCode, res.Body)
	}
}

func TestInfoAndRootCADisabled(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	res := do(t, http.MethodGet, srv.URL+"/api/info", token, nil)
	if res.StatusCode != 200 {
		t.Fatalf("info %d %s", res.StatusCode, res.Body)
	}
	var info api.Info
	decode(t, res, &info)
	if info.DomainSuffix != "mg" || info.Proxy.Enabled {
		t.Fatalf("info %+v", info)
	}
	res = do(t, http.MethodGet, srv.URL+"/api/tls/root", token, nil)
	if res.StatusCode != 404 {
		t.Fatalf("root ca %d %s", res.StatusCode, res.Body)
	}
}

func TestDNSConfig(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	for _, name := range []string{"Alpha", "Beta"} {
		if res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": name}); res.StatusCode != 201 {
			t.Fatal(string(res.Body))
		}
	}
	body, err := os.ReadFile(filepath.Join(app.DataDir(), "dnsmasq", "jarvis.conf"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{"address=/.mg/127.0.0.1", "address=/.mg/::1"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
}

func TestStoredForeignDomainRepairedOnOpen(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := st.Insert(project.Project{Name: "Etranger", Dir: dir, Type: project.TypeOther, Port: 8001, Domain: "foo.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Proxy = false
	cfg.PortMin = 20000
	cfg.PortMax = 65000
	cfg.StopGrace = 400 * time.Millisecond
	app, err := core.Open(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	assertDomainRepaired(t, app, foreign.ID)
}

func TestImportedForeignDomainRepaired(t *testing.T) {
	src := t.TempDir()
	st, err := store.Open(filepath.Join(src, "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := st.Insert(project.Project{Name: "Importe", Dir: src, Type: project.TypeOther, Command: "echo hi", Port: 8001, Domain: "foo.com"})
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(src, "backup.sqlite")
	if err := st.ExportTo(backup); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}

	app, srv := newServer(t)
	token := app.Token()
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/import", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 204 {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("import %d %s", res.StatusCode, body)
	}
	assertDomainRepaired(t, app, foreign.ID)
}

// assertDomainRepaired checks the persisted repair and its effect on dnsmasq:
// a foreign foo.com must never become an address=/.com/ entry under suffix mg.
func assertDomainRepaired(t *testing.T, app *core.App, id string) {
	t.Helper()
	items, err := app.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range items {
		if p.ID != id {
			continue
		}
		found = true
		if p.Domain == "foo.com" || !strings.HasSuffix(p.Domain, ".mg") {
			t.Fatalf("domaine étranger non réparé : %q", p.Domain)
		}
	}
	if !found {
		t.Fatalf("projet %s introuvable : %+v", id, items)
	}
	body, err := os.ReadFile(filepath.Join(app.DataDir(), "dnsmasq", "jarvis.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "address=/.com/") {
		t.Fatalf("suffixe étranger dans la config DNS :\n%s", body)
	}
}

func TestEnsureDomainsOnOpen(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := st.Insert(project.Project{Name: "Legacy", Dir: dir, Type: project.TypeOther, Port: 8001})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.Proxy = false
	cfg.PortMin = 20000
	cfg.PortMax = 65000
	cfg.StopGrace = 400 * time.Millisecond
	app, err := core.Open(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	items, err := app.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range items {
		if p.ID == legacy.ID && p.Domain == "legacy.mg" {
			return
		}
	}
	t.Fatalf("legacy domain missing: %+v", items)
}
