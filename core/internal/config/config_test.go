package config

import (
	"io"
	"testing"
)

func TestValidateLoopbackOnly(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.Listen = "0.0.0.0:3777"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected refusal of a public address")
	}
	cfg.Listen = "localhost:3777"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestProxyDefaults(t *testing.T) {
	cfg := Default()
	if !cfg.Proxy || cfg.DomainSuffix != "mg" || cfg.HTTPPort != 80 || cfg.HTTPSPort != 443 || cfg.ProxyBind != "127.0.0.1" {
		t.Fatalf("defaults %+v", cfg)
	}
}

func TestValidateProxyBindLoopback(t *testing.T) {
	cfg := Default()
	cfg.ProxyBind = "0.0.0.0"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected refusal")
	}
	cfg.ProxyBind = "127.0.0.1"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	cfg.Proxy = false
	cfg.ProxyBind = "0.0.0.0"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseProxyFlags(t *testing.T) {
	cfg, err := Parse([]string{"--proxy=false", "--domain-suffix", "local", "--http-port", "8080", "--https-port", "8443", "--proxy-bind", "localhost"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Proxy || cfg.DomainSuffix != "local" || cfg.HTTPPort != 8080 || cfg.HTTPSPort != 8443 || cfg.ProxyBind != "localhost" {
		t.Fatalf("got %+v", cfg)
	}
}
