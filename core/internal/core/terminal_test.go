package core_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"jarvis.local/core/internal/project"
)

func TestTerminalWebSocket(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	res := do(t, http.MethodPost, srv.URL+"/api/projects", token, map[string]any{
		"dir": t.TempDir(), "name": "Terminal", "type": "other", "command": "echo hi",
	})
	if res.StatusCode != 201 {
		t.Fatalf("create %d %s", res.StatusCode, res.Body)
	}
	var p project.View
	decode(t, res, &p)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := strings.Replace(srv.URL, "http", "ws", 1) + "/api/projects/" + p.ID + "/terminal?token=" + token
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"input","data":"printf 'terminal-%s\\n' ok\n"}`)); err != nil {
		t.Fatal(err)
	}
	var acc []byte
	for {
		typ, msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("lecture terminal: %v (reçu %q)", err, acc)
		}
		if typ == websocket.MessageBinary {
			acc = append(acc, msg...)
			if bytes.Contains(acc, []byte("terminal-ok")) {
				break
			}
		}
	}
}
