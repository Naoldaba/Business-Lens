package config

import "testing"

func TestLoadDefaults(t *testing.T) {
	t.Setenv("API_PORT", "")
	t.Setenv("ENVIRONMENT", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned error: %v", err)
	}
	if cfg.Port != 8080 {
		t.Errorf("default port = %d, want 8080", cfg.Port)
	}
	if cfg.Environment != "development" {
		t.Errorf("default environment = %q, want development", cfg.Environment)
	}
	if cfg.Addr() != "0.0.0.0:8080" {
		t.Errorf("Addr() = %q, want 0.0.0.0:8080", cfg.Addr())
	}
}

func TestLoadInvalidPort(t *testing.T) {
	t.Setenv("API_PORT", "not-a-number")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for non-integer API_PORT, got nil")
	}
}
