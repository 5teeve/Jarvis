package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"jarvis.local/core/internal/project"
)

func TestBuildCaddyfile(t *testing.T) {
	cfg := Config{DataDir: "/data", Bind: "127.0.0.1", HTTPPort: 8080, HTTPSPort: 8443, DomainSuffix: "mg"}
	projects := []project.Project{
		{Domain: "alpha.mg", Port: 8001},
		{Domain: "beta.mg", Port: 8002},
		{Domain: "bad domain", Port: 8003},
	}
	body := buildCaddyfile(cfg, projects, 8080, 8443)
	for _, want := range []string{"admin off", "skip_install_trust", "local_certs", "https_port 8443", "bind 127.0.0.1", "reverse_proxy 127.0.0.1:8001", "https://alpha.mg", "https://beta.mg"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in\n%s", want, body)
		}
	}
	if strings.Contains(body, "bad domain") {
		t.Fatal("invalid domain must be skipped")
	}
}

func TestBuildCaddyfileRejectsForeignSuffix(t *testing.T) {
	cfg := Config{DataDir: "/data", Bind: "127.0.0.1", HTTPPort: 8080, HTTPSPort: 8443, DomainSuffix: "mg"}
	projects := []project.Project{
		{Domain: "foo.com", Port: 8001},
		{Domain: "ok.mg", Port: 8002},
	}
	body := buildCaddyfile(cfg, projects, 8080, 8443)
	if strings.Contains(body, "https://foo.com") || strings.Contains(body, ".com") {
		t.Fatalf("domaine étranger rendu dans le Caddyfile :\n%s", body)
	}
	if !strings.Contains(body, "https://ok.mg") {
		t.Fatalf("domaine conforme manquant :\n%s", body)
	}
}

func TestRootCAMissing(t *testing.T) {
	m := New(Config{DataDir: t.TempDir(), Bind: "127.0.0.1", DomainSuffix: "mg"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer m.Close()
	if _, err := m.RootCA(); err == nil {
		t.Fatal("expected missing CA error")
	}
	if !strings.Contains(m.Status().RootCA, "root.crt") {
		t.Fatalf("status %+v", m.Status())
	}
}

func TestCaddyProxiesHTTPS(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "backend-ok")
	}))
	defer backend.Close()
	backendPort := backend.Listener.Addr().(*net.TCPAddr).Port

	httpPort := freePort(t)
	httpsPort := freePort(t)
	m := New(Config{DataDir: t.TempDir(), Bind: "127.0.0.1", DomainSuffix: "test", HTTPPort: httpPort, HTTPSPort: httpsPort}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer m.Close()
	if err := m.Sync([]project.Project{{Domain: "demo.test", Port: backendPort}}); err != nil {
		t.Fatal(err)
	}
	ca, err := m.RootCA()
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("invalid CA")
	}
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "demo.test"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, fmt.Sprintf("127.0.0.1:%d", httpsPort))
		},
	}}
	deadline := time.Now().Add(8 * time.Second)
	for {
		res, err := client.Get("https://demo.test/")
		if err == nil {
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(body) != "backend-ok" {
				t.Fatalf("body %q", body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("proxy not ready: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st := m.Status(); !st.OK || st.HTTPSPort != httpsPort {
		t.Fatalf("status %+v", st)
	}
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

func TestMain(m *testing.M) {
	os.Exit(m.Run())
}
