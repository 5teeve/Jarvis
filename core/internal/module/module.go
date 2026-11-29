// Package module is the extension point. A module is mounted by the composition
// root (cmd/jarvis); the supervisor and the project store do not import it.
package module

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"regexp"
)

// Host is the narrow surface a module may use. DB() is the shared SQLite file.
// Modules create their own tables and do not write projects or sessions.
// Call DB() on each use: a restore can reopen the file.
type Host interface {
	DataDir() string
	Logger() *slog.Logger
	DB() *sql.DB
}

// Module is one optional feature (databases, day recap, …) plugged in later.
type Module interface {
	// ID is a short stable name, used as the URL prefix /api/modules/{id}/.
	ID() string
	// Mount registers routes on a mux whose root is that prefix.
	Mount(mux *http.ServeMux)
	Start(ctx context.Context, host Host) error
	Stop(ctx context.Context) error
}

var idPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ValidID reports whether id can be used in a URL and as a table prefix.
func ValidID(id string) bool {
	return idPattern.MatchString(id)
}
