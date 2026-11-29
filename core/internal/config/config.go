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
	"time"
)

// Config is everything the core needs to start. The API listens on the
// loopback interface only; opening it to the network is a later step (F6).
type Config struct {
	Listen     string
	DataDir    string
	PortMin    int
	PortMax    int
	StopGrace  time.Duration
	PrintToken bool
	Version    bool
}

// Default returns XDG-style paths and the ports described in the brief.
func Default() Config {
	data := "jarvis-data"
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		data = filepath.Join(home, ".local", "share", "jarvis")
	}
	return Config{
		Listen:    "127.0.0.1:3777",
		DataDir:   data,
		PortMin:   8000,
		PortMax:   8999,
		StopGrace: 5 * time.Second,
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
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if cfg.Version {
		return cfg, nil
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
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
