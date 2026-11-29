package terminal

import (
	"bytes"
	"os"
	"testing"
	"time"
)

func TestSessionEcho(t *testing.T) {
	s, err := Start(Config{
		Dir:   t.TempDir(),
		Env:   []string{"TERM=xterm-256color", "PATH=/usr/local/bin:/usr/bin:/bin"},
		Shell: "/bin/sh",
		Cols:  80,
		Rows:  24,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, err := s.Write([]byte("echo jarvis-pty\n")); err != nil {
		t.Fatal(err)
	}
	found := make(chan struct{})
	go func() {
		buf := make([]byte, 4096)
		var acc []byte
		for {
			n, err := s.Read(buf)
			if n > 0 {
				acc = append(acc, buf[:n]...)
				if bytes.Contains(acc, []byte("jarvis-pty")) {
					close(found)
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-found:
	case <-time.After(5 * time.Second):
		t.Fatal("le shell n'a pas répondu")
	}

	if err := s.Resize(100, 40); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("exit\n")); err != nil {
		t.Fatal(err)
	}
	codeCh := make(chan int, 1)
	go func() { codeCh <- s.WaitCode() }()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("code de sortie %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("le shell ne s'est pas arrêté")
	}
}

func TestDefaultShell(t *testing.T) {
	shell := DefaultShell()
	if shell == "" {
		t.Fatal("shell vide")
	}
	if _, err := os.Stat(shell); err != nil {
		t.Fatalf("shell %q introuvable : %v", shell, err)
	}
}
