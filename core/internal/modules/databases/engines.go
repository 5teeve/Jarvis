package databases

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"jarvis.local/core/internal/fail"
	"modernc.org/sqlite"
)

// DatabaseInfo is one logical database with its number of user tables.
type DatabaseInfo struct {
	Name   string `json:"name"`
	Tables int    `json:"tables"`
}

// connectorFactory builds a driver.Connector for one target. It is a variable
// so tests can inject a fake connector and observe (engine, database, admin)
// without a real server.
type connectorFactory func(c Connection, database string, admin bool) (driver.Connector, error)

var makeConnector connectorFactory = newConnector

const (
	adminDatabasePostgres = "postgres"
	connectionTimeout     = 5 * time.Second
	readTimeout           = 10 * time.Second
)

// Names are deliberately conservative: the driver still quotes every
// identifier, but a name that cannot be safely quoted is refused up front.
var databaseNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

// systemDatabases are shared by MySQL and PostgreSQL: the brief treats the
// reserved names of both engines as protected, whichever engine is in use.
var systemDatabases = map[string]struct{}{
	"mysql":              {},
	"information_schema": {},
	"performance_schema": {},
	"sys":                {},
	"postgres":           {},
	"template0":          {},
	"template1":          {},
}

var (
	errInvalidDatabaseName = fail.New(http.StatusBadRequest, "invalid_database_name", "Nom de base de données invalide.")
	errSystemDatabase      = fail.New(http.StatusForbidden, "system_database", "Cette base système ne peut pas être modifiée.")
	errDatabaseExists      = fail.New(http.StatusConflict, "database_exists", "Cette base de données existe déjà.")
	errDatabaseNotFound    = fail.New(http.StatusNotFound, "database_not_found", "Base de données introuvable.")
	errInvalidSQLitePath   = fail.New(http.StatusBadRequest, "invalid_path", "Le dossier SQLite est invalide.")
	errInvalidEngine       = fail.New(http.StatusBadRequest, "invalid_engine", "Le moteur de base de données est invalide.")
)

func validateDatabaseName(name string) error {
	if !databaseNamePattern.MatchString(name) {
		return errInvalidDatabaseName
	}
	return nil
}

func systemDatabase(engine Engine, name string) bool {
	switch engine {
	case EngineMySQL, EnginePostgres:
		_, found := systemDatabases[strings.ToLower(name)]
		return found
	default:
		return false
	}
}

func quoteIdent(engine Engine, name string) (string, error) {
	if err := validateDatabaseName(name); err != nil {
		return "", err
	}
	switch engine {
	case EngineMySQL:
		return "`" + strings.ReplaceAll(name, "`", "``") + "`", nil
	case EngineSQLite, EnginePostgres:
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`, nil
	default:
		return "", errInvalidEngine
	}
}

// openEngineDB resolves the administration target, then opens a lazy *sql.DB.
// The caller owns the handle and must close it.
func openEngineDB(ctx context.Context, c Connection, database string, admin bool) (*sql.DB, error) {
	if admin {
		switch c.Engine {
		case EngineMySQL:
			database = ""
		case EnginePostgres:
			database = adminDatabasePostgres
		}
	}
	connector, err := makeConnector(c, database, admin)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

func newConnector(c Connection, database string, admin bool) (driver.Connector, error) {
	if admin {
		switch c.Engine {
		case EngineMySQL:
			database = ""
		case EnginePostgres:
			database = adminDatabasePostgres
		}
	}
	switch c.Engine {
	case EngineSQLite:
		if err := validateDatabaseName(database); err != nil {
			return nil, err
		}
		dsn := "file:" + filepath.Join(c.Path, database+".db") + "?_pragma=busy_timeout(5000)"
		return sqlite.NewConnector(dsn)
	case EngineMySQL:
		cfg := mysql.NewConfig()
		cfg.User = c.User
		cfg.Passwd = c.Password
		cfg.Net = "tcp"
		cfg.Addr = net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
		cfg.DBName = database
		cfg.AllowNativePasswords = true
		cfg.Timeout = connectionTimeout
		cfg.ReadTimeout = readTimeout
		return mysql.NewConnector(cfg)
	case EnginePostgres:
		cfg, err := pgx.ParseConfig("")
		if err != nil {
			return nil, fail.Wrap(http.StatusInternalServerError, "internal", "Erreur interne.", err)
		}
		cfg.Host = c.Host
		cfg.Port = uint16(c.Port)
		cfg.User = c.User
		cfg.Password = c.Password
		cfg.Database = database
		cfg.ConnectTimeout = connectionTimeout
		return stdlib.GetConnector(*cfg), nil
	default:
		return nil, errInvalidEngine
	}
}

func pingConnection(ctx context.Context, c Connection) error {
	if c.Engine == EngineSQLite {
		return requireSQLiteDir(c.Path)
	}
	// The test endpoint probes the administration target, never the optional
	// default database: MySQL connects with no database selected, PostgreSQL
	// connects to the postgres maintenance database.
	db, err := openEngineDB(ctx, c, "", true)
	if err != nil {
		return err
	}
	defer db.Close()
	pingCtx, cancel := context.WithTimeout(ctx, connectionTimeout)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		return fail.Wrap(http.StatusBadGateway, "connection_failed", "Connexion à la base de données impossible.", err)
	}
	return nil
}

func listDatabases(ctx context.Context, c Connection) ([]DatabaseInfo, error) {
	switch c.Engine {
	case EngineSQLite:
		return listSQLiteDatabases(ctx, c)
	case EngineMySQL:
		return listMySQLDatabases(ctx, c)
	case EnginePostgres:
		return listPostgresDatabases(ctx, c)
	default:
		return nil, errInvalidEngine
	}
}

func listSQLiteDatabases(ctx context.Context, c Connection) ([]DatabaseInfo, error) {
	entries, err := os.ReadDir(c.Path)
	if err != nil {
		return nil, fail.Wrap(http.StatusBadRequest, "invalid_path", "Le dossier SQLite est invalide.", err)
	}
	out := []DatabaseInfo{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".db") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".db")
		if validateDatabaseName(name) != nil {
			continue
		}
		db, err := openEngineDB(ctx, c, name, false)
		if err != nil {
			return nil, err
		}
		var count int
		queryErr := db.QueryRowContext(ctx,
			`SELECT count(*) FROM sqlite_master WHERE type = 'table'`).Scan(&count)
		closeErr := db.Close()
		if queryErr != nil {
			return nil, fail.Wrap(http.StatusInternalServerError, "internal", "Erreur interne.", queryErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		out = append(out, DatabaseInfo{Name: name, Tables: count})
	}
	return out, nil
}

func listMySQLDatabases(ctx context.Context, c Connection) ([]DatabaseInfo, error) {
	db, err := openEngineDB(ctx, c, "", true)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx,
		`SELECT schema_name FROM information_schema.schemata ORDER BY schema_name`)
	if err != nil {
		return nil, fail.Wrap(http.StatusBadGateway, "database_list_failed", "Impossible de lister les bases de données.", err)
	}
	names, err := scanNames(rows)
	if err != nil {
		return nil, err
	}
	out := []DatabaseInfo{}
	for _, name := range names {
		if systemDatabase(EngineMySQL, name) {
			continue
		}
		var count int
		if err := db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = ?`, name).Scan(&count); err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "database_list_failed", "Impossible de lister les bases de données.", err)
		}
		out = append(out, DatabaseInfo{Name: name, Tables: count})
	}
	return out, nil
}

func listPostgresDatabases(ctx context.Context, c Connection) ([]DatabaseInfo, error) {
	db, err := openEngineDB(ctx, c, "", true)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT datname FROM pg_database WHERE datistemplate = false AND datallowconn = true ORDER BY datname`)
	if err != nil {
		_ = db.Close()
		return nil, fail.Wrap(http.StatusBadGateway, "database_list_failed", "Impossible de lister les bases de données.", err)
	}
	names, err := scanNames(rows)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	out := []DatabaseInfo{}
	for _, name := range names {
		if systemDatabase(EnginePostgres, name) {
			continue
		}
		target, err := openEngineDB(ctx, c, name, false)
		if err != nil {
			return nil, err
		}
		var count int
		queryErr := target.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM information_schema.tables
			 WHERE table_schema NOT IN ('pg_catalog', 'information_schema')`).Scan(&count)
		closeErr := target.Close()
		if queryErr != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "database_list_failed", "Impossible de lister les bases de données.", queryErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
		out = append(out, DatabaseInfo{Name: name, Tables: count})
	}
	return out, nil
}

func scanNames(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fail.Wrap(http.StatusBadGateway, "database_list_failed", "Impossible de lister les bases de données.", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fail.Wrap(http.StatusBadGateway, "database_list_failed", "Impossible de lister les bases de données.", err)
	}
	return names, nil
}

func createDatabase(ctx context.Context, c Connection, name string) error {
	if err := validateDatabaseName(name); err != nil {
		return err
	}
	if systemDatabase(c.Engine, name) {
		return errSystemDatabase
	}
	switch c.Engine {
	case EngineSQLite:
		if err := requireSQLiteDir(c.Path); err != nil {
			return err
		}
		file := filepath.Join(c.Path, name+".db")
		if _, err := os.Stat(file); err == nil {
			return errDatabaseExists
		} else if !os.IsNotExist(err) {
			return fail.Wrap(http.StatusBadRequest, "invalid_path", "Le dossier SQLite est invalide.", err)
		}
		// Opening a lazy SQLite connection creates the file; the parent
		// directory is never created here.
		db, err := openEngineDB(ctx, c, name, false)
		if err != nil {
			return err
		}
		if err := db.PingContext(ctx); err != nil {
			_ = db.Close()
			return fail.Wrap(http.StatusBadGateway, "database_create_failed", "Création de la base de données impossible.", err)
		}
		return db.Close()
	case EngineMySQL, EnginePostgres:
		quoted, err := quoteIdent(c.Engine, name)
		if err != nil {
			return err
		}
		db, err := openEngineDB(ctx, c, "", true)
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, "CREATE DATABASE "+quoted); err != nil {
			return fail.Wrap(http.StatusBadGateway, "database_create_failed", "Création de la base de données impossible.", err)
		}
		return nil
	default:
		return errInvalidEngine
	}
}

func dropDatabase(ctx context.Context, c Connection, name string) error {
	if err := validateDatabaseName(name); err != nil {
		return err
	}
	if systemDatabase(c.Engine, name) {
		return errSystemDatabase
	}
	switch c.Engine {
	case EngineSQLite:
		if err := requireSQLiteDir(c.Path); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(c.Path, name+".db")); err != nil {
			if os.IsNotExist(err) {
				return errDatabaseNotFound
			}
			return fail.Wrap(http.StatusInternalServerError, "internal", "Erreur interne.", err)
		}
		return nil
	case EngineMySQL, EnginePostgres:
		quoted, err := quoteIdent(c.Engine, name)
		if err != nil {
			return err
		}
		db, err := openEngineDB(ctx, c, "", true)
		if err != nil {
			return err
		}
		defer db.Close()
		if _, err := db.ExecContext(ctx, "DROP DATABASE "+quoted); err != nil {
			return fail.Wrap(http.StatusBadGateway, "database_drop_failed", "Suppression de la base de données impossible.", err)
		}
		return nil
	default:
		return errInvalidEngine
	}
}

func requireSQLiteDir(path string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return errInvalidSQLitePath
	}
	return nil
}
