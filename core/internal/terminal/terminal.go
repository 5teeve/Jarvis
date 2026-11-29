// Package terminal runs an interactive shell in a pseudo-terminal.
package terminal

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Config describes the shell to open.
type Config struct {
	Dir   string
	Env   []string
	Shell string
	Cols  uint16
	Rows  uint16
}

// Session is one live shell and its PTY master.
type Session struct {
	file *os.File
	cmd  *exec.Cmd
	done chan struct{}

	once     sync.Once
	mu       sync.Mutex
	exitCode int
}

// Start opens the shell in cfg.Dir with a PTY of the requested size.
func Start(cfg Config) (*Session, error) {
	if cfg.Dir == "" {
		cfg.Dir = "."
	}
	if cfg.Cols == 0 {
		cfg.Cols = 80
	}
	if cfg.Rows == 0 {
		cfg.Rows = 24
	}
	shell := cfg.Shell
	if shell == "" {
		shell = DefaultShell()
	}
	cmd := exec.Command(shell)
	cmd.Dir = cfg.Dir
	if len(cfg.Env) > 0 {
		cmd.Env = cfg.Env
	} else {
		cmd.Env = os.Environ()
	}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cfg.Cols, Rows: cfg.Rows})
	if err != nil {
		return nil, err
	}
	s := &Session{file: f, cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		s.mu.Lock()
		s.exitCode = cmd.ProcessState.ExitCode()
		s.mu.Unlock()
		close(s.done)
	}()
	return s, nil
}

// Read reads raw output from the PTY.
func (s *Session) Read(p []byte) (int, error) { return s.file.Read(p) }

// Write sends input to the shell.
func (s *Session) Write(p []byte) (int, error) { return s.file.Write(p) }

// Resize changes the PTY window size.
func (s *Session) Resize(cols, rows uint16) error {
	if cols == 0 || rows == 0 {
		return nil
	}
	return pty.Setsize(s.file, &pty.Winsize{Cols: cols, Rows: rows})
}

// Close hangs up the shell and kills its process group if it lingers.
func (s *Session) Close() error {
	s.once.Do(func() {
		pid := s.cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		_ = s.file.Close()
		select {
		case <-s.done:
			return
		case <-time.After(300 * time.Millisecond):
		}
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	})
	return nil
}

// WaitCode waits for the shell to exit and returns its exit code.
func (s *Session) WaitCode() int {
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode
}

// DefaultShell returns $SHELL when usable, then bash, then sh.
func DefaultShell() string {
	if sh := os.Getenv("SHELL"); usable(sh) {
		return sh
	}
	for _, sh := range []string{"/bin/bash", "/bin/sh"} {
		if usable(sh) {
			return sh
		}
	}
	return "/bin/sh"
}

func usable(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}
