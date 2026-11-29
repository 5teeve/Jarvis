package databases

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/module"
	"jarvis.local/core/internal/store"
)

// Engine identifies the database engine behind a connection.
type Engine string

const (
	EngineSQLite   Engine = "sqlite"
	EngineMySQL    Engine = "mysql"
	EnginePostgres Engine = "postgres"
)

// Connection is a reusable access declaration. Password stays internal: API
// responses expose HasPassword instead.
type Connection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Engine      Engine `json:"engine"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Password    string `json:"-"`
	Database    string `json:"database"`
	Path        string `json:"path"`
	HasPassword bool   `json:"hasPassword"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
}

// ConnectionInput is the editable part of a Connection. An empty Password on
// update keeps the stored secret.
type ConnectionInput struct {
	Name     string
	Engine   Engine
	Host     string
	Port     int
	User     string
	Password string
	Database string
	Path     string
}

// Only these two tables belong to the module. The core's projects table is
// read, never written: a deleted project may leave an orphan link behind.
const schemaConnections = `
CREATE TABLE IF NOT EXISTS databases_connections (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	engine TEXT NOT NULL,
	host TEXT NOT NULL DEFAULT '',
	port INTEGER NOT NULL DEFAULT 0,
	user TEXT NOT NULL DEFAULT '',
	password TEXT NOT NULL DEFAULT '',
	database TEXT NOT NULL DEFAULT '',
	path TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
)`

const schemaProjectConnections = `
CREATE TABLE IF NOT EXISTS databases_project_connections (
	project_id TEXT NOT NULL,
	connection_id TEXT NOT NULL,
	PRIMARY KEY (project_id, connection_id)
)`

const connectionCols = `id, name, engine, host, port, user, password, database, path, created_at, updated_at`

var (
	errConnectionNotFound = fail.New(http.StatusNotFound, "not_found", "Connexion introuvable.")
	errProjectNotFound    = fail.New(http.StatusNotFound, "not_found", "Projet introuvable.")
	errNameTaken          = fail.New(http.StatusConflict, "conflict", "Le nom de la connexion est déjà utilisé.")
)

type scanner interface {
	Scan(dest ...any) error
}

func scanConnection(sc scanner) (Connection, error) {
	var c Connection
	if err := sc.Scan(&c.ID, &c.Name, &c.Engine, &c.Host, &c.Port, &c.User, &c.Password,
		&c.Database, &c.Path, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return Connection{}, err
	}
	c.HasPassword = c.Password != ""
	return c, nil
}

func normalizeInput(in ConnectionInput) (ConnectionInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	in.User = strings.TrimSpace(in.User)
	in.Database = strings.TrimSpace(in.Database)
	in.Path = strings.TrimSpace(in.Path)
	if in.Name == "" {
		return ConnectionInput{}, fail.New(http.StatusBadRequest, "invalid_name", "Le nom de la connexion est requis.")
	}
	switch in.Engine {
	case EngineSQLite, EngineMySQL, EnginePostgres:
	default:
		return ConnectionInput{}, fail.New(http.StatusBadRequest, "invalid_engine", "Le moteur de base de données est invalide.")
	}
	if in.Engine == EngineSQLite {
		if in.Path == "" {
			return ConnectionInput{}, fail.New(http.StatusBadRequest, "invalid_path", "Le dossier SQLite est requis.")
		}
		return in, nil
	}
	if in.Host == "" {
		return ConnectionInput{}, fail.New(http.StatusBadRequest, "invalid_host", "L'hôte de la base de données est requis.")
	}
	if in.Port < 1 || in.Port > 65535 {
		return ConnectionInput{}, fail.New(http.StatusBadRequest, "invalid_port", "Le port doit être compris entre 1 et 65535.")
	}
	return in, nil
}

func nameExists(ctx context.Context, db *sql.DB, name, exceptID string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM databases_connections WHERE name = ? AND id <> ?`, name, exceptID).Scan(&n)
	return n > 0, err
}

func connectionExists(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM databases_connections WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

func projectExists(ctx context.Context, db *sql.DB, id string) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

func mapWriteErr(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "UNIQUE") {
		return errNameTaken
	}
	return err
}

func createConnection(ctx context.Context, host module.Host, in ConnectionInput) (Connection, error) {
	in, err := normalizeInput(in)
	if err != nil {
		return Connection{}, err
	}
	db := host.DB()
	taken, err := nameExists(ctx, db, in.Name, "")
	if err != nil {
		return Connection{}, err
	}
	if taken {
		return Connection{}, errNameTaken
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	c := Connection{
		ID:          store.NewID("conn_"),
		Name:        in.Name,
		Engine:      in.Engine,
		Host:        in.Host,
		Port:        in.Port,
		User:        in.User,
		Password:    in.Password,
		Database:    in.Database,
		Path:        in.Path,
		HasPassword: in.Password != "",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_, err = db.ExecContext(ctx,
		`INSERT INTO databases_connections
		 (id, name, engine, host, port, user, password, database, path, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.Engine, c.Host, c.Port, c.User, c.Password, c.Database, c.Path, c.CreatedAt, c.UpdatedAt)
	if err != nil {
		return Connection{}, mapWriteErr(err)
	}
	return c, nil
}

// listConnections returns every connection, or only the connections linked to
// an existing project when projectID is set.
func listConnections(ctx context.Context, host module.Host, projectID string) ([]Connection, error) {
	query := `SELECT ` + connectionCols + ` FROM databases_connections`
	var args []any
	if projectID != "" {
		query += ` WHERE id IN (
			SELECT l.connection_id FROM databases_project_connections l
			JOIN projects p ON p.id = l.project_id WHERE l.project_id = ?)`
		args = append(args, projectID)
	}
	query += ` ORDER BY name COLLATE NOCASE, id`
	rows, err := host.DB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func getConnection(ctx context.Context, host module.Host, id string) (Connection, error) {
	row := host.DB().QueryRowContext(ctx,
		`SELECT `+connectionCols+` FROM databases_connections WHERE id = ?`, id)
	c, err := scanConnection(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Connection{}, errConnectionNotFound
	}
	return c, err
}

func updateConnection(ctx context.Context, host module.Host, id string, in ConnectionInput) (Connection, error) {
	db := host.DB()
	current, err := getConnection(ctx, host, id)
	if err != nil {
		return Connection{}, err
	}
	// PATCH is partial: an omitted field keeps its stored value, including the
	// password (which the UI never pre-fills).
	if in.Name == "" {
		in.Name = current.Name
	}
	if in.Engine == "" {
		in.Engine = current.Engine
	}
	if in.Host == "" {
		in.Host = current.Host
	}
	if in.Port == 0 {
		in.Port = current.Port
	}
	if in.User == "" {
		in.User = current.User
	}
	if in.Password == "" {
		in.Password = current.Password
	}
	if in.Database == "" {
		in.Database = current.Database
	}
	if in.Path == "" {
		in.Path = current.Path
	}
	in, err = normalizeInput(in)
	if err != nil {
		return Connection{}, err
	}
	taken, err := nameExists(ctx, db, in.Name, id)
	if err != nil {
		return Connection{}, err
	}
	if taken {
		return Connection{}, errNameTaken
	}
	updated := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.ExecContext(ctx,
		`UPDATE databases_connections SET name = ?, engine = ?, host = ?, port = ?, user = ?,
		 password = ?, database = ?, path = ?, updated_at = ? WHERE id = ?`,
		in.Name, in.Engine, in.Host, in.Port, in.User, in.Password, in.Database, in.Path, updated, id)
	if err != nil {
		return Connection{}, mapWriteErr(err)
	}
	return getConnection(ctx, host, id)
}

func deleteConnection(ctx context.Context, host module.Host, id string) error {
	db := host.DB()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM databases_project_connections WHERE connection_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM databases_connections WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errConnectionNotFound
	}
	return tx.Commit()
}

func linkProject(ctx context.Context, host module.Host, connectionID, projectID string) error {
	db := host.DB()
	found, err := connectionExists(ctx, db, connectionID)
	if err != nil {
		return err
	}
	if !found {
		return errConnectionNotFound
	}
	found, err = projectExists(ctx, db, projectID)
	if err != nil {
		return err
	}
	if !found {
		return errProjectNotFound
	}
	_, err = db.ExecContext(ctx,
		`INSERT OR IGNORE INTO databases_project_connections (project_id, connection_id) VALUES (?, ?)`,
		projectID, connectionID)
	return err
}

func unlinkProject(ctx context.Context, host module.Host, connectionID, projectID string) error {
	db := host.DB()
	found, err := connectionExists(ctx, db, connectionID)
	if err != nil {
		return err
	}
	if !found {
		return errConnectionNotFound
	}
	_, err = db.ExecContext(ctx,
		`DELETE FROM databases_project_connections WHERE connection_id = ? AND project_id = ?`,
		connectionID, projectID)
	return err
}
