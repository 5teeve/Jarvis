package databases

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func uploadChunk(t *testing.T, mux *http.ServeMux, base, id string, chunk []byte) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, base+"/upload", bytes.NewReader(chunk))
	if id != "" {
		req.Header.Set("X-Jarvis-Upload-Session", id)
	}
	mux.ServeHTTP(rec, req)
	return rec
}

func TestImportRoutesUploadAndApply(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	m := New()
	if err := m.Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Mount(mux)

	engine := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, engine, "src"); err != nil {
		t.Fatal(err)
	}
	dump := Dump{Format: DumpFormat, Tables: []DumpTable{{
		Name: "items",
		Columns: []DumpColumn{
			{Name: "id", Type: "int", PrimaryKey: true},
			{Name: "label", Type: "text", Nullable: true},
		},
		Rows: [][]any{{int64(7), "importé"}},
	}}}
	encoded, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := createConnection(ctx, h, ConnectionInput{
		Name: "local", Engine: EngineSQLite, Path: engine.Path,
	})
	if err != nil {
		t.Fatal(err)
	}
	base := "/connections/" + conn.ID + "/databases/src/import"
	id := "session-import-1234"
	first := encoded[:len(encoded)/2]
	second := encoded[len(encoded)/2:]

	rec := uploadChunk(t, mux, base, id, first)
	if rec.Code != http.StatusOK {
		t.Fatalf("première tranche = %d : %s", rec.Code, rec.Body.String())
	}
	var status struct {
		Size int64 `json:"size"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status.Size != int64(len(first)) {
		t.Fatalf("taille après première tranche : %s (%v)", rec.Body.String(), err)
	}
	rec = uploadChunk(t, mux, base, id, second)
	if rec.Code != http.StatusOK {
		t.Fatalf("deuxième tranche = %d : %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status.Size != int64(len(encoded)) {
		t.Fatalf("taille après assemblage : %s (%v)", rec.Body.String(), err)
	}

	s, ok := findUploadSession(h, id)
	if !ok {
		t.Fatal("session d'import introuvable")
	}
	assembled, err := os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(assembled, encoded) {
		t.Fatal("dump assemblé différent de l'envoyé")
	}

	apply := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, base+"/"+id+"/apply",
		strings.NewReader(`{"mode":"create","targetName":"copy"}`))
	mux.ServeHTTP(apply, req)
	if apply.Code != http.StatusOK {
		t.Fatalf("apply = %d : %s", apply.Code, apply.Body.String())
	}
	rows := queryTestRows(t, engine, "copy", `SELECT id, label FROM items`)
	if len(rows) != 1 || rows[0][1] != "importé" {
		t.Fatalf("lignes importées : %#v", rows)
	}
	if _, ok := findUploadSession(h, id); ok {
		t.Fatal("session conservée après application")
	}
}

func TestImportUploadRejectsOversizedChunkAndBadSessionID(t *testing.T) {
	h := newFakeHost(t)
	m := New()
	if err := m.Start(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Mount(mux)
	conn, err := createConnection(context.Background(), h, ConnectionInput{
		Name: "local", Engine: EngineSQLite, Path: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	base := "/connections/" + conn.ID + "/databases/src/import"

	for _, id := range []string{"", "court", "idavec!caractères"} {
		rec := uploadChunk(t, mux, base, id, []byte("a"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("identifiant %q accepté : %d %s", id, rec.Code, rec.Body.String())
		}
	}
	rec := uploadChunk(t, mux, base, "session-import-1234", bytes.Repeat([]byte("x"), ChunkSize+1))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("tranche trop grosse = %d : %s", rec.Code, rec.Body.String())
	}
}

func TestUploadReplacesExpiredSession(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	m := New()
	if err := m.Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Mount(mux)
	conn, err := createConnection(ctx, h, ConnectionInput{
		Name: "local", Engine: EngineSQLite, Path: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	base := "/connections/" + conn.ID + "/databases/src/import"

	stale, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}
	expired := stale
	expired.Expires = time.Now().Add(-time.Minute)
	uploadSessions.Store(stale.ID, expired)
	other, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}
	expiredOther := other
	expiredOther.Expires = time.Now().Add(-time.Minute)
	uploadSessions.Store(other.ID, expiredOther)

	if rec := uploadChunk(t, mux, base, stale.ID, []byte("nouveau")); rec.Code != http.StatusOK {
		t.Fatalf("upload sur session expirée = %d : %s", rec.Code, rec.Body.String())
	}
	fresh, ok := findUploadSession(h, stale.ID)
	if !ok || fresh.Path == stale.Path || fresh.Size != int64(len("nouveau")) {
		t.Fatalf("session de remplacement inattendue : %+v, %v", fresh, ok)
	}
	if _, err := os.Stat(stale.Path); !os.IsNotExist(err) {
		t.Fatalf("ancien fichier conservé : %v", err)
	}
	if _, err := os.Stat(other.Path); !os.IsNotExist(err) {
		t.Fatalf("session expirée non nettoyée en début d'upload : %v", err)
	}
}

func TestImportApplyRejectsUnknownSessionAndBadDump(t *testing.T) {
	h := newFakeHost(t)
	m := New()
	if err := m.Start(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Mount(mux)
	conn, err := createConnection(context.Background(), h, ConnectionInput{
		Name: "local", Engine: EngineSQLite, Path: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	applyURL := "/connections/" + conn.ID + "/databases/src/import/inconnu-1234/apply"

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, applyURL, strings.NewReader(`{"mode":"create"}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("session inconnue = %d : %s", rec.Code, rec.Body.String())
	}

	s, err := newUploadSession(h)
	if err != nil {
		t.Fatal(err)
	}
	if err := appendChunk(h, &s, []byte(`{"format":"autre","tables":[]}`)); err != nil {
		t.Fatal(err)
	}
	uploadSessions.Store(s.ID, s)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost,
		"/connections/"+conn.ID+"/databases/src/import/"+s.ID+"/apply",
		strings.NewReader(`{"mode":"create","targetName":"copy"}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("dump invalide = %d : %s", rec.Code, rec.Body.String())
	}
}
