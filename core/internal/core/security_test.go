package core_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"jarvis.local/core/internal/project"
)

func TestRESTTokenOnlyInAuthorizationHeader(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()

	for _, path := range []string{"/api/projects", "/api/modules/hello/ping", "/api/modules/databases/connections"} {
		res := do(t, http.MethodGet, srv.URL+path+"?token="+token, "", nil)
		if res.StatusCode != 401 {
			t.Fatalf("%s avec ?token= : %d %s", path, res.StatusCode, res.Body)
		}
		res = do(t, http.MethodGet, srv.URL+path, token, nil)
		if res.StatusCode != 200 {
			t.Fatalf("%s avec Bearer : %d %s", path, res.StatusCode, res.Body)
		}
	}
}

func TestModuleRoutesBearerOnly(t *testing.T) {
	app, srv := newServer(t)
	token := app.Token()
	path := srv.URL + "/api/modules/databases/connections"

	res := do(t, http.MethodGet, path+"?token="+token, "", nil)
	if res.StatusCode != 401 {
		t.Fatalf("module avec ?token= : %d %s", res.StatusCode, res.Body)
	}
	res = do(t, http.MethodGet, path, token, nil)
	if res.StatusCode != 200 {
		t.Fatalf("module avec Bearer : %d %s", res.StatusCode, res.Body)
	}
	// Le contrat existant du module renvoie un tableau de connexions (et non
	// un objet enveloppe) ; ce test vérifie l'accès Bearer et l'absence de secret.
	if got := strings.TrimSpace(string(res.Body)); got != `[]` {
		t.Fatalf("liste vide inattendue : %s", got)
	}

	res = do(t, http.MethodPost, path, token, map[string]any{
		"name": "pg", "engine": "postgres", "host": "127.0.0.1", "port": 5432,
		"user": "jarvis", "password": "hunter2", "database": "app",
	})
	if res.StatusCode != 201 {
		t.Fatalf("création de connexion : %d %s", res.StatusCode, res.Body)
	}
	if strings.Contains(string(res.Body), "hunter2") || strings.Contains(string(res.Body), "password") {
		t.Fatalf("secret exposé dans la réponse : %s", res.Body)
	}
}

func TestNoCORSDeclaration(t *testing.T) {
	app, srv := newServer(t)
	for _, path := range []string{"/api/health", "/api/projects"} {
		req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", "https://evil.example")
		if path == "/api/projects" {
			req.Header.Set("Authorization", "Bearer "+app.Token())
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if got := res.Header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("%s a déclaré CORS : %q", path, got)
		}
	}
}

func TestWebSocketOriginVerification(t *testing.T) {
	app, srv := newServer(t)
	res := do(t, http.MethodPost, srv.URL+"/api/projects", app.Token(), map[string]any{
		"dir": t.TempDir(), "name": "WS", "type": "other", "command": "echo hi",
	})
	if res.StatusCode != 201 {
		t.Fatalf("create %d %s", res.StatusCode, res.Body)
	}
	var p project.View
	decode(t, res, &p)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := strings.Replace(srv.URL, "http", "ws", 1)
	token := app.Token()
	routes := []string{"/api/events?token=" + token, "/api/projects/" + p.ID + "/terminal?token=" + token}

	foreign := http.Header{"Origin": {"https://evil.example"}}
	for _, route := range routes {
		if _, _, err := websocket.Dial(ctx, wsURL+route, &websocket.DialOptions{HTTPHeader: foreign}); err == nil {
			t.Fatalf("origine étrangère acceptée sur %s", route)
		}
	}

	// Le navigateur envoie l'origine de la page ; les clients sans navigateur
	// n'envoient aucun Origin. Les deux doivent rester acceptés.
	for _, opts := range []*websocket.DialOptions{
		nil,
		{HTTPHeader: http.Header{"Origin": {srv.URL}}},
	} {
		conn, _, err := websocket.Dial(ctx, wsURL+routes[0], opts)
		if err != nil {
			t.Fatalf("connexion même origine refusée : %v", err)
		}
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}
}
