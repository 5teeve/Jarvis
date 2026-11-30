package core_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"jarvis.local/core/internal/config"
	"jarvis.local/core/internal/core"
	"jarvis.local/core/internal/module"
	"jarvis.local/core/internal/modules/databases"
	"jarvis.local/core/internal/project"
)

type helloMod struct{}

func (helloMod) ID() string { return "hello" }
func (helloMod) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("pong"))
	})
}
func (helloMod) Start(context.Context, module.Host) error { return nil }
func (helloMod) Stop(context.Context) error               { return nil }

func TestAPILifecycle(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()

	res := do(t, http.MethodGet, srv.URL+"/api/health", "", nil)
	if res.StatusCode != 200 {
		t.Fatalf("health %d", res.StatusCode)
	}

	res = do(t, http.MethodGet, srv.URL+"/api/projects", "", nil)
	if res.StatusCode != 401 {
		t.Fatalf("want 401, got %d", res.StatusCode)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"scripts":{"dev":"vite"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res = do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": dir, "env": map[string]string{"FOO": "bar"}})
	if res.StatusCode != 201 {
		t.Fatalf("create %d %s", res.StatusCode, res.Body)
	}
	var created project.View
	decode(t, res, &created)
	if created.Type != project.TypeNode || created.Command != "npm run dev" || created.Port < 20000 || created.Status != project.StatusStopped {
		t.Fatalf("sheet %+v", created)
	}
	if created.Env["FOO"] != "bar" {
		t.Fatalf("env %+v", created.Env)
	}

	res = do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{"dir": t.TempDir(), "name": "second"})
	if res.StatusCode != 201 {
		t.Fatalf("second %d %s", res.StatusCode, res.Body)
	}
	var second project.View
	decode(t, res, &second)
	if second.Port == created.Port {
		t.Fatal("ports must differ")
	}

	res = do(t, http.MethodPatch, srv.URL+"/api/projects/"+created.ID, token, map[string]any{"command": "echo bonjour-api"})
	if res.StatusCode != 200 {
		t.Fatalf("patch %d %s", res.StatusCode, res.Body)
	}

	res = do(t, http.MethodPost, srv.URL+"/api/projects/"+created.ID+"/start", token, nil)
	if res.StatusCode != 200 {
		t.Fatalf("start %d %s", res.StatusCode, res.Body)
	}
	waitLogAPI(t, srv.URL, token, created.ID, "bonjour-api")

	res = do(t, http.MethodGet, srv.URL+"/api/projects/"+created.ID+"/sessions?limit=5", token, nil)
	decode(t, res, new(map[string]any))
	if res.StatusCode != 200 {
		t.Fatalf("sessions %d", res.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, strings.Replace(srv.URL, "http", "ws", 1)+"/api/events?token="+token, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	seenSnapshot := false
	for !seenSnapshot {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ev map[string]any
		if err := json.Unmarshal(msg, &ev); err != nil {
			t.Fatal(err)
		}
		if ev["type"] == "snapshot" && ev["projectId"] == created.ID {
			seenSnapshot = true
		}
	}

	res = do(t, http.MethodDelete, srv.URL+"/api/projects/"+second.ID, token, nil)
	if res.StatusCode != 204 {
		t.Fatalf("delete %d %s", res.StatusCode, res.Body)
	}

	res = do(t, http.MethodGet, srv.URL+"/api/modules/hello/ping", token, nil)
	if res.StatusCode != 200 || string(res.Body) != "pong" {
		t.Fatalf("module %d %s", res.StatusCode, res.Body)
	}
	res = do(t, http.MethodGet, srv.URL+"/api/modules/hello/ping", "", nil)
	if res.StatusCode != 401 {
		t.Fatalf("module auth %d", res.StatusCode)
	}
}

func TestExportImport(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{
		"dir": t.TempDir(), "name": "alpha", "type": "other", "command": "echo hi",
	})
	if res.StatusCode != 201 {
		t.Fatalf("create %d %s", res.StatusCode, res.Body)
	}
	res = do(t, http.MethodGet, srv.URL+"/api/export", token, nil)
	if res.StatusCode != 200 || !bytes.HasPrefix(res.Body, []byte("SQLite format 3")) {
		t.Fatalf("export %d %q", res.StatusCode, trim(res.Body))
	}
	backup := append([]byte(nil), res.Body...)

	var created project.View
	res = do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{
		"dir": t.TempDir(), "name": "alpha",
	})
	// name taken
	if res.StatusCode != 409 {
		t.Fatalf("duplicate name %d %s", res.StatusCode, res.Body)
	}

	res = do(t, http.MethodGet, srv.URL+"/api/projects", token, nil)
	var list struct {
		Projects []project.View `json:"projects"`
	}
	decode(t, res, &list)
	if len(list.Projects) != 1 {
		t.Fatal(list.Projects)
	}
	id := list.Projects[0].ID
	res = do(t, http.MethodDelete, srv.URL+"/api/projects/"+id, token, nil)
	if res.StatusCode != 204 {
		t.Fatalf("delete %d %s", res.StatusCode, res.Body)
	}

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/import", bytes.NewReader(backup))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	raw, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Body.Close()
	if raw.StatusCode != 204 {
		b, _ := io.ReadAll(raw.Body)
		t.Fatalf("import %d %s", raw.StatusCode, b)
	}
	res = do(t, http.MethodGet, srv.URL+"/api/projects", token, nil)
	decode(t, res, &list)
	if len(list.Projects) != 1 || list.Projects[0].Name != "alpha" {
		t.Fatalf("after import %+v", list.Projects)
	}
	_ = created

	res = do(t, http.MethodPost, srv.URL+"/api/import", token, []byte("not a database"))
	if res.StatusCode != 400 {
		t.Fatalf("bad import %d %s", res.StatusCode, res.Body)
	}
}

func newServer(t *testing.T) (*core.App, *httptest.Server) {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Listen = "127.0.0.1:3777"
	cfg.PortMin = 20000
	cfg.PortMax = 65000
	cfg.StopGrace = 400 * time.Millisecond
	cfg.Proxy = false
	app, err := core.Open(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), []module.Module{helloMod{}, databases.New()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.Handler())
	t.Cleanup(func() {
		srv.Close()
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	return app, srv
}

type recorded struct {
	StatusCode int
	Body       []byte
}

func do(t *testing.T, method, url, token string, body any) recorded {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return recorded{StatusCode: res.StatusCode, Body: b}
}

func decode(t *testing.T, res recorded, dest any) {
	t.Helper()
	if err := json.Unmarshal(res.Body, dest); err != nil {
		t.Fatalf("json %s: %s", err, res.Body)
	}
}

func waitLogAPI(t *testing.T, base, token, id, text string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		res := do(t, http.MethodGet, base+"/api/projects/"+id+"/logs?limit=100", token, nil)
		if res.StatusCode == 200 && strings.Contains(string(res.Body), text) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	res := do(t, http.MethodGet, base+"/api/projects/"+id+"/logs?limit=100", token, nil)
	t.Fatalf("journal sans %s : %s", text, res.Body)
}

func trim(b []byte) []byte {
	if len(b) > 80 {
		return b[:80]
	}
	return b
}

func TestListDirectories(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()

	root := t.TempDir()
	sub := filepath.Join(root, "Sub")
	hidden := filepath.Join(root, ".hidden")
	file := filepath.Join(root, "file.txt")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(root), token, nil)
	if res.StatusCode != 200 {
		t.Fatalf("status %d %s", res.StatusCode, res.Body)
	}
	var got struct {
		Path    string                        `json:"path"`
		Parent  *string                       `json:"parent"`
		Entries []struct{ Name, Path string } `json:"entries"`
	}
	decode(t, res, &got)
	if got.Path != root {
		t.Fatalf("path=%q", got.Path)
	}
	if got.Parent == nil || *got.Parent != filepath.Dir(root) {
		t.Fatalf("parent=%v", got.Parent)
	}
	if len(got.Entries) != 2 {
		t.Fatalf("entries=%+v", got.Entries)
	}
	if got.Entries[0].Name != ".hidden" || got.Entries[1].Name != "Sub" {
		t.Fatalf("entries=%+v", got.Entries)
	}
	if got.Entries[1].Path != sub {
		t.Fatalf("entry path=%q", got.Entries[1].Path)
	}
}

func TestListDirectoriesErrors(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	root := t.TempDir()
	file := filepath.Join(root, "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(filepath.Join(root, "missing")), token, nil)
	if res.StatusCode != 404 {
		t.Fatalf("missing %d %s", res.StatusCode, res.Body)
	}

	res = do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(file), token, nil)
	if res.StatusCode != 400 {
		t.Fatalf("file %d %s", res.StatusCode, res.Body)
	}
}

func TestListDirectoriesRootHasNoParent(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	root := string(os.PathSeparator)

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(root), token, nil)
	if res.StatusCode != 200 {
		t.Fatalf("status %d %s", res.StatusCode, res.Body)
	}
	var got struct {
		Path   string  `json:"path"`
		Parent *string `json:"parent"`
	}
	decode(t, res, &got)
	if got.Path != root {
		t.Fatalf("path=%q", got.Path)
	}
	if got.Parent != nil {
		t.Fatalf("parent=%v", got.Parent)
	}
}

func TestListDirectoriesForbidden(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignore les permissions")
	}
	app, srv := newServer(t)
	token := app.Token()
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories?path="+url.QueryEscape(locked), token, nil)
	if res.StatusCode != 403 {
		t.Fatalf("status %d %s", res.StatusCode, res.Body)
	}
}

func TestListDirectoriesDefaultHome(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("home indisponible")
	}

	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories", token, nil)
	if res.StatusCode != 200 {
		t.Fatalf("status %d %s", res.StatusCode, res.Body)
	}
	var got struct {
		Path string `json:"path"`
	}
	decode(t, res, &got)
	if got.Path != filepath.Clean(home) {
		t.Fatalf("path=%q home=%q", got.Path, home)
	}
}

func TestListDirectoriesRequiresAuth(t *testing.T) {
	_, srv := newServer(t)
	res := do(t, http.MethodGet, srv.URL+"/api/fs/directories", "", nil)
	if res.StatusCode != 401 {
		t.Fatalf("status %d", res.StatusCode)
	}
}
