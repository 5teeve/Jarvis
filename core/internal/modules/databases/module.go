// Package databases exposes reusable database connections as a core module.
package databases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/module"
)

// ID is the module identifier used as the URL prefix.
const ID = "databases"

var _ module.Module = (*Module)(nil)

var errConfirmationMismatch = fail.New(http.StatusBadRequest, "confirmation_mismatch", "Le nom saisi ne correspond pas à la base de données.")

// Module keeps only the host: a restore can reopen the shared database, so a
// *sql.DB handle must never be cached here.
type Module struct {
	host module.Host
}

// New builds the module. Tables are created by Start.
func New() *Module { return &Module{} }

func (m *Module) ID() string { return ID }

func (m *Module) Start(ctx context.Context, host module.Host) error {
	m.host = host
	db := host.DB()
	if _, err := db.ExecContext(ctx, schemaConnections); err != nil {
		return fmt.Errorf("création des connexions databases: %w", err)
	}
	if _, err := db.ExecContext(ctx, schemaProjectConnections); err != nil {
		return fmt.Errorf("création des liaisons databases: %w", err)
	}
	return nil
}

// Mount registers the connection routes under /api/modules/databases/. The
// core wraps the whole sub-mux with its Bearer token check.
func (m *Module) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /connections", m.handleListConnections)
	mux.HandleFunc("POST /connections", m.handleCreateConnection)
	mux.HandleFunc("GET /connections/{id}", m.handleGetConnection)
	mux.HandleFunc("PATCH /connections/{id}", m.handleUpdateConnection)
	mux.HandleFunc("DELETE /connections/{id}", m.handleDeleteConnection)
	mux.HandleFunc("POST /connections/{id}/test", m.handleTestConnection)
	mux.HandleFunc("GET /connections/{id}/databases", m.handleListDatabases)
	mux.HandleFunc("POST /connections/{id}/databases", m.handleCreateDatabase)
	mux.HandleFunc("GET /connections/{id}/databases/{name}/export", m.handleExportDatabase)
	mux.HandleFunc("POST /connections/{id}/databases/{name}/import/upload", m.handleImportUpload)
	mux.HandleFunc("POST /connections/{id}/databases/{name}/import/{sessionId}/apply", m.handleImportApply)
	mux.HandleFunc("DELETE /connections/{id}/databases/{name}", m.handleDropDatabase)
	mux.HandleFunc("POST /connections/{id}/projects/{projectId}", m.handleLinkProject)
	mux.HandleFunc("DELETE /connections/{id}/projects/{projectId}", m.handleUnlinkProject)
}

func (m *Module) handleListConnections(w http.ResponseWriter, r *http.Request) {
	connections, err := listConnections(r.Context(), m.host, r.URL.Query().Get("projectId"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, connections)
}

func (m *Module) handleCreateConnection(w http.ResponseWriter, r *http.Request) {
	var in ConnectionInput
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	c, err := createConnection(r.Context(), m.host, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (m *Module) handleGetConnection(w http.ResponseWriter, r *http.Request) {
	c, err := getConnection(r.Context(), m.host, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (m *Module) handleUpdateConnection(w http.ResponseWriter, r *http.Request) {
	var in ConnectionInput
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	c, err := updateConnection(r.Context(), m.host, r.PathValue("id"), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (m *Module) handleDeleteConnection(w http.ResponseWriter, r *http.Request) {
	if err := deleteConnection(r.Context(), m.host, r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	c, err := getConnection(r.Context(), m.host, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := pingConnection(r.Context(), c); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleListDatabases(w http.ResponseWriter, r *http.Request) {
	c, err := getConnection(r.Context(), m.host, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	databases, err := listDatabases(r.Context(), c)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"databases": databases})
}

func (m *Module) handleCreateDatabase(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	c, err := getConnection(r.Context(), m.host, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := createDatabase(r.Context(), c, in.Name); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (m *Module) handleExportDatabase(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	c, err := getConnection(r.Context(), m.host, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	dump, err := exportDump(r.Context(), c, name)
	if err != nil {
		writeErr(w, err)
		return
	}

	// Serialise to a temp file of the data-dir, then rename: the response can
	// only start once the whole dump is on disk, never half-written.
	tmp, err := os.CreateTemp(m.host.DataDir(), "databases-export-*.json")
	if err != nil {
		writeErr(w, internalError(err))
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	enc := json.NewEncoder(tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(dump); err != nil {
		_ = tmp.Close()
		writeErr(w, internalError(err))
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, internalError(err))
		return
	}
	final := tmpName + ".ready"
	if err := os.Rename(tmpName, final); err != nil {
		writeErr(w, internalError(err))
		return
	}
	defer os.Remove(final)
	file, err := os.Open(final)
	if err != nil {
		writeErr(w, internalError(err))
		return
	}
	defer file.Close()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.json"`)
	if _, err := io.Copy(w, file); err != nil {
		m.host.Logger().Error("export de base de données interrompu", "err", err)
	}
}

func (m *Module) handleDropDatabase(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConfirmName string `json:"confirmName"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	name := r.PathValue("name")
	c, err := getConnection(r.Context(), m.host, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if in.ConfirmName != name {
		writeErr(w, errConfirmationMismatch)
		return
	}
	if err := dropDatabase(r.Context(), c, name); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleLinkProject(w http.ResponseWriter, r *http.Request) {
	if err := linkProject(r.Context(), m.host, r.PathValue("id"), r.PathValue("projectId")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (m *Module) handleUnlinkProject(w http.ResponseWriter, r *http.Request) {
	if err := unlinkProject(r.Context(), m.host, r.PathValue("id"), r.PathValue("projectId")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeErr returns only the operator-safe message of a fail.Error.
func writeErr(w http.ResponseWriter, err error) {
	if fe, ok := fail.As(err); ok {
		writeJSON(w, fe.Status, errBody(fe.Code, fe.Message))
		return
	}
	writeJSON(w, http.StatusInternalServerError, errBody("internal", "Erreur interne."))
}

func internalError(err error) error {
	return fail.Wrap(http.StatusInternalServerError, "internal", "Erreur interne.", err)
}

func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var max *http.MaxBytesError
		if errors.As(err, &max) {
			return fail.New(http.StatusRequestEntityTooLarge, "body_too_large", "Corps de requête trop volumineux.")
		}
		return fail.New(http.StatusBadRequest, "bad_json", "Corps de requête invalide.")
	}
	return nil
}

func errBody(code, message string) map[string]string {
	return map[string]string{"code": code, "message": message}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
