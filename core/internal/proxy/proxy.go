// Package proxy embeds Caddy and serves every project domain over local HTTPS.
package proxy

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig"
	_ "github.com/caddyserver/caddy/v2/caddyconfig/httpcaddyfile"
	_ "github.com/caddyserver/caddy/v2/modules/standard"

	"jarvis.local/core/internal/fail"
	"jarvis.local/core/internal/project"
)

// Config is the proxy's own settings, copied from the core config.
type Config struct {
	DataDir      string
	Bind         string
	DomainSuffix string
	HTTPPort     int
	HTTPSPort    int
}

// Status is what the API exposes about the proxy.
type Status struct {
	Enabled   bool   `json:"enabled"`
	OK        bool   `json:"ok"`
	HTTPPort  int    `json:"httpPort"`
	HTTPSPort int    `json:"httpsPort"`
	Error     string `json:"error,omitempty"`
	RootCA    string `json:"rootCa"`
}

// Manager owns the embedded Caddy instance. It is safe for concurrent use.
type Manager struct {
	cfg Config
	log *slog.Logger

	mu        sync.Mutex
	started   bool
	ok        bool
	lastErr   string
	httpPort  int
	httpsPort int
}

// New builds a manager. Ports fall back to 80/443 when unset.
func New(cfg Config, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.New(slog.NewTextHandler(os.Stderr, nil))
	}
	if cfg.Bind == "" {
		cfg.Bind = "127.0.0.1"
	}
	if cfg.HTTPPort <= 0 {
		cfg.HTTPPort = 80
	}
	if cfg.HTTPSPort <= 0 {
		cfg.HTTPSPort = 443
	}
	return &Manager{
		cfg:       cfg,
		log:       log,
		httpPort:  cfg.HTTPPort,
		httpsPort: cfg.HTTPSPort,
	}
}

// Sync rebuilds and reloads the Caddy configuration for the given projects.
func (m *Manager) Sync(projects []project.Project) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	httpPort, httpsPort := m.cfg.HTTPPort, m.cfg.HTTPSPort
	err := m.load(projects, httpPort, httpsPort)
	if err != nil && !m.started && httpPort == 80 && httpsPort == 443 {
		// Binding 80/443 needs privileges or free ports. Fall back once.
		_ = caddy.Stop()
		httpPort, httpsPort = 8080, 8443
		err = m.load(projects, httpPort, httpsPort)
	}
	if err != nil {
		m.ok = false
		m.lastErr = err.Error()
		return err
	}
	m.started = true
	m.ok = true
	m.lastErr = ""
	m.httpPort = httpPort
	m.httpsPort = httpsPort
	return nil
}

func (m *Manager) load(projects []project.Project, httpPort, httpsPort int) error {
	body := buildCaddyfile(m.cfg, projects, httpPort, httpsPort)
	adapter := caddyconfig.GetAdapter("caddyfile")
	if adapter == nil {
		return errors.New("adaptateur Caddyfile indisponible")
	}
	jsonCfg, _, err := adapter.Adapt([]byte(body), nil)
	if err != nil {
		return fmt.Errorf("configuration Caddy invalide: %w", err)
	}
	if err := caddy.Load(jsonCfg, true); err != nil {
		return fmt.Errorf("démarrage Caddy: %w", err)
	}
	return nil
}

// Status returns a consistent snapshot of the proxy state.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Status{
		Enabled:   true,
		OK:        m.ok,
		HTTPPort:  m.httpPort,
		HTTPSPort: m.httpsPort,
		Error:     m.lastErr,
		RootCA:    m.rootCAPath(),
	}
}

// RootCA returns the local authority certificate in PEM form.
func (m *Manager) RootCA() ([]byte, error) {
	b, err := os.ReadFile(m.rootCAPath())
	if err != nil {
		return nil, fail.New(http.StatusNotFound, "ca_missing", "Le certificat local n'est pas encore généré. Démarrez un projet.")
	}
	return b, nil
}

// Close stops Caddy. It does not remove the local authority.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started {
		return nil
	}
	err := caddy.Stop()
	m.started = false
	m.ok = false
	return err
}

func (m *Manager) rootCAPath() string {
	return filepath.Join(m.cfg.DataDir, "caddy", "pki", "authorities", "local", "root.crt")
}
