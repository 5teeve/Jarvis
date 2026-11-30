package databases

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func execTestSQL(t *testing.T, c Connection, database, query string, args ...any) {
	t.Helper()
	db, err := openEngineDB(context.Background(), c, database, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func queryTestRows(t *testing.T, c Connection, database, query string, args ...any) [][]any {
	t.Helper()
	db, err := openEngineDB(context.Background(), c, database, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	out := [][]any{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out = append(out, vals)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDumpConstants(t *testing.T) {
	if DumpFormat != "jarvis-db-dump-v1" {
		t.Fatalf("DumpFormat = %q", DumpFormat)
	}
	if MaxDumpBytes != 100<<20 {
		t.Fatalf("MaxDumpBytes = %d", MaxDumpBytes)
	}
	if MaxRowsPerBatch != 10000 {
		t.Fatalf("MaxRowsPerBatch = %d", MaxRowsPerBatch)
	}
}

func TestExportImportRoundTripSQLite(t *testing.T) {
	ctx := context.Background()
	c1 := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, c1, "app"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, c1, "app", `CREATE TABLE users (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		note REAL,
		avatar BLOB,
		active BOOLEAN,
		created_at TIMESTAMP
	)`)
	avatar := []byte{0x00, 0x01, 0xfe, 0xff}
	execTestSQL(t, c1, "app",
		`INSERT INTO users (id, name, note, avatar, active, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		1, "Alice", 1.5, avatar, true, "2026-01-02T03:04:05Z")
	execTestSQL(t, c1, "app",
		`INSERT INTO users (id, name, note, avatar, active, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		2, "Bob", nil, nil, false, "2026-02-03T04:05:06Z")

	d, err := exportDump(ctx, c1, "app")
	if err != nil {
		t.Fatal(err)
	}
	if d.Format != DumpFormat {
		t.Fatalf("format = %q", d.Format)
	}
	if d.Source.Engine != EngineSQLite || d.Source.Database != "app" || d.Source.ExportedAt == "" {
		t.Fatalf("source inattendue : %+v", d.Source)
	}
	if len(d.Tables) != 1 || d.Tables[0].Name != "users" {
		t.Fatalf("tables inattendues : %+v", d.Tables)
	}
	if len(d.Tables[0].Columns) != 6 {
		t.Fatalf("colonnes inattendues : %+v", d.Tables[0].Columns)
	}
	wantColumns := []DumpColumn{
		{Name: "id", Type: "int", PrimaryKey: true},
		{Name: "name", Type: "text"},
		{Name: "note", Type: "real", Nullable: true},
		{Name: "avatar", Type: "blob", Nullable: true},
		{Name: "active", Type: "bool", Nullable: true},
		{Name: "created_at", Type: "timestamp", Nullable: true},
	}
	if !reflect.DeepEqual(d.Tables[0].Columns, wantColumns) {
		t.Fatalf("colonnes = %+v, voulu %+v", d.Tables[0].Columns, wantColumns)
	}
	if len(d.Tables[0].Rows) != 2 {
		t.Fatalf("lignes = %d", len(d.Tables[0].Rows))
	}
	gotBlob, ok := d.Tables[0].Rows[0][3].([]byte)
	if !ok || !bytes.Equal(gotBlob, avatar) {
		t.Fatalf("blob exporté = %#v", d.Tables[0].Rows[0][3])
	}
	if d.Tables[0].Rows[0][4] != true {
		t.Fatalf("booléen exporté = %#v", d.Tables[0].Rows[0][4])
	}

	// The wire format must carry the blob as base64, and a JSON round trip
	// must be importable (that is what the upload route hands to applyDump).
	encoded, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), base64.StdEncoding.EncodeToString(avatar)) {
		t.Fatalf("blob non encodé en base64 : %s", encoded)
	}
	var wire Dump
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}

	c2 := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := applyDump(ctx, c2, wire, "copy", "create", ""); err != nil {
		t.Fatal(err)
	}
	d2, err := exportDump(ctx, c2, "copy")
	if err != nil {
		t.Fatal(err)
	}
	if len(d2.Tables) != 1 {
		t.Fatalf("tables réexportées = %+v", d2.Tables)
	}
	if !reflect.DeepEqual(d.Tables[0].Columns, d2.Tables[0].Columns) {
		t.Fatalf("colonnes après import = %+v, voulu %+v", d2.Tables[0].Columns, d.Tables[0].Columns)
	}
	if !reflect.DeepEqual(d.Tables[0].Rows, d2.Tables[0].Rows) {
		t.Fatalf("lignes après import = %#v, voulu %#v", d2.Tables[0].Rows, d.Tables[0].Rows)
	}
}

func TestExportSkipsSQLiteInternalTables(t *testing.T) {
	ctx := context.Background()
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	// AUTOINCREMENT creates the internal sqlite_sequence table.
	execTestSQL(t, c, "app", `CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, label TEXT)`)
	execTestSQL(t, c, "app", `INSERT INTO items (label) VALUES ('a')`)

	d, err := exportDump(ctx, c, "app")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Tables) != 1 || d.Tables[0].Name != "items" {
		t.Fatalf("tables exportées = %+v", d.Tables)
	}
}

func TestExportMissingDatabaseDoesNotCreateIt(t *testing.T) {
	ctx := context.Background()
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if _, err := exportDump(ctx, c, "absent"); err == nil {
		t.Fatal("export d'une base absente accepté")
	}
	if _, err := os.Stat(filepath.Join(c.Path, "absent.db")); !os.IsNotExist(err) {
		t.Fatalf("l'export a créé la base : %v", err)
	}
}

func TestImportCreateRefusesExistingTarget(t *testing.T) {
	ctx := context.Background()
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, c, "app", `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)`)
	execTestSQL(t, c, "app", `INSERT INTO users (id, name) VALUES (1, 'original')`)

	d := Dump{Format: DumpFormat, Tables: []DumpTable{{
		Name: "users",
		Columns: []DumpColumn{
			{Name: "id", Type: "int", PrimaryKey: true},
			{Name: "name", Type: "text", Nullable: true},
		},
		Rows: [][]any{{int64(2), "imported"}},
	}}}
	if err := applyDump(ctx, c, d, "app", "create", ""); err == nil {
		t.Fatal("création sur une base existante acceptée")
	}
	rows := queryTestRows(t, c, "app", `SELECT id, name FROM users`)
	if len(rows) != 1 || rows[0][1] != "original" {
		t.Fatalf("données existantes modifiées : %#v", rows)
	}
}

func TestImportOverwriteRequiresConfirmName(t *testing.T) {
	ctx := context.Background()
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, c, "app", `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)`)
	execTestSQL(t, c, "app", `INSERT INTO users (id, name) VALUES (1, 'original')`)

	d := Dump{Format: DumpFormat, Tables: []DumpTable{{
		Name: "users",
		Columns: []DumpColumn{
			{Name: "id", Type: "int", PrimaryKey: true},
			{Name: "name", Type: "text", Nullable: true},
		},
		Rows: [][]any{{int64(2), "imported"}, {int64(3), "second"}},
	}}}

	for _, confirm := range []string{"", "autre"} {
		if err := applyDump(ctx, c, d, "app", "overwrite", confirm); err == nil {
			t.Fatalf("écrasement accepté avec confirmName=%q", confirm)
		}
		rows := queryTestRows(t, c, "app", `SELECT id, name FROM users`)
		if len(rows) != 1 || rows[0][1] != "original" {
			t.Fatalf("données modifiées après refus (%q) : %#v", confirm, rows)
		}
	}

	if err := applyDump(ctx, c, d, "app", "overwrite", "app"); err != nil {
		t.Fatal(err)
	}
	rows := queryTestRows(t, c, "app", `SELECT id, name FROM users ORDER BY id`)
	if len(rows) != 2 || rows[0][1] != "imported" || rows[1][1] != "second" {
		t.Fatalf("données après écrasement : %#v", rows)
	}
}

func TestImportOverwriteRefusesInvalidValueBeforeDropping(t *testing.T) {
	ctx := context.Background()
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, c, "app", `CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)`)
	execTestSQL(t, c, "app", `INSERT INTO users (id, name) VALUES (1, 'original')`)

	// The row is structurally valid but its blob is not base64. Overwrite
	// confirmation is correct, yet the target must not be dropped.
	d := Dump{Format: DumpFormat, Tables: []DumpTable{{
		Name: "users",
		Columns: []DumpColumn{
			{Name: "id", Type: "int", PrimaryKey: true},
			{Name: "data", Type: "blob", Nullable: true},
		},
		Rows: [][]any{{int64(2), "%%%pas-du-base64%%%"}},
	}}}
	if err := applyDump(ctx, c, d, "app", "overwrite", "app"); err == nil {
		t.Fatal("valeur invalide acceptée en écrasement")
	}
	rows := queryTestRows(t, c, "app", `SELECT id, name FROM users`)
	if len(rows) != 1 || rows[0][1] != "original" {
		t.Fatalf("données perdues malgré le refus : %#v", rows)
	}
}

func TestApplyRefusesOversizedDump(t *testing.T) {
	ctx := context.Background()
	// A batch never carries more than MaxRowsPerBatch values in memory: a
	// table wider than the cap is refused before the target is touched.
	cols := make([]DumpColumn, MaxRowsPerBatch+1)
	for i := range cols {
		cols[i] = DumpColumn{Name: fmt.Sprintf("c%d", i), Type: "text", Nullable: true}
	}
	d := Dump{Format: DumpFormat, Tables: []DumpTable{{
		Name:    "t",
		Columns: cols,
		Rows:    [][]any{make([]any, MaxRowsPerBatch+1)},
	}}}
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := applyDump(ctx, c, d, "t", "create", ""); err == nil {
		t.Fatal("lot trop gros accepté")
	}
	if _, err := os.Stat(filepath.Join(c.Path, "t.db")); !os.IsNotExist(err) {
		t.Fatalf("base créée malgré le refus : %v", err)
	}

	d.Format = "autre"
	if err := applyDump(ctx, c, d, "t", "create", ""); err == nil {
		t.Fatal("format inconnu accepté")
	}
}

func TestApplyRejectsInvalidRequestsBeforeOpening(t *testing.T) {
	original := makeConnector
	t.Cleanup(func() { makeConnector = original })
	makeConnector = func(Connection, string, bool) (driver.Connector, error) {
		t.Fatal("connecteur ouvert pour une requête invalide")
		return nil, nil
	}

	ctx := context.Background()
	pg := Connection{Engine: EnginePostgres, Host: "127.0.0.1", Port: 5432}
	good := Dump{Format: DumpFormat}

	if err := applyDump(ctx, pg, good, "postgres", "create", ""); err == nil {
		t.Fatal("base système acceptée")
	}
	if err := applyDump(ctx, pg, good, "app", "bogus", ""); err == nil {
		t.Fatal("mode inconnu accepté")
	}
	if err := applyDump(ctx, pg, good, "../x", "create", ""); err == nil {
		t.Fatal("nom de base invalide accepté")
	}
	bad := Dump{Format: "autre"}
	if err := applyDump(ctx, pg, bad, "app", "create", ""); err == nil {
		t.Fatal("format inconnu accepté")
	}
}

func TestLogicalTypeDDL(t *testing.T) {
	cases := map[Engine]map[string]string{
		EngineSQLite: {
			"int": "INTEGER", "bigint": "BIGINT", "real": "REAL", "text": "TEXT",
			"blob": "BLOB", "bool": "BOOLEAN", "timestamp": "TIMESTAMP",
		},
		EngineMySQL: {
			"int": "INT", "bigint": "BIGINT", "real": "DOUBLE", "text": "TEXT",
			"blob": "BLOB", "bool": "BOOLEAN", "timestamp": "DATETIME",
		},
		EnginePostgres: {
			"int": "INTEGER", "bigint": "BIGINT", "real": "DOUBLE PRECISION", "text": "TEXT",
			"blob": "BYTEA", "bool": "BOOLEAN", "timestamp": "TIMESTAMP",
		},
	}
	for engine, types := range cases {
		for logical, fragment := range types {
			got := columnDDL(engine, DumpColumn{Name: "col", Type: logical, Nullable: true})
			if !strings.Contains(got, " "+fragment) {
				t.Fatalf("%s/%s : columnDDL = %q, fragment %q absent", engine, logical, got, fragment)
			}
		}
	}

	got := columnDDL(EngineSQLite, DumpColumn{Name: "id", Type: "int", PrimaryKey: true})
	if !strings.Contains(got, "NOT NULL") || !strings.Contains(got, "PRIMARY KEY") {
		t.Fatalf("contraintes absentes : %q", got)
	}
	if columnDDL(EngineSQLite, DumpColumn{Name: "x", Type: "inconnu"}) != "" {
		t.Fatal("type inconnu accepté par columnDDL")
	}
}

func TestLogicalTypeMapping(t *testing.T) {
	sqlite := map[string]string{
		"INTEGER": "int", "BIGINT": "bigint", "REAL": "real", "TEXT": "text",
		"BLOB": "blob", "BOOLEAN": "bool", "TIMESTAMP": "timestamp",
		"VARCHAR(20)": "text", "DOUBLE": "real",
	}
	for declared, want := range sqlite {
		if got := sqliteLogicalType(declared); got != want {
			t.Fatalf("sqliteLogicalType(%q) = %q, voulu %q", declared, got, want)
		}
	}
	mysql := map[[2]string]string{
		{"int", "int(11)"}: "int", {"bigint", "bigint(20)"}: "bigint",
		{"double", "double"}: "real", {"varchar", "varchar(20)"}: "text",
		{"blob", "blob"}: "blob", {"tinyint", "tinyint(1)"}: "bool",
		{"tinyint", "tinyint(4)"}: "int", {"datetime", "datetime"}: "timestamp",
	}
	for in, want := range mysql {
		if got := mysqlLogicalType(in[0], in[1]); got != want {
			t.Fatalf("mysqlLogicalType(%q, %q) = %q, voulu %q", in[0], in[1], got, want)
		}
	}
	postgres := map[string]string{
		"integer": "int", "bigint": "bigint", "double precision": "real",
		"text": "text", "bytea": "blob", "boolean": "bool",
		"timestamp without time zone": "timestamp", "uuid": "text",
	}
	for in, want := range postgres {
		if got := postgresLogicalType(in); got != want {
			t.Fatalf("postgresLogicalType(%q) = %q, voulu %q", in, got, want)
		}
	}
}

func TestExportRoute(t *testing.T) {
	ctx := context.Background()
	h := newFakeHost(t)
	m := New()
	if err := m.Start(ctx, h); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	m.Mount(mux)

	c, err := createConnection(ctx, h, ConnectionInput{Name: "local", Engine: EngineSQLite, Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, c, "app", `CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT)`)
	execTestSQL(t, c, "app", `INSERT INTO items (id, label) VALUES (1, 'a')`)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/connections/"+c.ID+"/databases/app/export", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET export = %d : %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="app.json"` {
		t.Fatalf("Content-Disposition = %q", got)
	}
	var d Dump
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("corps JSON invalide : %v", err)
	}
	if d.Format != DumpFormat || len(d.Tables) != 1 || d.Tables[0].Name != "items" {
		t.Fatalf("dump renvoyé inattendu : %+v", d)
	}

	entries, err := os.ReadDir(h.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "databases-export-") {
			t.Fatalf("fichier temporaire d'export laissé : %s", entry.Name())
		}
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/connections/inconnu/databases/app/export", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("connexion inconnue = %d : %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/connections/"+c.ID+"/databases/absent/export", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("base inconnue = %d : %s", rec.Code, rec.Body.String())
	}
}

func TestBigintRoundTripThroughJSON(t *testing.T) {
	ctx := context.Background()
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, c, "app", `CREATE TABLE nums (id INTEGER PRIMARY KEY, n BIGINT NOT NULL)`)
	const big = int64(9007199254740993)
	const max = int64(9223372036854775807)
	execTestSQL(t, c, "app", `INSERT INTO nums(id,n) VALUES(1,?),(2,?)`, big, max)

	dump, err := exportDump(ctx, c, "app")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dump.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	decoded, err := readDumpFile(path)
	if err != nil {
		t.Fatalf("readDumpFile: %v", err)
	}

	target := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := applyDump(ctx, target, decoded, "copy", "create", ""); err != nil {
		t.Fatalf("applyDump: %v", err)
	}
	got, err := exportDump(ctx, target, "copy")
	if err != nil {
		t.Fatal(err)
	}
	rows := got.Tables[0].Rows
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0][1].(int64) != big || rows[1][1].(int64) != max {
		t.Fatalf("bigint corrompu: %#v", rows)
	}
}

func TestApplyOverwriteRejectsDuplicatePKBeforeDrop(t *testing.T) {
	ctx := context.Background()
	c := Connection{Engine: EngineSQLite, Path: t.TempDir()}
	if err := createDatabase(ctx, c, "app"); err != nil {
		t.Fatal(err)
	}
	execTestSQL(t, c, "app", `CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)`)
	execTestSQL(t, c, "app", `INSERT INTO items(id,name) VALUES(1,'original')`)

	bad := Dump{
		Format: DumpFormat,
		Source: DumpSource{Engine: EngineSQLite, Database: "app"},
		Tables: []DumpTable{{
			Name: "items",
			Columns: []DumpColumn{
				{Name: "id", Type: "int", PrimaryKey: true},
				{Name: "name", Type: "text", Nullable: true},
			},
			Rows: [][]any{{int64(1), "a"}, {int64(1), "b"}},
		}},
	}
	if err := applyDump(ctx, c, bad, "app", "overwrite", "app"); err == nil {
		t.Fatal("duplicate PK accepté")
	}

	db2, err := openEngineDB(ctx, c, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	var name string
	if err := db2.QueryRowContext(ctx, `SELECT name FROM items WHERE id=1`).Scan(&name); err != nil {
		t.Fatalf("données perdues: %v", err)
	}
	if name != "original" {
		t.Fatalf("name = %q", name)
	}
}
