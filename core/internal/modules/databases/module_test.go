package databases

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"jarvis.local/core/internal/fail"

	_ "modernc.org/sqlite"
)

type fakeHost struct {
	dir string
	db  *sql.DB
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+dir+"/jarvis.db?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	h := &fakeHost{dir: dir, db: db}
	// The core owns this table; the fake only reproduces it as a fixture.
	if _, err := db.Exec(`CREATE TABLE projects (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE)`); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *fakeHost) DataDir() string      { return h.dir }
func (h *fakeHost) Logger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
func (h *fakeHost) DB() *sql.DB          { return h.db }

func addProject(t *testing.T, h *fakeHost, id string) {
	t.Helper()
	if _, err := h.DB().Exec(`INSERT INTO projects (id, name) VALUES (?, ?)`, id, "Projet "+id); err != nil {
		t.Fatal(err)
	}
}

func tableNames(t *testing.T, h *fakeHost, pattern string) []string {
	t.Helper()
	rows, err := h.DB().Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE ? ORDER BY name`, pattern)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if out == nil {
		out = []string{}
	}
	return out
}

func TestStartCreatesOnlyModuleTables(t *testing.T) {
	h := newFakeHost(t)
	m := New()
	if m.ID() != ID || ID != "databases" {
		t.Fatalf("identifiant inattendu : %q", m.ID())
	}
	if err := m.Start(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	want := []string{"databases_connections", "databases_project_connections"}
	if got := tableNames(t, h, `databases%`); !reflect.DeepEqual(got, want) {
		t.Fatalf("tables du module = %v, voulu %v", got, want)
	}
	if got := tableNames(t, h, "%"); len(got) != 3 {
		t.Fatalf("tables inattendues dans la base partagée : %v", got)
	}
	// Start is idempotent: a second run must not duplicate or destroy tables.
	if err := m.Start(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	if got := tableNames(t, h, `databases%`); !reflect.DeepEqual(got, want) {
		t.Fatalf("tables après second Start = %v, voulu %v", got, want)
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionCRUDHidesPassword(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	if err := New().Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	in := ConnectionInput{Name: "local", Engine: "postgres", Host: "127.0.0.1",
		Port: 5432, User: "jarvis", Password: "secret", Database: "app"}
	c, err := createConnection(ctx, h, in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(c.ID, "conn_") || !c.HasPassword || c.Engine != EnginePostgres || c.Port != 5432 {
		t.Fatalf("connexion créée inattendue : %+v", c)
	}
	if c.CreatedAt == "" || c.UpdatedAt == "" {
		t.Fatalf("horodatages absents : %+v", c)
	}
	body, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "secret") || strings.Contains(string(body), "password") {
		t.Fatalf("mot de passe exposé dans le JSON : %s", body)
	}
	if !strings.Contains(string(body), `"hasPassword":true`) {
		t.Fatalf("hasPassword absent du JSON : %s", body)
	}

	got, err := getConnection(ctx, h, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HasPassword || got.Password != "secret" || got.Name != "local" {
		t.Fatalf("lecture inattendue : %+v", got)
	}

	change := in
	change.Name = "local modifié"
	change.Password = "" // blank means: keep the stored secret
	updated, err := updateConnection(ctx, h, c.ID, change)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != change.Name || !updated.HasPassword {
		t.Fatalf("mise à jour inattendue : %+v", updated)
	}
	got, err = getConnection(ctx, h, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HasPassword || got.Password != "secret" {
		t.Fatal("le mot de passe a été effacé par une mise à jour sans mot de passe")
	}
	var stored string
	if err := h.DB().QueryRowContext(ctx, `SELECT password FROM databases_connections WHERE id = ?`, c.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "secret" {
		t.Fatalf("mot de passe stocké modifié : %q", stored)
	}
	if _, err := updateConnection(ctx, h, c.ID, ConnectionInput{Password: "nouveau secret"}); err != nil {
		t.Fatal(err)
	}
	got, err = getConnection(ctx, h, c.ID)
	if err != nil || !got.HasPassword || got.Password != "nouveau secret" {
		t.Fatalf("remplacement du mot de passe impossible : %+v, %v", got, err)
	}

	if _, err := getConnection(ctx, h, "inconnu"); err == nil {
		t.Fatal("getConnection devrait refuser un identifiant inconnu")
	} else if fe, ok := fail.As(err); !ok || fe.Status != http.StatusNotFound {
		t.Fatalf("erreur inattendue pour un identifiant inconnu : %v", err)
	}
	dup := in
	dup.Name = change.Name
	if _, err := createConnection(ctx, h, dup); err == nil {
		t.Fatal("deux connexions ne peuvent pas porter le même nom")
	} else if fe, ok := fail.As(err); !ok || fe.Status != http.StatusConflict {
		t.Fatalf("erreur inattendue pour un nom dupliqué : %v", err)
	}
	if _, err := createConnection(ctx, h, ConnectionInput{Name: "mauvais", Engine: "oracle"}); err == nil {
		t.Fatal("un moteur inconnu doit être refusé")
	} else if fe, ok := fail.As(err); !ok || fe.Status != http.StatusBadRequest {
		t.Fatalf("erreur inattendue pour un moteur invalide : %v", err)
	}
	if all, err := listConnections(ctx, h, ""); err != nil || len(all) != 1 || !all[0].HasPassword {
		t.Fatalf("liste inattendue : %v, %v", all, err)
	}
}

func TestDeleteConnectionRemovesLinks(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	if err := New().Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	addProject(t, h, "p1")
	base := ConnectionInput{Name: "première", Engine: EngineSQLite, Path: t.TempDir()}
	first, err := createConnection(ctx, h, base)
	if err != nil {
		t.Fatal(err)
	}
	secondIn := base
	secondIn.Name = "deuxième"
	second, err := createConnection(ctx, h, secondIn)
	if err != nil {
		t.Fatal(err)
	}
	if err := linkProject(ctx, h, first.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	if err := linkProject(ctx, h, second.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	if all, err := listConnections(ctx, h, "p1"); err != nil || len(all) != 2 {
		t.Fatalf("liaisons manquantes avant suppression : %v, %v", all, err)
	}
	if err := deleteConnection(ctx, h, first.ID); err != nil {
		t.Fatal(err)
	}
	all, err := listConnections(ctx, h, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].ID != second.ID {
		t.Fatalf("connexion supprimée toujours liée : %v", all)
	}
	var links int
	if err := h.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM databases_project_connections WHERE connection_id = ?`, first.ID).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if links != 0 {
		t.Fatalf("%d liaisons orphelines après suppression", links)
	}
	if err := unlinkProject(ctx, h, second.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	if all, err := listConnections(ctx, h, "p1"); err != nil || len(all) != 0 {
		t.Fatalf("déliaison ineffective : %v, %v", all, err)
	}
	if err := deleteConnection(ctx, h, "inconnu"); err == nil {
		t.Fatal("deleteConnection devrait refuser un identifiant inconnu")
	} else if fe, ok := fail.As(err); !ok || fe.Status != http.StatusNotFound {
		t.Fatalf("erreur inattendue : %v", err)
	}
}

func TestRecreateTablesAfterRestore(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	m := New()
	if err := m.Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	addProject(t, h, "p1")
	c, err := createConnection(ctx, h, ConnectionInput{Name: "avant restauration", Engine: EngineSQLite, Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := linkProject(ctx, h, c.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	// An older snapshot may predate the module tables: only one of them exists.
	if _, err := h.DB().ExecContext(ctx, `DROP TABLE databases_connections`); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	want := []string{"databases_connections", "databases_project_connections"}
	if got := tableNames(t, h, `databases%`); !reflect.DeepEqual(got, want) {
		t.Fatalf("tables non recréées : %v, voulu %v", got, want)
	}
	var links int
	if err := h.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM databases_project_connections WHERE connection_id = ?`, c.ID).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if links != 1 {
		t.Fatalf("liaisons restaurées altérées : %d", links)
	}
	c2, err := createConnection(ctx, h, ConnectionInput{Name: "après restauration", Engine: EngineSQLite, Path: t.TempDir()})
	if err != nil || c2.ID == "" {
		t.Fatalf("création impossible après recréation : %v, %v", c2, err)
	}
}

func TestOrphanLinksAreFiltered(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	if err := New().Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	c, err := createConnection(ctx, h, ConnectionInput{Name: "liée", Engine: EngineSQLite, Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.DB().ExecContext(ctx,
		`INSERT INTO databases_project_connections (project_id, connection_id) VALUES (?, ?)`,
		"projet-inexistant", c.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := listConnections(ctx, h, "projet-inexistant"); err != nil || len(got) != 0 {
		t.Fatalf("liaison orpheline non filtrée : %v, %v", got, err)
	}
	if got, err := listConnections(ctx, h, ""); err != nil || len(got) != 1 {
		t.Fatalf("liste globale inattendue : %v, %v", got, err)
	}
	addProject(t, h, "p1")
	if err := linkProject(ctx, h, c.ID, "p1"); err != nil {
		t.Fatal(err)
	}
	if got, err := listConnections(ctx, h, "p1"); err != nil || len(got) != 1 || got[0].ID != c.ID {
		t.Fatalf("liaison valide manquante : %v, %v", got, err)
	}
	if err := linkProject(ctx, h, c.ID, "autre-projet-inexistant"); err == nil {
		t.Fatal("linkProject devrait refuser un projet inexistant")
	} else if fe, ok := fail.As(err); !ok || fe.Status != http.StatusNotFound {
		t.Fatalf("erreur inattendue : %v", err)
	}
}

func TestConnectionRoutes(t *testing.T) {
	h := newFakeHost(t)
	m := New()
	if err := m.Start(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	addProject(t, h, "p1")
	mux := http.NewServeMux()
	m.Mount(mux)

	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	rec := call(http.MethodPost, "/connections",
		`{"name":"serveur","engine":"mysql","host":"db.local","port":3306,"user":"jarvis","password":"secret","database":"app"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /connections = %d : %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "password") {
		t.Fatalf("mot de passe exposé par la route : %s", rec.Body.String())
	}
	var created Connection
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.HasPassword || created.ID == "" {
		t.Fatalf("réponse de création inattendue : %+v", created)
	}

	rec = call(http.MethodGet, "/connections", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /connections = %d", rec.Code)
	}
	var listed []Connection
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed) != 1 {
		t.Fatalf("liste inattendue : %s, %v", rec.Body.String(), err)
	}

	rec = call(http.MethodGet, "/connections/"+created.ID, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hasPassword":true`) {
		t.Fatalf("GET /connections/{id} = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPatch, "/connections/"+created.ID, `{"name":"serveur modifié","engine":"mysql"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "serveur modifié") {
		t.Fatalf("PATCH = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/connections/"+created.ID+"/projects/p1", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST liaison = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/connections?projectId=p1", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), created.ID) {
		t.Fatalf("liste filtrée = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodDelete, "/connections/"+created.ID+"/projects/p1", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE liaison = %d", rec.Code)
	}
	rec = call(http.MethodDelete, "/connections/"+created.ID, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE connexion = %d", rec.Code)
	}
	rec = call(http.MethodGet, "/connections/"+created.ID, "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Connexion introuvable.") {
		t.Fatalf("GET après suppression = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/connections", `{`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("JSON invalide accepté : %d", rec.Code)
	}
}

func TestWriteErrAndDecode(t *testing.T) {
	rec := httptest.NewRecorder()
	writeErr(rec, fail.New(http.StatusConflict, "conflict", "Nom déjà utilisé."))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Nom déjà utilisé.") {
		t.Fatalf("writeErr connu = %d : %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	writeErr(rec, fail.Wrap(http.StatusInternalServerError, "internal", "Erreur interne.", io.EOF))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "EOF") {
		t.Fatalf("writeErr doit masquer la cause : %s", rec.Body.String())
	}

	var in ConnectionInput
	if err := decode(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"ok"}`)), &in); err != nil || in.Name != "ok" {
		t.Fatalf("decode valide = %+v, %v", in, err)
	}
	err := decode(httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{`)), &in)
	if fe, ok := fail.As(err); !ok || fe.Status != http.StatusBadRequest {
		t.Fatalf("decode invalide = %v", err)
	}
}
