// Package proc starts and stops project processes on Linux.
// Each project is its own process group. Stopping signals that group and every
// descendant still parented to it, including children that called setsid.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"jarvis.local/core/internal/event"
	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/project"
	"jarvis.local/core/internal/store"
)

const (
	logCap     = 1000
	maxLine    = 8192
	rotateSize = 5 << 20
)

// Supervisor owns live processes and their recent logs.
type Supervisor struct {
	dataDir string
	grace   time.Duration
	store   *store.Store
	bus     *event.Bus
	log     *slog.Logger

	mu     sync.Mutex
	runs   map[string]*active
	states map[string]*runtimeState
}

type runtimeState struct {
	status    project.Status
	pid       int
	started   *time.Time
	exitCode  *int
	lastError string
	logs      ring
}

type ring struct {
	lines []event.LogLine
	cap   int
}

func (r *ring) add(l event.LogLine) {
	if r.cap == 0 {
		r.cap = logCap
	}
	r.lines = append(r.lines, l)
	if len(r.lines) > r.cap {
		r.lines = append([]event.LogLine(nil), r.lines[len(r.lines)-r.cap:]...)
	}
}

func (r *ring) list(after *int64, limit int) []event.LogLine {
	if limit <= 0 {
		limit = 200
	}
	if limit > logCap {
		limit = logCap
	}
	out := make([]event.LogLine, 0, limit)
	for _, l := range r.lines {
		if after != nil && l.Seq <= *after {
			continue
		}
		out = append(out, l)
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

type active struct {
	sessionID  string
	pid        int
	startTicks uint64
	cmd        *exec.Cmd
	logFile    *os.File
	logMu      sync.Mutex
	mu         sync.Mutex
	tracked    []trackedProc
	stopReq    bool
	reason     string
	done       chan struct{}
	cancel     context.CancelFunc
	tailDone   chan struct{}
	once       sync.Once
}

func (a *active) writeLine(text string) {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	if a.logFile == nil {
		return
	}
	_, _ = fmt.Fprintf(a.logFile, "%s\n", text)
}

func (a *active) closeLog() {
	a.logMu.Lock()
	defer a.logMu.Unlock()
	if a.logFile != nil {
		_ = a.logFile.Close()
		a.logFile = nil
	}
}

func (a *active) setTracked(v []trackedProc) {
	a.mu.Lock()
	a.tracked = append([]trackedProc(nil), v...)
	a.mu.Unlock()
}

func (a *active) getTracked() []trackedProc {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]trackedProc(nil), a.tracked...)
}

// NewSupervisor builds a supervisor. dataDir/logs holds one file per project.
func NewSupervisor(dataDir string, grace time.Duration, st *store.Store, bus *event.Bus, log *slog.Logger) *Supervisor {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if grace <= 0 {
		grace = 5 * time.Second
	}
	return &Supervisor{
		dataDir: dataDir,
		grace:   grace,
		store:   st,
		bus:     bus,
		log:     log,
		runs:    map[string]*active{},
		states:  map[string]*runtimeState{},
	}
}

// Reconcile adopts processes that survived a core restart and marks the others as errors.
func (s *Supervisor) Reconcile() error {
	open, err := s.store.OpenSessions()
	if err != nil {
		return err
	}
	for _, sess := range open {
		if processMatches(sess.PID, sess.StartTicks) {
			if err := s.adopt(sess); err != nil {
				s.log.Error("reprise", "project", sess.ProjectID, "err", err)
			}
			continue
		}
		if err := s.store.EndSession(sess.ID, nil, "vanished"); err != nil {
			s.log.Error("clôture session", "session", sess.ID, "err", err)
		}
		msg := "Le processus s'est arrêté pendant que le cœur était arrêté."
		s.mu.Lock()
		st := s.stateLocked(sess.ProjectID)
		st.status = project.StatusError
		st.lastError = msg
		st.pid = 0
		s.mu.Unlock()
		s.publishStatus(sess.ProjectID, project.StatusError, 0, nil, msg)
	}
	return nil
}

// Start launches the project command in its directory.
func (s *Supervisor) Start(_ context.Context, p project.Project) error {
	if strings.TrimSpace(p.Command) == "" {
		return fail.New(http.StatusBadRequest, "command_required", "Une commande de lancement est requise.")
	}
	info, err := os.Stat(p.Dir)
	if err != nil || !info.IsDir() {
		return fail.New(http.StatusBadRequest, "dir_missing", "Le dossier du projet est introuvable.")
	}

	s.mu.Lock()
	if _, ok := s.runs[p.ID]; ok {
		s.mu.Unlock()
		return fail.New(http.StatusConflict, "already_running", "Le projet est déjà en cours.")
	}
	st := s.stateLocked(p.ID)
	if st.status == project.StatusStarting || st.status == project.StatusRunning {
		s.mu.Unlock()
		return fail.New(http.StatusConflict, "already_running", "Le projet est déjà en cours.")
	}
	st.status = project.StatusStarting
	st.lastError = ""
	st.exitCode = nil
	st.pid = 0
	s.mu.Unlock()
	s.publishStatus(p.ID, project.StatusStarting, 0, nil, "")

	failStart := func(cause error) error {
		msg := fail.Public(cause)
		s.mu.Lock()
		cur := s.stateLocked(p.ID)
		cur.status = project.StatusError
		cur.lastError = msg
		cur.pid = 0
		s.mu.Unlock()
		s.publishStatus(p.ID, project.StatusError, 0, nil, msg)
		return cause
	}

	if !PortFree(p.Port) {
		return failStart(fail.New(http.StatusConflict, "port_in_use", fmt.Sprintf("Le port %d est déjà utilisé.", p.Port)))
	}

	logPath := s.logPath(p.ID)
	if err := os.MkdirAll(filepathDir(logPath), 0o700); err != nil {
		return failStart(fail.Wrap(http.StatusInternalServerError, "log_failed", "Impossible de préparer le journal", err))
	}
	rotateIfLarge(logPath, rotateSize)
	s.seed(p.ID, logPath)

	offset := fileSize(logPath)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return failStart(fail.Wrap(http.StatusInternalServerError, "log_failed", "Impossible d'ouvrir le journal", err))
	}

	bin, args := shellCmd(p.Command)
	cmd := exec.Command(bin, args...)
	cmd.Dir = p.Dir
	cmd.Env = BuildEnv(p)
	cmd.Stdout = f
	cmd.Stderr = f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		_ = f.Close()
		return failStart(fail.Wrap(http.StatusInternalServerError, "start_failed", "Impossible de démarrer le processus", err))
	}

	_, _, ticks, err := readStat(cmd.Process.Pid)
	if err != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		_ = f.Close()
		return failStart(fail.Wrap(http.StatusInternalServerError, "start_failed", "Impossible de suivre le processus", err))
	}

	now := time.Now().UTC()
	sess := store.Session{
		ID:         store.NewID("s_"),
		ProjectID:  p.ID,
		PID:        cmd.Process.Pid,
		StartTicks: ticks,
		StartedAt:  now,
	}
	if err := s.store.InsertSession(sess); err != nil {
		signalList(snapshotTree(cmd.Process.Pid), syscall.SIGKILL)
		_ = cmd.Wait()
		_ = f.Close()
		return failStart(fail.Wrap(http.StatusInternalServerError, "session_failed", "Impossible d'enregistrer la session", err))
	}

	ctx, cancel := context.WithCancel(context.Background())
	a := &active{
		sessionID:  sess.ID,
		pid:        cmd.Process.Pid,
		startTicks: ticks,
		cmd:        cmd,
		logFile:    f,
		done:       make(chan struct{}),
		cancel:     cancel,
		tailDone:   make(chan struct{}),
	}
	a.setTracked(snapshotTree(cmd.Process.Pid))

	s.mu.Lock()
	cur := s.stateLocked(p.ID)
	cur.status = project.StatusRunning
	cur.pid = cmd.Process.Pid
	cur.started = &now
	cur.lastError = ""
	cur.exitCode = nil
	s.runs[p.ID] = a
	s.mu.Unlock()

	go func() {
		defer close(a.tailDone)
		s.tail(ctx, p.ID, logPath, offset)
	}()
	go s.trackLoop(a)

	a.writeLine(fmt.Sprintf("[système] session %s démarrée (pid %d, port %d)", sess.ID, cmd.Process.Pid, p.Port))
	s.publishStatus(p.ID, project.StatusRunning, cmd.Process.Pid, nil, "")
	s.log.Info("projet démarré", "id", p.ID, "pid", cmd.Process.Pid, "port", p.Port)
	go s.waitProc(p.ID, a)
	return nil
}

// Stop asks the project to exit, then kills whatever is still alive after the grace period.
func (s *Supervisor) Stop(ctx context.Context, id string) error {
	return s.stop(ctx, id, "stopped")
}

// Shutdown stops every running project. A failure does not cancel the others.
func (s *Supervisor) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	ids := make([]string, 0, len(s.runs))
	for id := range s.runs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	var first error
	var wg sync.WaitGroup
	var mu sync.Mutex
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if err := s.stop(ctx, id, "shutdown"); err != nil {
				mu.Lock()
				if first == nil {
					first = err
				}
				mu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	return first
}

// Restart stops the project when it is running, then starts it.
func (s *Supervisor) Restart(ctx context.Context, p project.Project) error {
	s.mu.Lock()
	_, running := s.runs[p.ID]
	s.mu.Unlock()
	if running {
		if err := s.stop(ctx, p.ID, "stopped"); err != nil {
			return err
		}
	}
	return s.Start(ctx, p)
}

// View joins a sheet with its live state.
func (s *Supervisor) View(p project.Project) project.View {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := project.View{Project: p, Status: project.StatusStopped}
	st := s.states[p.ID]
	if st == nil {
		return v
	}
	v.Status = st.status
	if st.status == project.StatusRunning || st.status == project.StatusStarting {
		v.PID = st.pid
	}
	if st.started != nil {
		t := *st.started
		v.StartedAt = &t
	}
	if st.exitCode != nil {
		c := *st.exitCode
		v.ExitCode = &c
	}
	v.LastError = st.lastError
	return v
}

// Logs returns recent lines. after, when set, keeps only seq greater than that value.
func (s *Supervisor) Logs(id string, after *int64, limit int) []event.LogLine {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[id]
	if st == nil {
		return []event.LogLine{}
	}
	return st.logs.list(after, limit)
}

// IsActive reports whether a start is in progress or a process is running.
func (s *Supervisor) IsActive(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.runs[id]; ok {
		return true
	}
	st := s.states[id]
	return st != nil && st.status == project.StatusStarting
}

// AnyRunning reports whether any project process is still owned by this core.
func (s *Supervisor) AnyRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runs) > 0
}

// Forget drops in-memory state after the sheet has been deleted.
func (s *Supervisor) Forget(id string) {
	s.mu.Lock()
	delete(s.states, id)
	s.mu.Unlock()
}

// ResetMemory drops runtime state. The caller must already have stopped every process.
func (s *Supervisor) ResetMemory() {
	s.mu.Lock()
	s.states = map[string]*runtimeState{}
	s.mu.Unlock()
}

func (s *Supervisor) stop(ctx context.Context, id, reason string) error {
	s.mu.Lock()
	a := s.runs[id]
	if a == nil {
		s.mu.Unlock()
		return fail.New(http.StatusConflict, "not_running", "Le projet est déjà arrêté.")
	}
	a.stopReq = true
	if a.reason == "" {
		a.reason = reason
	}
	pid := a.pid
	done := a.done
	s.mu.Unlock()

	tracked := snapshotTree(pid)
	if len(tracked) == 0 {
		tracked = a.getTracked()
	}
	a.setTracked(tracked)
	a.writeLine("[système] arrêt demandé")
	signalList(tracked, syscall.SIGTERM)

	timer := time.NewTimer(s.grace)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
	case <-ctx.Done():
	}

	left := living(a.getTracked())
	if fresh := snapshotTree(pid); len(fresh) > 0 {
		left = append(left, fresh...)
	}
	signalList(left, syscall.SIGKILL)

	timer2 := time.NewTimer(2 * time.Second)
	defer timer2.Stop()
	select {
	case <-done:
		return nil
	case <-timer2.C:
		return fail.New(http.StatusInternalServerError, "stop_timeout", "Le processus n'a pas pu être arrêté.")
	case <-ctx.Done():
		return fail.New(http.StatusInternalServerError, "stop_timeout", "Le processus n'a pas pu être arrêté.")
	}
}

func (s *Supervisor) waitProc(id string, a *active) {
	defer func() {
		if rec := recover(); rec != nil {
			s.log.Error("panic supervision", "project", id, "err", rec)
		}
	}()
	err := a.cmd.Wait()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	reap(a.getTracked())
	s.mu.Lock()
	reason := a.reason
	stop := a.stopReq
	s.mu.Unlock()
	if reason == "" {
		if stop {
			reason = "stopped"
		} else {
			reason = "crashed"
		}
	}
	s.finish(id, a, &code, reason)
}

func (s *Supervisor) watchAdopted(id string, a *active) {
	defer func() {
		if rec := recover(); rec != nil {
			s.log.Error("panic reprise", "project", id, "err", rec)
		}
	}()
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		if !processMatches(a.pid, a.startTicks) {
			s.mu.Lock()
			reason := a.reason
			stop := a.stopReq
			s.mu.Unlock()
			if reason == "" {
				if stop {
					reason = "stopped"
				} else {
					reason = "crashed"
				}
			}
			var code *int
			if reason == "crashed" {
				c := -1
				code = &c
			}
			reap(a.getTracked())
			s.finish(id, a, code, reason)
			return
		}
		select {
		case <-a.done:
			return
		case <-t.C:
		}
	}
}

func (s *Supervisor) trackLoop(a *active) {
	t := time.NewTicker(150 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-a.done:
			return
		case <-t.C:
			if snap := snapshotTree(a.pid); len(snap) > 0 {
				a.setTracked(snap)
			}
		}
	}
}

func (s *Supervisor) finish(id string, a *active, code *int, reason string) {
	a.once.Do(func() {
		s.finishOnce(id, a, code, reason)
	})
}

func (s *Supervisor) finishOnce(id string, a *active, code *int, reason string) {
	status := project.StatusStopped
	msg := ""
	switch reason {
	case "crashed":
		status = project.StatusError
		if code != nil && *code >= 0 {
			msg = fmt.Sprintf("Le processus s'est arrêté de façon inattendue (code %d).", *code)
		} else {
			msg = "Le processus s'est arrêté de façon inattendue."
		}
	case "vanished":
		status = project.StatusError
		msg = "Le processus s'est arrêté pendant que le cœur était arrêté."
	}

	s.mu.Lock()
	if cur, ok := s.runs[id]; ok && cur == a {
		delete(s.runs, id)
	}
	st := s.stateLocked(id)
	st.status = status
	st.pid = 0
	st.exitCode = code
	if status == project.StatusStopped {
		st.lastError = ""
	} else {
		st.lastError = msg
	}
	s.mu.Unlock()

	if err := s.store.EndSession(a.sessionID, code, reason); err != nil {
		s.log.Error("clôture session", "session", a.sessionID, "err", err)
	}

	switch reason {
	case "crashed", "vanished":
		a.writeLine("[système] " + msg)
	case "shutdown":
		a.writeLine("[système] arrêt du cœur, processus arrêté")
	default:
		a.writeLine("[système] processus arrêté")
	}

	if a.cancel != nil {
		a.cancel()
	}
	if a.tailDone != nil {
		<-a.tailDone
	}
	a.closeLog()
	s.publishStatus(id, status, 0, code, msg)
	s.log.Info("projet arrêté", "id", id, "reason", reason)
	close(a.done)
}

func (s *Supervisor) adopt(sess store.Session) error {
	logPath := s.logPath(sess.ProjectID)
	if err := os.MkdirAll(filepathDir(logPath), 0o700); err != nil {
		return err
	}
	offset := fileSize(logPath)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &active{
		sessionID:  sess.ID,
		pid:        sess.PID,
		startTicks: sess.StartTicks,
		logFile:    f,
		done:       make(chan struct{}),
		cancel:     cancel,
		tailDone:   make(chan struct{}),
	}
	a.setTracked(snapshotTree(sess.PID))

	started := sess.StartedAt
	s.mu.Lock()
	if _, exists := s.runs[sess.ProjectID]; exists {
		s.mu.Unlock()
		cancel()
		_ = f.Close()
		return nil
	}
	st := s.stateLocked(sess.ProjectID)
	s.seedLocked(st, logPath)
	st.status = project.StatusRunning
	st.pid = sess.PID
	st.started = &started
	st.lastError = ""
	st.exitCode = nil
	s.runs[sess.ProjectID] = a
	s.mu.Unlock()

	go func() {
		defer close(a.tailDone)
		s.tail(ctx, sess.ProjectID, logPath, offset)
	}()
	go s.trackLoop(a)
	a.writeLine(fmt.Sprintf("[système] session reprise après redémarrage du cœur (pid %d)", sess.PID))
	s.publishStatus(sess.ProjectID, project.StatusRunning, sess.PID, nil, "")
	s.log.Info("projet repris", "id", sess.ProjectID, "pid", sess.PID)
	go s.watchAdopted(sess.ProjectID, a)
	return nil
}

func (s *Supervisor) tail(ctx context.Context, projectID, path string, offset int64) {
	f, err := os.Open(path)
	if err != nil {
		s.log.Error("journal", "err", err, "path", path)
		return
	}
	defer f.Close()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return
		}
	}
	// A raw file read, not bufio: bufio remembers EOF and would miss lines
	// appended after the first end-of-file.
	scratch := make([]byte, 32*1024)
	var pending []byte
	drain := func(force bool) {
		for {
			n, err := f.Read(scratch)
			if n > 0 {
				pending = append(pending, scratch[:n]...)
			}
			for {
				i := bytes.IndexByte(pending, '\n')
				if i < 0 {
					break
				}
				line := strings.TrimRight(string(pending[:i]), "\r")
				pending = append([]byte(nil), pending[i+1:]...)
				if line != "" {
					s.emitLine(projectID, line)
				}
			}
			if len(pending) >= 64*1024 {
				s.emitLine(projectID, string(pending))
				pending = nil
			}
			if err != nil {
				break
			}
		}
		if force && len(pending) > 0 {
			s.emitLine(projectID, strings.TrimRight(string(pending), "\r\n"))
			pending = nil
		}
	}
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		drain(false)
		select {
		case <-ctx.Done():
			time.Sleep(30 * time.Millisecond)
			drain(true)
			return
		case <-tick.C:
		}
	}
}

func (s *Supervisor) emitLine(projectID, raw string) {
	stream, text := splitStream(raw)
	if text == "" {
		return
	}
	if len(text) > maxLine {
		text = text[:maxLine] + "…"
	}
	ev := s.bus.Publish(event.Event{
		Type:      "log",
		ProjectID: projectID,
		Time:      time.Now().UTC(),
		Stream:    stream,
		Line:      text,
	})
	s.mu.Lock()
	st := s.stateLocked(projectID)
	st.logs.add(event.LogLine{Seq: ev.Seq, Time: ev.Time, Stream: stream, Text: text})
	s.mu.Unlock()
}

func (s *Supervisor) publishStatus(id string, status project.Status, pid int, code *int, msg string) {
	s.bus.Publish(event.Event{
		Type:      "status",
		ProjectID: id,
		Time:      time.Now().UTC(),
		Status:    string(status),
		PID:       pid,
		ExitCode:  code,
		Message:   msg,
	})
}

func (s *Supervisor) seed(id, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seedLocked(s.stateLocked(id), path)
}

func (s *Supervisor) seedLocked(st *runtimeState, path string) {
	if len(st.logs.lines) > 0 {
		return
	}
	for _, line := range readLastLines(path, 200) {
		stream, text := splitStream(line)
		if text == "" {
			continue
		}
		st.logs.add(event.LogLine{Stream: stream, Text: text})
	}
}

func (s *Supervisor) stateLocked(id string) *runtimeState {
	st, ok := s.states[id]
	if !ok {
		st = &runtimeState{status: project.StatusStopped, logs: ring{cap: logCap}}
		s.states[id] = st
	}
	return st
}

func (s *Supervisor) logPath(id string) string {
	return s.dataDir + "/logs/" + id + ".log"
}

func splitStream(raw string) (string, string) {
	const prefix = "[système] "
	if strings.HasPrefix(raw, prefix) {
		return "system", strings.TrimPrefix(raw, prefix)
	}
	return "output", raw
}

func filepathDir(path string) string {
	i := strings.LastIndex(path, "/")
	if i <= 0 {
		return "."
	}
	return path[:i]
}

func fileSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}

func rotateIfLarge(path string, max int64) {
	st, err := os.Stat(path)
	if err != nil || st.Size() < max {
		return
	}
	_ = os.Remove(path + ".1")
	_ = os.Rename(path, path+".1")
}

func readLastLines(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return nil
	}
	size := st.Size()
	readN := int64(64 * 1024)
	if size < readN {
		readN = size
	}
	buf := make([]byte, readN)
	if _, err := f.ReadAt(buf, size-readN); err != nil && !errors.Is(err, io.EOF) {
		return nil
	}
	text := string(buf)
	if size > readN {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	parts := strings.Split(text, "\n")
	lines := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimRight(p, "\r")
		if p == "" {
			continue
		}
		lines = append(lines, p)
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

func shellCmd(command string) (string, []string) {
	if p, err := exec.LookPath("stdbuf"); err == nil {
		return p, []string{"-oL", "-eL", "/bin/sh", "-c", command}
	}
	return "/bin/sh", []string{"-c", command}
}

func BuildEnv(p project.Project) []string {
	skip := map[string]struct{}{
		"PORT": {}, "SERVER_PORT": {},
		"JARVIS_PROJECT_ID": {}, "JARVIS_PROJECT_DIR": {},
		"PYTHONUNBUFFERED": {}, "TERM": {},
	}
	for k := range p.Env {
		skip[k] = struct{}{}
	}
	out := make([]string, 0, len(os.Environ())+len(p.Env)+6)
	for _, e := range os.Environ() {
		k, _, ok := strings.Cut(e, "=")
		if !ok {
			continue
		}
		if _, drop := skip[k]; drop {
			continue
		}
		out = append(out, e)
	}
	keys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		if k == "PORT" || k == "SERVER_PORT" || k == "TERM" {
			continue
		}
		keys = append(keys, k)
	}
	sortStrings(keys)
	for _, k := range keys {
		out = append(out, k+"="+p.Env[k])
	}
	port := itoa(p.Port)
	out = append(out,
		"PORT="+port,
		"SERVER_PORT="+port,
		"JARVIS_PROJECT_ID="+p.ID,
		"JARVIS_PROJECT_DIR="+p.Dir,
		"PYTHONUNBUFFERED=1",
		"TERM=xterm-256color",
	)
	return out
}

func sortStrings(v []string) {
	for i := 1; i < len(v); i++ {
		j := i
		for j > 0 && v[j] < v[j-1] {
			v[j], v[j-1] = v[j-1], v[j]
			j--
		}
	}
}
