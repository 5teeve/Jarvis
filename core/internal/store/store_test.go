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
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.Insert(project.Project{Name: "alpha", Dir: "/tmp", Type: project.TypeOther, Port: 8001, Domain: "alpha.mg"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(p.ID)
	if err != nil || got.Domain != "alpha.mg" {
		t.Fatalf("got %+v err %v", got, err)
	}
	got.Domain = "beta.mg"
	if err := s.Save(got); err != nil {
		t.Fatal(err)
	}
	again, _ := s.Get(p.ID)
	if again.Domain != "beta.mg" {
		t.Fatalf("domain %q", again.Domain)
	}
}

func TestStoreDomainUnique(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Insert(project.Project{Name: "a", Dir: "/tmp", Type: project.TypeOther, Port: 8001, Domain: "same.mg"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Insert(project.Project{Name: "b", Dir: "/tmp", Type: project.TypeOther, Port: 8002, Domain: "same.mg"}); err == nil {
		t.Fatal("expected unique domain error")
	}
	ok, err := s.DomainExists("same.mg", "")
	if err != nil || !ok {
		t.Fatalf("DomainExists = %v, %v", ok, err)
	}
	ok, err = s.DomainExists("same.mg", "another")
	if err != nil || !ok {
		t.Fatalf("DomainExists except = %v, %v", ok, err)
	}
}

func TestStoreMigrationAddsDomain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE projects (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, dir TEXT NOT NULL, type TEXT NOT NULL, command TEXT NOT NULL, env_json TEXT NOT NULL, port INTEGER NOT NULL UNIQUE, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
		INSERT INTO projects VALUES ('p_1','legacy','/tmp','other','','{}',8001,'2026-01-01T00:00:00Z','2026-01-01T00:00:00Z');`)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Get("p_1")
	if err != nil || got.Domain != "" {
		t.Fatalf("got %+v err %v", got, err)
	}
}
