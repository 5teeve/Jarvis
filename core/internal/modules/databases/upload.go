package databases

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"sync"
	"time"

	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/module"
)

// ChunkSize is the largest body accepted by an import upload. The core caps
// every request at 1 Mo, so a browser can slice a dump transparently into
// chunks that stay well below that ceiling.
const ChunkSize = 512 << 10

// uploadTTL is the lifetime of an unfinished import session.
const uploadTTL = 24 * time.Hour

// uploadSessions is deliberately package-level: the session helpers are free
// functions shared by the routes and by Module.Stop.
var uploadSessions sync.Map // map[string]uploadSession
var uploadLocks sync.Map    // map[string]*sync.Mutex

var uploadSessionID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

var (
	errInvalidUploadSession = fail.New(http.StatusBadRequest, "invalid_upload_session", "Identifiant de session d'import invalide.")
	errUploadSessionMissing = fail.New(http.StatusNotFound, "upload_session_not_found", "Session d'import introuvable ou expirée.")
	errChunkTooLarge        = fail.New(http.StatusRequestEntityTooLarge, "chunk_too_large", "Tranche d'import trop volumineuse (512 Ko maximum).")
	errBadDumpFile          = fail.New(http.StatusBadRequest, "invalid_dump", "Fichier de dump invalide.")
)

// uploadSession describes an assembled dump in the data-dir. Expires is an
// absolute deadline set when the session is created.
type uploadSession struct {
	ID      string
	Path    string
	Size    int64
	Expires time.Time
}

// Stop releases abandoned import files when the core shuts down.
func (m *Module) Stop(context.Context) error {
	cleanupUploads(m.host, time.Now(), uploadTTL)
	return nil
}

func (m *Module) handleImportUpload(w http.ResponseWriter, r *http.Request) {
	if err := validateDatabaseName(r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	if _, err := getConnection(r.Context(), m.host, r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}

	id := r.Header.Get("X-Jarvis-Upload-Session")
	if !uploadSessionID.MatchString(id) {
		writeErr(w, errInvalidUploadSession)
		return
	}
	chunk, err := io.ReadAll(io.LimitReader(r.Body, ChunkSize+1))
	if err != nil {
		writeErr(w, internalError(err))
		return
	}
	if len(chunk) > ChunkSize {
		writeErr(w, errChunkTooLarge)
		return
	}

	cleanupUploads(m.host, time.Now(), uploadTTL)
	lock := sessionLock(id)
	lock.Lock()
	s, ok := findUploadSession(m.host, id)
	if !ok {
		s, err = newUploadSessionWithID(m.host, id)
		if err != nil {
			lock.Unlock()
			writeErr(w, err)
			return
		}
	}
	if err := appendChunk(m.host, &s, chunk); err != nil {
		lock.Unlock()
		writeErr(w, err)
		return
	}
	size := s.Size
	lock.Unlock()
	writeJSON(w, http.StatusOK, map[string]int64{"size": size})
}

func (m *Module) handleImportApply(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode        string `json:"mode"`
		TargetName  string `json:"targetName"`
		ConfirmName string `json:"confirmName"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	target := in.TargetName
	if target == "" {
		target = r.PathValue("name")
	}
	if err := validateDatabaseName(target); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("sessionId")
	if !uploadSessionID.MatchString(id) {
		writeErr(w, errInvalidUploadSession)
		return
	}
	lock := sessionLock(id)
	lock.Lock()
	s, ok := findUploadSession(m.host, id)
	if !ok {
		lock.Unlock()
		writeErr(w, errUploadSessionMissing)
		return
	}
	c, err := getConnection(r.Context(), m.host, r.PathValue("id"))
	if err != nil {
		lock.Unlock()
		writeErr(w, err)
		return
	}
	dump, err := readDumpFile(s.Path)
	if err != nil {
		lock.Unlock()
		writeErr(w, err)
		return
	}
	if err := applyDump(r.Context(), c, dump, target, in.Mode, in.ConfirmName); err != nil {
		lock.Unlock()
		writeErr(w, err)
		return
	}
	removeUploadSession(m.host, id)
	lock.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "database": target})
}

// newUploadSession creates a session with a random, URL-safe identifier.
func newUploadSession(host module.Host) (uploadSession, error) {
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return uploadSession{}, internalError(err)
	}
	return newUploadSessionWithID(host, hex.EncodeToString(id))
}

// newUploadSessionWithID is used by the upload route, where the client chooses
// the identifier. A concurrent request with the same ID reuses the session.
func newUploadSessionWithID(host module.Host, id string) (uploadSession, error) {
	f, err := os.CreateTemp(host.DataDir(), "jarvis-db-import-*")
	if err != nil {
		return uploadSession{}, internalError(err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return uploadSession{}, internalError(err)
	}
	s := uploadSession{ID: id, Path: name, Expires: time.Now().Add(uploadTTL)}
	if existing, loaded := uploadSessions.LoadOrStore(id, s); loaded {
		_ = os.Remove(name)
		return existing.(uploadSession), nil
	}
	return s, nil
}

// appendChunk appends one chunk, after checking every limit so a refused
// chunk never modifies the assembled file.
func appendChunk(host module.Host, s *uploadSession, chunk []byte) error {
	if len(chunk) > ChunkSize {
		return errChunkTooLarge
	}
	if s.Size > MaxDumpBytes-int64(len(chunk)) {
		return errDumpTooLarge
	}
	f, err := os.OpenFile(s.Path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return internalError(err)
	}
	n, writeErr := f.Write(chunk)
	closeErr := f.Close()
	if writeErr != nil {
		return internalError(writeErr)
	}
	if closeErr != nil {
		return internalError(closeErr)
	}
	if n != len(chunk) {
		return internalError(io.ErrShortWrite)
	}
	s.Size += int64(len(chunk))
	uploadSessions.Store(s.ID, *s)
	return nil
}

// findUploadSession returns a live session. Expired sessions are discarded
// together with their file, so they cannot be revived by a later request.
func findUploadSession(host module.Host, id string) (uploadSession, bool) {
	value, ok := uploadSessions.Load(id)
	if !ok {
		return uploadSession{}, false
	}
	s := value.(uploadSession)
	if uploadExpired(s, time.Now(), uploadTTL) {
		removeUploadSession(host, id)
		return uploadSession{}, false
	}
	return s, true
}

// cleanupUploads removes every session older than ttl. A ttl of zero forces
// the cleanup of all sessions, which is useful to release upload files.
func cleanupUploads(host module.Host, now time.Time, ttl time.Duration) {
	uploadSessions.Range(func(key, value any) bool {
		if uploadExpired(value.(uploadSession), now, ttl) {
			removeUploadSession(host, key.(string))
		}
		return true
	})
}

// uploadExpired compares against the creation time derived from Expires, so
// callers can pass a shorter ttl without changing the stored deadline.
func uploadExpired(s uploadSession, now time.Time, ttl time.Duration) bool {
	deadline := s.Expires.Add(ttl - uploadTTL)
	return !now.Before(deadline)
}

func sessionLock(id string) *sync.Mutex {
	v, _ := uploadLocks.LoadOrStore(id, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func removeUploadSession(host module.Host, id string) {
	if value, ok := uploadSessions.LoadAndDelete(id); ok {
		_ = os.Remove(value.(uploadSession).Path)
	}
}

// readDumpFile validates an assembled file before applyDump opens a target.
func readDumpFile(path string) (Dump, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Dump{}, errBadDumpFile
	}
	if info.Size() > MaxDumpBytes {
		return Dump{}, errDumpTooLarge
	}
	f, err := os.Open(path)
	if err != nil {
		return Dump{}, errBadDumpFile
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, MaxDumpBytes+1))
	dec.UseNumber()
	var dump Dump
	if err := dec.Decode(&dump); err != nil {
		return Dump{}, errBadDumpFile
	}
	if dump.Format != DumpFormat {
		return Dump{}, errDumpFormat
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Dump{}, errBadDumpFile
	}
	return dump, nil
}
