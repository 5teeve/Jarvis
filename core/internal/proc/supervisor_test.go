package proc

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"jarvis.local/core/internal/event"
	"jarvis.local/core/internal/project"
	"jarvis.local/core/internal/store"
)

func TestReadStatSelf(t *testing.T) {
	ppid, pgrp, start, err := readStat(os.Getpid())
	if err != nil || ppid <= 0 || pgrp <= 0 || start == 0 {
		t.Fatalf("stat pid=%d ppid=%d pgrp=%d start=%d err=%v", os.Getpid(), ppid, pgrp, start, err)
	}
}

func TestStartStopLogsAndEnv(t *testing.T) {
	sup, st := newSup(t)
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	p := insertProject(t, st, dir, fmt.Sprintf("printf '%%s\\n' \"$PORT\" \"$FOO\" > %s; echo bonjour-jarvis; sleep 30", shQuote(out)), map[string]string{"FOO": "bar"})
	if err := sup.Start(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, sup, p, project.StatusRunning)
	waitLog(t, sup, p.ID, "bonjour-jarvis")
	waitFileContains(t, out, strconv.Itoa(p.Port))
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "bar") {
		t.Fatalf("env missing: %s", body)
	}
	if err := sup.Stop(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, sup, p, project.StatusStopped)
	if got.PID != 0 {
		t.Fatalf("pid still set: %+v", got)
	}
	sessions, err := st.ListSessions(p.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Reason != "stopped" || sessions[0].EndedAt == nil {
		t.Fatalf("session %+v", sessions)
	}
}

func TestStopKillsDetachedChild(t *testing.T) {
	sup, st := newSup(t)
	dir := t.TempDir()
	childFile := filepath.Join(dir, "child")
	p := insertProject(t, st, dir, fmt.Sprintf("setsid sleep 60 >/dev/null 2>&1 & echo $! > %s; sleep 60", shQuote(childFile)), nil)
	if err := sup.Start(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	child := waitPIDFile(t, childFile)
	if err := sup.Stop(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, sup, p, project.StatusStopped)
	if processAlive(child) {
		t.Fatalf("child %d still alive", child)
	}
}

func TestStopKillsSignalIgnoringChild(t *testing.T) {
	sup, st := newSup(t)
	dir := t.TempDir()
	childFile := filepath.Join(dir, "child")
	// Ignored TERM is inherited across setsid and exec. Grace must escalate to SIGKILL.
	script := fmt.Sprintf("trap '' TERM; setsid sleep 60 >/dev/null 2>&1 & echo $! > %s; while :; do sleep 1; done", shQuote(childFile))
	p := insertProject(t, st, dir, script, nil)
	if err := sup.Start(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	child := waitPIDFile(t, childFile)
	if err := sup.Stop(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	if processAlive(child) {
		t.Fatalf("child %d still alive after kill", child)
	}
}

func TestCrashDoesNotAffectOtherProject(t *testing.T) {
	sup, st := newSup(t)
	a := insertProject(t, st, t.TempDir(), "sleep 30", nil)
	b := insertProject(t, st, t.TempDir(), "exit 7", nil)
	if err := sup.Start(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, sup, a, project.StatusRunning)
	if err := sup.Start(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, sup, b, project.StatusError)
	if got.ExitCode == nil || *got.ExitCode != 7 {
		t.Fatalf("exit %+v", got)
	}
	if !strings.Contains(got.LastError, "code 7") {
		t.Fatalf("message %q", got.LastError)
	}
	if waitStatus(t, sup, a, project.StatusRunning).PID == 0 {
		t.Fatal("sibling project was lost")
	}
}

func TestPortInUse(t *testing.T) {
	sup, st := newSup(t)
	p := insertProject(t, st, t.TempDir(), "sleep 30", nil)
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p.Port))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	err = sup.Start(context.Background(), p)
	if err == nil {
		t.Fatal("expected port_in_use")
	}
	got := sup.View(p)
	if got.Status != project.StatusError || !strings.Contains(got.LastError, "déjà utilisé") {
		t.Fatalf("status %+v err %v", got, err)
	}
}

func TestReconcileAdoptsAndVanished(t *testing.T) {
	_, st, dir := newStore(t)
	// The shell exits after printing the detached pid, so sleep is reparented
	// to init — the same situation as a process that outlived a previous core.
	out, err := exec.Command("/bin/sh", "-c", "setsid sleep 30 >/dev/null 2>&1 & echo $!").Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || pid <= 1 {
		t.Fatalf("pid %q", out)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	deadline := time.Now().Add(2 * time.Second)
	var ticks uint64
	for time.Now().Before(deadline) {
		if _, _, ticks, err = readStat(pid); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ticks == 0 {
		t.Fatal("processus détaché introuvable", err)
	}
	p, err := st.Insert(project.Project{
		Name: "repris", Dir: t.TempDir(), Type: project.TypeOther,
		Command: "sleep 30", Env: map[string]string{}, Port: freePort(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertSession(store.Session{
		ID: store.NewID("s_"), ProjectID: p.ID, PID: pid, StartTicks: ticks, StartedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	ghost, err := st.Insert(project.Project{
		Name: "fantome", Dir: t.TempDir(), Type: project.TypeOther,
		Command: "sleep 30", Env: map[string]string{}, Port: freePort(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.InsertSession(store.Session{
		ID: store.NewID("s_"), ProjectID: ghost.ID, PID: pid, StartTicks: 1, StartedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	sup := NewSupervisor(dir, 400*time.Millisecond, st, event.NewBus(), discardLog())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = sup.Shutdown(ctx)
	})
	if err := sup.Reconcile(); err != nil {
		t.Fatal(err)
	}
	if sup.View(p).Status != project.StatusRunning || sup.View(p).PID != pid {
		t.Fatalf("adopt %+v", sup.View(p))
	}
	if sup.View(ghost).Status != project.StatusError {
		t.Fatalf("ghost %+v", sup.View(ghost))
	}
}

func TestRestartReplacesProcess(t *testing.T) {
	sup, st := newSup(t)
	p := insertProject(t, st, t.TempDir(), "sleep 30", nil)
	if err := sup.Start(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	first := waitStatus(t, sup, p, project.StatusRunning).PID
	if err := sup.Restart(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	second := waitStatus(t, sup, p, project.StatusRunning).PID
	if second == 0 || second == first {
		t.Fatalf("pids %d %d", first, second)
	}
	if processAlive(first) {
		t.Fatalf("old pid %d still alive", first)
	}
}

func newSup(t *testing.T) (*Supervisor, *store.Store) {
	t.Helper()
	st, storeDir := openStore(t)
	sup := NewSupervisor(storeDir, 400*time.Millisecond, st, event.NewBus(), discardLog())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = sup.Shutdown(ctx)
	})
	return sup, st
}

func newStore(t *testing.T) (*Supervisor, *store.Store, string) {
	t.Helper()
	st, dir := openStore(t)
	return nil, st, dir
}

func openStore(t *testing.T) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "jarvis.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st, dir
}

func insertProject(t *testing.T, st *store.Store, dir, command string, env map[string]string) project.Project {
	t.Helper()
	if env == nil {
		env = map[string]string{}
	}
	p, err := st.Insert(project.Project{
		Name:    "n-" + store.NewID(""),
		Dir:     dir,
		Type:    project.TypeOther,
		Command: command,
		Env:     env,
		Port:    freePort(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func waitStatus(t *testing.T, sup *Supervisor, p project.Project, want project.Status) project.View {
	t.Helper()
	var got project.View
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		got = sup.View(p)
		if got.Status == want {
			return got
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("status %s, want %s (%s)", got.Status, want, got.LastError)
	return got
}

func waitLog(t *testing.T, sup *Supervisor, id, text string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range sup.Logs(id, nil, 500) {
			if strings.Contains(line.Text, text) {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("journal sans %q : %#v", text, sup.Logs(id, nil, 500))
}

func waitFileContains(t *testing.T, path, text string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(b), text) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	b, _ := os.ReadFile(path)
	t.Fatalf("fichier %s = %q, attendu %s", path, b, text)
}

func waitPIDFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		if err == nil {
			pid, convErr := strconv.Atoi(strings.TrimSpace(string(b)))
			if convErr == nil && pid > 1 && processAlive(pid) {
				return pid
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("pid introuvable dans %s", path)
	return 0
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil
}

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
