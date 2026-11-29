// Package config holds the core process settings.
package config

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is everything the core needs to start. The API listens on the
// loopback interface only; opening it to the network is a later step (F6).
type Config struct {
	Listen       string
	DataDir      string
	PortMin      int
	PortMax      int
	StopGrace    time.Duration
	PrintToken   bool
	Version      bool
	DomainSuffix string
	HTTPPort     int
	HTTPSPort    int
	Proxy        bool
	ProxyBind    string
}

// Default returns XDG-style paths and the ports described in the brief.
func Default() Config {
	data := "jarvis-data"
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		data = filepath.Join(home, ".local", "share", "jarvis")
	}
	return Config{
		Listen:       "127.0.0.1:3777",
		DataDir:      data,
		PortMin:      8000,
		PortMax:      8999,
		StopGrace:    5 * time.Second,
		DomainSuffix: "mg",
		HTTPPort:     80,
		HTTPSPort:    443,
		Proxy:        true,
		ProxyBind:    "127.0.0.1",
	}
}

// Parse reads flags and environment variables. Flags win over the environment.
func Parse(args []string, out io.Writer) (Config, error) {
	cfg := Default()
	fs := flag.NewFlagSet("jarvis", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&cfg.Listen, "listen", env("JARVIS_LISTEN", cfg.Listen), "adresse d'écoute, boucle locale uniquement")
	fs.StringVar(&cfg.DataDir, "data-dir", env("JARVIS_DATA_DIR", cfg.DataDir), "dossier des données (base, jeton, journaux)")
	fs.IntVar(&cfg.PortMin, "port-min", envInt("JARVIS_PORT_MIN", cfg.PortMin), "premier port attribuable à un projet")
	fs.IntVar(&cfg.PortMax, "port-max", envInt("JARVIS_PORT_MAX", cfg.PortMax), "dernier port attribuable à un projet")
	fs.DurationVar(&cfg.StopGrace, "stop-grace", cfg.StopGrace, "délai avant SIGKILL à l'arrêt d'un projet")
	fs.BoolVar(&cfg.PrintToken, "print-token", false, "afficher le jeton d'API sur la sortie standard")
	fs.BoolVar(&cfg.Version, "version", false, "afficher la version et quitter")
	fs.StringVar(&cfg.DomainSuffix, "domain-suffix", env("JARVIS_DOMAIN_SUFFIX", cfg.DomainSuffix), "suffixe des domaines locaux (défaut mg)")
	fs.IntVar(&cfg.HTTPPort, "http-port", envInt("JARVIS_HTTP_PORT", cfg.HTTPPort), "port HTTP du proxy local")
	fs.IntVar(&cfg.HTTPSPort, "https-port", envInt("JARVIS_HTTPS_PORT", cfg.HTTPSPort), "port HTTPS du proxy local")
	fs.BoolVar(&cfg.Proxy, "proxy", envBool("JARVIS_PROXY", cfg.Proxy), "activer le proxy HTTPS local (Caddy)")
	fs.StringVar(&cfg.ProxyBind, "proxy-bind", env("JARVIS_PROXY_BIND", cfg.ProxyBind), "adresse d'écoute du proxy, boucle locale uniquement")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if cfg.Version {
		return cfg, nil
	}
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) normalize() {
	c.DomainSuffix = strings.TrimPrefix(strings.TrimSpace(c.DomainSuffix), ".")
}

// Validate rejects settings that would weaken the local-only core.
func (c Config) Validate() error {
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil || port == "" {
		return fmt.Errorf("adresse d'écoute invalide %q", c.Listen)
	}
	if portNum, err := strconv.Atoi(port); err != nil || portNum < 1 || portNum > 65535 {
		return fmt.Errorf("port d'écoute invalide %q", port)
	}
	if !loopback(host) {
		return fmt.Errorf("écoute refusée sur %q : l'ouverture au réseau arrive avec l'authentification (F6), pas dans ce cœur", host)
	}
	if c.PortMin < 1 || c.PortMax > 65535 || c.PortMin > c.PortMax {
		return fmt.Errorf("plage de ports invalide (%d-%d)", c.PortMin, c.PortMax)
	}
	if c.StopGrace < 0 {
		return fmt.Errorf("délai d'arrêt négatif")
	}
	if c.DataDir == "" {
		return fmt.Errorf("dossier de données manquant")
	}
	if err := validateSuffix(c.DomainSuffix); err != nil {
		return err
	}
	if c.HTTPPort < 1 || c.HTTPPort > 65535 || c.HTTPSPort < 1 || c.HTTPSPort > 65535 {
		return fmt.Errorf("ports du proxy invalides (%d, %d)", c.HTTPPort, c.HTTPSPort)
	}
	if c.Proxy && !loopback(c.ProxyBind) {
		return fmt.Errorf("proxy refusé sur %q : la boucle locale est obligatoire avant F6", c.ProxyBind)
	}
	return nil
}

func validateSuffix(suffix string) error {
	suffix = strings.TrimPrefix(suffix, ".")
	if suffix == "" || len(suffix) > 100 || strings.HasPrefix(suffix, ".") || strings.HasSuffix(suffix, ".") || strings.HasSuffix(suffix, "-") {
		return fmt.Errorf("suffixe de domaine invalide %q", suffix)
	}
	for _, r := range suffix {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-':
		default:
			return fmt.Errorf("suffixe de domaine invalide %q", suffix)
		}
	}
	if strings.Contains(suffix, "..") {
		return fmt.Errorf("suffixe de domaine invalide %q", suffix)
	}
	return nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}
