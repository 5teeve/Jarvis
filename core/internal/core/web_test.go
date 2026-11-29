package core_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestUIRoutes(t *testing.T) {
	_, srv := newServer(t)
	res := do(t, http.MethodGet, srv.URL+"/", "", nil)
	if res.StatusCode != 200 || !strings.Contains(string(res.Body), "Jarvis") {
		t.Fatalf("ui %d %q", res.StatusCode, res.Body)
	}
	res = do(t, http.MethodGet, srv.URL+"/api/inconnue", "", nil)
	if res.StatusCode != 404 || !strings.Contains(string(res.Body), "not_found") {
		t.Fatalf("api inconnue %d %q", res.StatusCode, res.Body)
	}
}
