// Package api is the local HTTP and WebSocket surface of the core.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"jarvis.local/core/internal/event"
	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/module"
	"jarvis.local/core/internal/project"
	"jarvis.local/core/internal/proxy"
	"jarvis.local/core/internal/store"
	"jarvis.local/core/internal/terminal"
	"jarvis.local/core/internal/web"
)

// DirectoryEntry represents a single directory entry in a listing.
type DirectoryEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// DirectoryListing is the response shape for GET /api/fs/directories.
type DirectoryListing struct {
	Path    string           `json:"path"`
	Parent  *string          `json:"parent"`
	Entries []DirectoryEntry `json:"entries"`
}

// Service is what the HTTP layer needs from the core. The process supervisor
// stays behind it.
type Service interface {
	List(ctx context.Context) ([]project.View, error)
	Get(ctx context.Context, id string) (project.View, error)
	ListDirectories(ctx context.Context, path string) (DirectoryListing, error)
	Create(ctx context.Context, req project.CreateRequest) (project.View, error)
	Update(ctx context.Context, id string, req project.UpdateRequest) (project.View, error)
	Delete(ctx context.Context, id string) error
	Start(ctx context.Context, id string) (project.View, error)
	Stop(ctx context.Context, id string) (project.View, error)
	Restart(ctx context.Context, id string) (project.View, error)
	Logs(ctx context.Context, id string, after *int64, limit int) ([]event.LogLine, error)
	Sessions(ctx context.Context, id string, limit int) ([]store.Session, error)
	Export(ctx context.Context) (io.ReadCloser, error)
	Import(ctx context.Context, r io.Reader) error
	Info(ctx context.Context) (Info, error)
	RootCA(ctx context.Context) ([]byte, error)
	Terminal(ctx context.Context, id string, cols, rows uint16) (*terminal.Session, error)
	Events() *event.Bus
}

// Info is the core's public runtime description.
type Info struct {
	Version       string       `json:"version"`
	Listen        string       `json:"listen"`
	DataDir       string       `json:"dataDir"`
	DomainSuffix  string       `json:"domainSuffix"`
	HTTPPort      int          `json:"httpPort"`
	HTTPSPort     int          `json:"httpsPort"`
	Proxy         proxy.Status `json:"proxy"`
	DNSConfigPath string       `json:"dnsConfigPath"`
}

// Deps wires the HTTP server.
type Deps struct {
	Svc     Service
	Token   string
	Log     *slog.Logger
	Modules []module.Module
	Version string
}

// New returns the core HTTP handler. Every route except /api/health requires the API token.
func New(d Deps) http.Handler {
	if d.Log == nil {
		d.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	h := &handler{d: d}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", h.health)
	mux.HandleFunc("GET /api/info", h.wrap(h.info))
	mux.HandleFunc("GET /api/fs/directories", h.wrap(h.listDirectories))
	mux.HandleFunc("GET /api/tls/root", h.wrap(h.rootCA))
	mux.HandleFunc("GET /api/projects", h.wrap(h.list))
	mux.HandleFunc("POST /api/projects", h.wrap(h.create))
	mux.HandleFunc("GET /api/projects/{id}", h.wrap(h.get))
	mux.HandleFunc("PATCH /api/projects/{id}", h.wrap(h.update))
	mux.HandleFunc("DELETE /api/projects/{id}", h.wrap(h.delete))
	mux.HandleFunc("POST /api/projects/{id}/start", h.wrap(h.start))
	mux.HandleFunc("POST /api/projects/{id}/stop", h.wrap(h.stop))
	mux.HandleFunc("POST /api/projects/{id}/restart", h.wrap(h.restart))
	mux.HandleFunc("GET /api/projects/{id}/logs", h.wrap(h.logs))
	mux.HandleFunc("GET /api/projects/{id}/sessions", h.wrap(h.sessions))
	mux.HandleFunc("GET /api/projects/{id}/terminal", h.terminal)
	mux.HandleFunc("GET /api/events", h.events)
	mux.HandleFunc("GET /api/export", h.wrap(h.export))
	mux.HandleFunc("POST /api/import", h.wrap(h.importBackup))
	for _, m := range d.Modules {
		sub := http.NewServeMux()
		m.Mount(sub)
		prefix := "/api/modules/" + m.ID()
		mux.Handle(prefix+"/", h.wrapHandler(http.StripPrefix(prefix, sub)))
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, errBody("not_found", "Route inconnue."))
	})
	mux.Handle("/", web.Handler())
	return recoverMW(d.Log, limitBody(mux))
}

type handler struct {
	d Deps
}

func (h *handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": h.d.Version})
}

func (h *handler) info(w http.ResponseWriter, r *http.Request) {
	info, err := h.d.Svc.Info(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (h *handler) rootCA(w http.ResponseWriter, r *http.Request) {
	b, err := h.d.Svc.RootCA(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="jarvis-local-ca.crt"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	items, err := h.d.Svc.List(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": items})
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var req project.CreateRequest
	if err := decodeJSON(r, &req); err != nil {
		h.writeErr(w, err)
		return
	}
	view, err := h.d.Svc.Create(r.Context(), req)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	view, err := h.d.Svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	var req project.UpdateRequest
	if err := decodeJSON(r, &req); err != nil {
		h.writeErr(w, err)
		return
	}
	view, err := h.d.Svc.Update(r.Context(), r.PathValue("id"), req)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Svc.Delete(r.Context(), r.PathValue("id")); err != nil {
		h.writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) start(w http.ResponseWriter, r *http.Request) {
	view, err := h.d.Svc.Start(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) stop(w http.ResponseWriter, r *http.Request) {
	view, err := h.d.Svc.Stop(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) restart(w http.ResponseWriter, r *http.Request) {
	view, err := h.d.Svc.Restart(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (h *handler) logs(w http.ResponseWriter, r *http.Request) {
	var after *int64
	if raw := r.URL.Query().Get("after"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			h.writeErr(w, fail.New(http.StatusBadRequest, "query_invalid", "Paramètre after invalide."))
			return
		}
		after = &n
	}
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			h.writeErr(w, fail.New(http.StatusBadRequest, "query_invalid", "Paramètre limit invalide."))
			return
		}
		limit = n
	}
	lines, err := h.d.Svc.Logs(r.Context(), r.PathValue("id"), after, limit)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

func (h *handler) sessions(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			h.writeErr(w, fail.New(http.StatusBadRequest, "query_invalid", "Paramètre limit invalide."))
			return
		}
		limit = n
	}
	items, err := h.d.Svc.Sessions(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": items})
}

func (h *handler) export(w http.ResponseWriter, r *http.Request) {
	rc, err := h.d.Svc.Export(r.Context())
	if err != nil {
		h.writeErr(w, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="jarvis.sqlite"`)
	if _, err := io.Copy(w, rc); err != nil {
		h.d.Log.Error("export", "err", err)
	}
}

func (h *handler) importBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<20)
	if err := h.d.Svc.Import(r.Context(), r.Body); err != nil {
		h.writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) terminal(w http.ResponseWriter, r *http.Request) {
	if !h.authorizedWS(r) {
		writeJSON(w, http.StatusUnauthorized, errBody("unauthorized", "Jeton d'API manquant ou invalide."))
		return
	}
	cols, rows := terminalSize(r)
	sess, err := h.d.Svc.Terminal(r.Context(), r.PathValue("id"), cols, rows)
	if err != nil {
		h.writeErr(w, err)
		return
	}
	defer sess.Close()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		h.d.Log.Error("websocket terminal", "err", err)
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(1 << 20)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		buf := make([]byte, 32*1024)
		for {
			n, readErr := sess.Read(buf)
			if n > 0 {
				if writeErr := conn.Write(ctx, websocket.MessageBinary, buf[:n]); writeErr != nil {
					return
				}
			}
			if readErr != nil {
				break
			}
		}
		code := sess.WaitCode()
		b, _ := json.Marshal(map[string]any{"type": "exit", "code": code})
		wctx, wcancel := context.WithTimeout(ctx, 2*time.Second)
		defer wcancel()
		_ = conn.Write(wctx, websocket.MessageText, b)
	}()

	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			break
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols uint16 `json:"cols"`
			Rows uint16 `json:"rows"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "input":
			_, _ = sess.Write([]byte(msg.Data))
		case "resize":
			_ = sess.Resize(msg.Cols, msg.Rows)
		}
	}
	cancel()
	_ = sess.Close()
	select {
	case <-writeDone:
	case <-time.After(2 * time.Second):
	}
}

func terminalSize(r *http.Request) (uint16, uint16) {
	cols, rows := 80, 24
	if raw := r.URL.Query().Get("cols"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			cols = n
		}
	}
	if raw := r.URL.Query().Get("rows"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			rows = n
		}
	}
	if cols < 20 {
		cols = 20
	}
	if cols > 500 {
		cols = 500
	}
	if rows < 5 {
		rows = 5
	}
	if rows > 300 {
		rows = 300
	}
	return uint16(cols), uint16(rows)
}

func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	if !h.authorizedWS(r) {
		writeJSON(w, http.StatusUnauthorized, errBody("unauthorized", "Jeton d'API manquant ou invalide."))
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{})
	if err != nil {
		h.d.Log.Error("websocket", "err", err)
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(1024)

	filter := r.URL.Query().Get("projectId")
	ch, unsub := h.d.Svc.Events().Subscribe()
	defer unsub()

	ctx := r.Context()
	var closeOnce sync.Once
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()

	if views, err := h.d.Svc.List(ctx); err == nil {
		now := time.Now().UTC()
		for _, v := range views {
			if filter != "" && v.ID != filter {
				continue
			}
			ev := event.Event{
				Type:      "snapshot",
				ProjectID: v.ID,
				Time:      now,
				Status:    string(v.Status),
				PID:       v.PID,
				ExitCode:  v.ExitCode,
				Message:   v.LastError,
			}
			if err := writeEvent(ctx, conn, ev); err != nil {
				return
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if filter != "" && ev.ProjectID != filter {
				continue
			}
			if err := writeEvent(ctx, conn, ev); err != nil {
				closeOnce.Do(func() { conn.Close(websocket.StatusGoingAway, "") })
				return
			}
		}
	}
}

func writeEvent(ctx context.Context, conn *websocket.Conn, ev event.Event) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return conn.Write(wctx, websocket.MessageText, b)
}

// authorized is for REST routes: the token must never appear in a URL.
func (h *handler) authorized(r *http.Request) bool {
	if h.d.Token == "" {
		return false
	}
	a := r.Header.Get("Authorization")
	if !strings.HasPrefix(a, "Bearer ") {
		return false
	}
	return subtleMatch(strings.TrimPrefix(a, "Bearer "), h.d.Token)
}

// authorizedWS is only for the two WebSocket routes: browsers cannot set an
// Authorization header on a WebSocket handshake, so ?token= is the explicit
// exception here. Origin verification is handled by websocket.Accept.
func (h *handler) authorizedWS(r *http.Request) bool {
	return h.authorized(r) || subtleMatch(r.URL.Query().Get("token"), h.d.Token)
}

func subtleMatch(got, want string) bool {
	if len(got) != len(want) || len(want) == 0 {
		return false
	}
	var diff byte
	for i := 0; i < len(got); i++ {
		diff |= got[i] ^ want[i]
	}
	return diff == 0
}

func (h *handler) wrap(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.authorized(r) {
			writeJSON(w, http.StatusUnauthorized, errBody("unauthorized", "Jeton d'API manquant ou invalide."))
			return
		}
		fn(w, r)
	}
}

func (h *handler) wrapHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.authorized(r) {
			writeJSON(w, http.StatusUnauthorized, errBody("unauthorized", "Jeton d'API manquant ou invalide."))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *handler) listDirectories(w http.ResponseWriter, r *http.Request) {
	listing, err := h.d.Svc.ListDirectories(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		h.writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (h *handler) writeErr(w http.ResponseWriter, err error) {
	if fe, ok := fail.As(err); ok {
		if fe.Status >= 500 {
			h.d.Log.Error("requête", "code", fe.Code, "err", err)
		}
		writeJSON(w, fe.Status, errBody(fe.Code, fe.Message))
		return
	}
	h.d.Log.Error("requête", "err", err)
	writeJSON(w, http.StatusInternalServerError, errBody("internal", "Erreur interne."))
}

func decodeJSON(r *http.Request, dest any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dest); err != nil {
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

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.URL.Path != "/api/import" {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		}
		next.ServeHTTP(w, r)
	})
}

func recoverMW(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Error("panic http", "err", rec, "path", r.URL.Path)
				writeJSON(w, http.StatusInternalServerError, errBody("internal", "Erreur interne."))
			}
		}()
		next.ServeHTTP(w, r)
	})
}
