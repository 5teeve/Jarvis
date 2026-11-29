package config

import "testing"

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
