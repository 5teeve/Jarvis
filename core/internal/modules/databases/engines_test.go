package databases

import (
	"context"
	"database/sql/driver"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubConnector stands in for a real driver.Connector when a test only needs
// to observe how openEngineDB builds its target. Opening is never attempted.
type stubConnector struct{}

func (stubConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("connecteur factice non ouvert")
}

func (stubConnector) Driver() driver.Driver { return stubDriver{} }

type stubDriver struct{}

func (stubDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connecteur factice non ouvert")
}

func TestValidateAndSystemDatabases(t *testing.T) {
	for _, bad := range []string{"", "../x", "a/b", "a b", "x;DROP", "-app", "app`name", `app"name`} {
		if err := validateDatabaseName(bad); err == nil {
			t.Fatalf("nom accepté : %q", bad)
		}
	}
	if err := validateDatabaseName("app_123"); err != nil {
		t.Fatal(err)
	}
	for _, engine := range []Engine{EngineMySQL, EnginePostgres} {
		for _, sys := range []string{"mysql", "information_schema", "performance_schema",
			"sys", "postgres", "template0", "template1"} {
			if !systemDatabase(engine, sys) {
				t.Fatalf("base système non reconnue : %s", sys)
			}
			if !systemDatabase(engine, strings.ToUpper(sys)) {
				t.Fatalf("base système non reconnue en majuscules : %s", sys)
			}
		}
		if systemDatabase(engine, "app") {
			t.Fatalf("%s ne doit pas marquer app comme système", engine)
		}
	}
	if systemDatabase(EngineSQLite, "app") {
		t.Fatal("SQLite ne doit pas marquer app comme système")
	}
}

func TestSQLiteDatabaseLifecycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	c := Connection{Engine: EngineSQLite, Path: dir}

	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "app.db")
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("fichier de base absent : %v", err)
	}
	infos, err := listDatabases(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Name != "app" || infos[0].Tables != 0 {
		t.Fatalf("liste initiale inattendue : %+v", infos)
	}

	db, err := openEngineDB(ctx, c, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	infos, err = listDatabases(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Name != "app" || infos[0].Tables != 1 {
		t.Fatalf("comptage des tables inattendu : %+v", infos)
	}

	// createDatabase refuses to reuse an existing logical database.
	if err := createDatabase(ctx, c, "app"); err == nil {
		t.Fatal("base existante recréée")
	}

	if err := dropDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("fichier non supprimé : %v", err)
	}
	infos, err = listDatabases(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 0 {
		t.Fatalf("liste après suppression inattendue : %+v", infos)
	}

	// The module never creates the parent directory of a SQLite path.
	c.Path = filepath.Join(dir, "absent")
	if err := createDatabase(ctx, c, "app"); err == nil {
		t.Fatal("dossier parent créé")
	}
	if _, err := os.Stat(c.Path); !os.IsNotExist(err) {
		t.Fatalf("le dossier parent a été créé : %v", err)
	}
}

func TestConnectorSelection(t *testing.T) {
	original := makeConnector
	t.Cleanup(func() { makeConnector = original })

	type call struct {
		engine   Engine
		database string
		admin    bool
	}
	var calls []call
	record := func(c Connection, database string, admin bool) (driver.Connector, error) {
		calls = append(calls, call{engine: c.Engine, database: database, admin: admin})
		return stubConnector{}, nil
	}
	makeConnector = record

	ctx := context.Background()
	mysql := Connection{Engine: EngineMySQL, Host: "127.0.0.1", Port: 3306}
	db, err := openEngineDB(ctx, mysql, "app", true)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	db, err = openEngineDB(ctx, mysql, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if len(calls) != 2 {
		t.Fatalf("appels makeConnector = %d, voulu 2", len(calls))
	}
	if calls[0].database != "" || !calls[0].admin {
		t.Fatalf("cible d'administration MySQL inattendue : %+v", calls[0])
	}
	if calls[1].database != "app" || calls[1].admin {
		t.Fatalf("cible de données MySQL inattendue : %+v", calls[1])
	}

	calls = nil
	pg := Connection{Engine: EnginePostgres, Host: "127.0.0.1", Port: 5432}
	db, err = openEngineDB(ctx, pg, "app", true)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	db, err = openEngineDB(ctx, pg, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if len(calls) != 2 {
		t.Fatalf("appels makeConnector = %d, voulu 2", len(calls))
	}
	if calls[0].database != "postgres" || !calls[0].admin {
		t.Fatalf("cible d'administration PostgreSQL inattendue : %+v", calls[0])
	}
	if calls[1].database != "app" || calls[1].admin {
		t.Fatalf("cible de données PostgreSQL inattendue : %+v", calls[1])
	}

	// SQLite goes through the real connector: the DSN must point at app.db.
	calls = nil
	makeConnector = func(c Connection, database string, admin bool) (driver.Connector, error) {
		calls = append(calls, call{engine: c.Engine, database: database, admin: admin})
		return newConnector(c, database, admin)
	}
	dir := t.TempDir()
	sqliteConn := Connection{Engine: EngineSQLite, Path: dir}
	db, err = openEngineDB(ctx, sqliteConn, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].database != "app" || calls[0].admin {
		t.Fatalf("cible SQLite inattendue : %+v", calls)
	}
	if _, err := os.Stat(filepath.Join(dir, "app.db")); err != nil {
		t.Fatalf("le DSN SQLite ne pointe pas vers app.db : %v", err)
	}
	if _, err := newConnector(Connection{Engine: EngineSQLite, Path: dir}, "", false); err == nil {
		t.Fatal("une base SQLite vide doit être refusée")
	}
	if _, err := newConnector(Connection{Engine: EngineSQLite, Path: dir}, "../x", false); err == nil {
		t.Fatal("un nom SQLite invalide doit être refusé par newConnector")
	}
}

func TestPingUsesAdminTarget(t *testing.T) {
	original := makeConnector
	t.Cleanup(func() { makeConnector = original })

	type call struct {
		database string
		admin    bool
	}
	var calls []call
	makeConnector = func(c Connection, database string, admin bool) (driver.Connector, error) {
		calls = append(calls, call{database: database, admin: admin})
		return stubConnector{}, nil
	}

	ctx := context.Background()
	// A default database is set on purpose: the test endpoint must still
	// probe the administration target, not the data target.
	mysql := Connection{Engine: EngineMySQL, Host: "127.0.0.1", Port: 3306, Database: "app"}
	_ = pingConnection(ctx, mysql)
	pg := Connection{Engine: EnginePostgres, Host: "127.0.0.1", Port: 5432, Database: "app"}
	_ = pingConnection(ctx, pg)

	if len(calls) != 2 {
		t.Fatalf("appels makeConnector = %d, voulu 2", len(calls))
	}
	if calls[0].database != "" || !calls[0].admin {
		t.Fatalf("cible d'administration MySQL inattendue : %+v", calls[0])
	}
	if calls[1].database != "postgres" || !calls[1].admin {
		t.Fatalf("cible d'administration PostgreSQL inattendue : %+v", calls[1])
	}
}

func TestDropSystemDatabaseRejected(t *testing.T) {
	original := makeConnector
	t.Cleanup(func() { makeConnector = original })
	makeConnector = func(Connection, string, bool) (driver.Connector, error) {
		t.Fatal("connecteur ouvert pour une base système")
		return nil, nil
	}

	ctx := context.Background()
	pg := Connection{Engine: EnginePostgres, Host: "127.0.0.1", Port: 5432}
	if err := dropDatabase(ctx, pg, "postgres"); err == nil {
		t.Fatal("refus attendu")
	}
	if err := createDatabase(ctx, pg, "template0"); err == nil {
		t.Fatal("refus attendu à la création")
	}
	mysql := Connection{Engine: EngineMySQL, Host: "127.0.0.1", Port: 3306}
	if err := dropDatabase(ctx, mysql, "mysql"); err == nil {
		t.Fatal("refus attendu pour MySQL")
	}
}

func TestQuoteIdent(t *testing.T) {
	for _, engine := range []Engine{EngineSQLite, EnginePostgres} {
		got, err := quoteIdent(engine, "app_123")
		if err != nil {
			t.Fatal(err)
		}
		if got != `"app_123"` {
			t.Fatalf("%s quoteIdent = %q", engine, got)
		}
	}
	got, err := quoteIdent(EngineMySQL, "app_123")
	if err != nil {
		t.Fatal(err)
	}
	if got != "`app_123`" {
		t.Fatalf("MySQL quoteIdent = %q", got)
	}
	for _, bad := range []string{"", "a b", "a;b", "../x"} {
		if _, err := quoteIdent(EnginePostgres, bad); err == nil {
			t.Fatalf("identifiant invalide accepté : %q", bad)
		}
	}
}

func TestPingSQLiteRequiresDirectory(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := pingConnection(ctx, Connection{Engine: EngineSQLite, Path: dir}); err != nil {
		t.Fatal(err)
	}
	missing := Connection{Engine: EngineSQLite, Path: filepath.Join(dir, "absent")}
	if err := pingConnection(ctx, missing); err == nil {
		t.Fatal("un dossier SQLite absent doit être refusé")
	}
}

func TestDatabaseRoutes(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	m := New()
	if err := m.Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Mount(mux)

	dir := t.TempDir()
	c, err := createConnection(ctx, h, ConnectionInput{Name: "local", Engine: EngineSQLite, Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	rec := call(http.MethodPost, "/connections/"+c.ID+"/test", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("POST test = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/connections/"+c.ID+"/databases", `{"name":"app"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("POST databases = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/connections/"+c.ID+"/databases", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"app"`) ||
		!strings.Contains(rec.Body.String(), `"databases"`) {
		t.Fatalf("GET databases = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodPost, "/connections/"+c.ID+"/databases", `{"name":"../x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("nom invalide accepté = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodDelete, "/connections/"+c.ID+"/databases/app", `{"confirmName":"autre"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("confirmation erronée acceptée = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodDelete, "/connections/inconnu/databases/app", `{"confirmName":"autre"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("connexion inconnue avant confirmation = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodDelete, "/connections/"+c.ID+"/databases/app", `{"confirmName":"app"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("DELETE databases = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/connections/"+c.ID+"/databases", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"databases":[]`) {
		t.Fatalf("GET après suppression = %d : %s", rec.Code, rec.Body.String())
	}
	rec = call(http.MethodGet, "/connections/inconnu/databases", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("connexion inconnue = %d : %s", rec.Code, rec.Body.String())
	}
}
