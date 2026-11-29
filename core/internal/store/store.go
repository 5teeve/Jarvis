// Package store persists project sheets and session history in SQLite.
// The driver is pure Go (no CGO).
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/project"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a project id does not exist.
var ErrNotFound = fail.New(http.StatusNotFound, "not_found", "Projet introuvable.")

// Session is one run of a project.
type Session struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"projectId"`
	PID        int        `json:"pid"`
	StartTicks uint64     `json:"-"`
	StartedAt  time.Time  `json:"startedAt"`
	EndedAt    *time.Time `json:"endedAt,omitempty"`
	ExitCode   *int       `json:"exitCode,omitempty"`
	Reason     string     `json:"reason,omitempty"`
}

// Store is a single-connection SQLite database.
type Store struct {
	mu   sync.Mutex
	db   *sql.DB
	path string
}

// Open creates the data file when needed and migrates the schema.
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	if err := s.reopen(); err != nil {
		return nil, err
	}
	if err := s.migrate(); err != nil {
		_ = s.db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) reopen() error {
	db, err := sql.Open("sqlite", s.path)
	if err != nil {
		return fmt.Errorf("ouverture de la base: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		_ = db.Close()
		return err
	}
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		_ = db.Close()
		return err
	}
	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		_ = db.Close()
		return err
	}
	s.db = db
	return nil
}

// Close releases the database file.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// DB returns the current connection. Do not cache it across a restore.
func (s *Store) DB() *sql.DB {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db
}

func (s *Store) migrate() error {
	_, err := s.db.Exec(schema)
	if err != nil {
		return fmt.Errorf("migration: %w", err)
	}
	if err := s.ensureColumn("projects", "domain", "ALTER TABLE projects ADD COLUMN domain TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("migration domaine: %w", err)
	}
	if _, err := s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS projects_domain ON projects(domain) WHERE domain <> ''`); err != nil {
		return fmt.Errorf("index domaine: %w", err)
	}
	_, err = s.db.Exec(`PRAGMA user_version = 1`)
	return err
}

func (s *Store) ensureColumn(table, column, alter string) error {
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.db.Exec(alter)
	return err
}

const schema = `
CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	dir TEXT NOT NULL,
	type TEXT NOT NULL,
	command TEXT NOT NULL,
	env_json TEXT NOT NULL,
	port INTEGER NOT NULL UNIQUE,
	domain TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	pid INTEGER NOT NULL,
	start_ticks INTEGER NOT NULL,
	started_at TEXT NOT NULL,
	ended_at TEXT,
	exit_code INTEGER,
	reason TEXT
);

CREATE INDEX IF NOT EXISTS sessions_project ON sessions(project_id, started_at DESC);
`

// Insert stores a new project. The caller fills every field except timestamps,
// which are set when zero.
func (s *Store) Insert(p project.Project) (project.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if p.ID == "" {
		p.ID = NewID("p_")
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.Env == nil {
		p.Env = map[string]string{}
	}
	envJSON, err := json.Marshal(p.Env)
	if err != nil {
		return project.Project{}, err
	}
	_, err = s.db.Exec(
		`INSERT INTO projects (id, name, dir, type, command, env_json, port, domain, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Dir, string(p.Type), p.Command, string(envJSON), p.Port, p.Domain,
		formatTime(p.CreatedAt), formatTime(p.UpdatedAt),
	)
	if err != nil {
		return project.Project{}, mapWriteErr(err)
	}
	return p, nil
}

// Save replaces the mutable columns of an existing project.
func (s *Store) Save(p project.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Env == nil {
		p.Env = map[string]string{}
	}
	envJSON, err := json.Marshal(p.Env)
	if err != nil {
		return err
	}
	p.UpdatedAt = time.Now().UTC()
	res, err := s.db.Exec(
		`UPDATE projects SET name = ?, dir = ?, type = ?, command = ?, env_json = ?, port = ?, domain = ?, updated_at = ? WHERE id = ?`,
		p.Name, p.Dir, string(p.Type), p.Command, string(envJSON), p.Port, p.Domain, formatTime(p.UpdatedAt), p.ID,
	)
	if err != nil {
		return mapWriteErr(err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes a project and its sessions.
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Get loads one project.
func (s *Store) Get(id string) (project.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row := s.db.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id = ?`, id)
	p, err := scanProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return project.Project{}, ErrNotFound
	}
	return p, err
}

// List returns projects ordered by name.
func (s *Store) List() ([]project.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT ` + projectCols + ` FROM projects ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []project.Project
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if out == nil {
		out = []project.Project{}
	}
	return out, rows.Err()
}

// UsedPorts returns every port currently assigned.
func (s *Store) UsedPorts() (map[int]struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT port FROM projects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]struct{}{}
	for rows.Next() {
		var port int
		if err := rows.Scan(&port); err != nil {
			return nil, err
		}
		out[port] = struct{}{}
	}
	return out, rows.Err()
}

// NameExists reports whether another project already uses name.
func (s *Store) NameExists(name, exceptID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE name = ? AND id <> ?`, name, exceptID).Scan(&n)
	return n > 0, err
}

// DomainExists reports whether another project already uses domain.
func (s *Store) DomainExists(domain, exceptID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE domain = ? AND id <> ?`, domain, exceptID).Scan(&n)
	return n > 0, err
}

// InsertSession records a running process.
func (s *Store) InsertSession(sess Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`INSERT INTO sessions (id, project_id, pid, start_ticks, started_at) VALUES (?, ?, ?, ?, ?)`,
		sess.ID, sess.ProjectID, sess.PID, sess.StartTicks, formatTime(sess.StartedAt),
	)
	return err
}

// EndSession closes an open session. A missing row is not an error.
func (s *Store) EndSession(id string, exitCode *int, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var code any
	if exitCode != nil {
		code = *exitCode
	}
	_, err := s.db.Exec(
		`UPDATE sessions SET ended_at = ?, exit_code = ?, reason = ? WHERE id = ? AND ended_at IS NULL`,
		formatTime(time.Now().UTC()), code, reason, id,
	)
	return err
}

// CloseDangling marks every open session as ended without touching processes.
// Used after a restore, whose pids belong to another run.
func (s *Store) CloseDangling(reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(
		`UPDATE sessions SET ended_at = ?, reason = ? WHERE ended_at IS NULL`,
		formatTime(time.Now().UTC()), reason,
	)
	return err
}

// OpenSessions returns sessions that have not ended.
func (s *Store) OpenSessions() ([]Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(
		`SELECT id, project_id, pid, start_ticks, started_at FROM sessions WHERE ended_at IS NULL ORDER BY started_at`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var sess Session
		var started string
		if err := rows.Scan(&sess.ID, &sess.ProjectID, &sess.PID, &sess.StartTicks, &started); err != nil {
			return nil, err
		}
		t, err := parseTime(started)
		if err != nil {
			return nil, err
		}
		sess.StartedAt = t
		out = append(out, sess)
	}
	return out, rows.Err()
}

// ListSessions returns the most recent sessions of a project, newest first.
func (s *Store) ListSessions(projectID string, limit int) ([]Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.Query(
		`SELECT id, project_id, pid, start_ticks, started_at, ended_at, exit_code, reason
		 FROM sessions WHERE project_id = ? ORDER BY started_at DESC LIMIT ?`,
		projectID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	if out == nil {
		out = []Session{}
	}
	return out, rows.Err()
}

// ExportTo writes a consistent snapshot. dest must not already exist.
func (s *Store) ExportTo(dest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.Remove(dest)
	quoted := "'" + strings.ReplaceAll(dest, "'", "''") + "'"
	if _, err := s.db.Exec("VACUUM INTO " + quoted); err != nil {
		return fmt.Errorf("export: %w", err)
	}
	return nil
}

// Swap replaces the database file with a validated snapshot.
func (s *Store) Swap(src string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		if err := s.db.Close(); err != nil {
			_ = s.reopen()
			return err
		}
		s.db = nil
	}
	_ = os.Remove(s.path + "-wal")
	_ = os.Remove(s.path + "-shm")
	backup := s.path + ".bak"
	_ = os.Remove(backup)
	if err := os.Rename(s.path, backup); err != nil {
		_ = s.reopen()
		return err
	}
	if err := os.Rename(src, s.path); err != nil {
		_ = os.Rename(backup, s.path)
		_ = s.reopen()
		return err
	}
	if err := s.reopen(); err != nil {
		_ = os.Rename(s.path, s.path+".failed")
		_ = os.Rename(backup, s.path)
		_ = s.reopen()
		return err
	}
	if err := s.migrate(); err != nil {
		return err
	}
	_ = os.Remove(backup)
	return nil
}

const projectCols = `id, name, dir, type, command, env_json, port, domain, created_at, updated_at`

type scanner interface {
	Scan(dest ...any) error
}

func scanProject(sc scanner) (project.Project, error) {
	var p project.Project
	var typ, envJSON, created, updated string
	if err := sc.Scan(&p.ID, &p.Name, &p.Dir, &typ, &p.Command, &envJSON, &p.Port, &p.Domain, &created, &updated); err != nil {
		return project.Project{}, err
	}
	p.Type = project.Type(typ)
	p.Env = map[string]string{}
	if envJSON != "" {
		if err := json.Unmarshal([]byte(envJSON), &p.Env); err != nil {
			return project.Project{}, err
		}
	}
	var err error
	if p.CreatedAt, err = parseTime(created); err != nil {
		return project.Project{}, err
	}
	if p.UpdatedAt, err = parseTime(updated); err != nil {
		return project.Project{}, err
	}
	return p, nil
}

func scanSession(sc scanner) (Session, error) {
	var sess Session
	var started string
	var ended sql.NullString
	var code sql.NullInt64
	var reason sql.NullString
	if err := sc.Scan(&sess.ID, &sess.ProjectID, &sess.PID, &sess.StartTicks, &started, &ended, &code, &reason); err != nil {
		return Session{}, err
	}
	var err error
	if sess.StartedAt, err = parseTime(started); err != nil {
		return Session{}, err
	}
	if ended.Valid && ended.String != "" {
		t, err := parseTime(ended.String)
		if err != nil {
			return Session{}, err
		}
		sess.EndedAt = &t
	}
	if code.Valid {
		c := int(code.Int64)
		sess.ExitCode = &c
	}
	if reason.Valid {
		sess.Reason = reason.String
	}
	return sess, nil
}

func mapWriteErr(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "UNIQUE") {
		return fail.New(http.StatusConflict, "conflict", "Le nom, le port ou le domaine est déjà utilisé.")
	}
	return err
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, s)
}

// NewID returns a random id with the given prefix.
func NewID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(b[:])
}
