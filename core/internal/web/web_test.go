package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRootServesHTML(t *testing.T) {
	rr := httptest.NewRecorder()
	Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content-type %q", ct)
	}
	if !strings.Contains(rr.Body.String(), "Jarvis") {
		t.Fatalf("body %q", rr.Body.String())
	}
}

func TestSPAFallback(t *testing.T) {
	rr := httptest.NewRecorder()
	Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/p/p_123", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "Jarvis") {
		t.Fatalf("status %d body %q", rr.Code, rr.Body.String())
	}
}

func TestMissingAssetIs404(t *testing.T) {
	rr := httptest.NewRecorder()
	Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/assets/absent.js", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("status %d", rr.Code)
	}
}
