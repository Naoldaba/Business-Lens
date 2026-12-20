// Package config loads service configuration from the environment.
//
// Phase 0 keeps this deliberately small: environment variables with sane
// defaults. Later phases add validation and a secret-store backend (see
// docs/implementation_plan.md, "Secrets").
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

// LoadDotenv loads environment variables from a .env file into the process
// environment, so configuration lives in .env rather than being hardcoded.
// Values already set in the real environment win (godotenv does not override
// them), and a missing .env is not an error — in Docker and CI the environment
// is populated directly. It looks for .env in the working directory and walks up
// a few parents so it works whether a service is run from the repo root or its
// own app directory.
func LoadDotenv() {
	candidates := []string{".env", "../.env", "../../.env"}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			_ = godotenv.Load(path)
			return
		}
	}
}

// Config holds runtime configuration for the Go core backend.
type Config struct {
	Environment string // development | staging | production
	Host        string
	Port        int
	LogLevel    string // debug | info | warn | error
	LogFormat   string // json | text
	AIGRPCAddr  string // host:port of the Python AI service's gRPC endpoint

	DatabaseURL string
	RedisURL    string

	// SessionTTL is how long a login session stays valid.
	SessionTTL time.Duration
	// InvitationTTL is how long an invitation token stays valid.
	InvitationTTL time.Duration
}

// Load reads configuration from a .env file (if present) and the environment,
// applying defaults for anything unset.
func Load() (Config, error) {
	LoadDotenv()

	port, err := envInt("API_PORT", 8080)
	if err != nil {
		return Config{}, err
	}
	sessionHours, err := envInt("SESSION_TTL_HOURS", 720) // 30 days
	if err != nil {
		return Config{}, err
	}
	inviteHours, err := envInt("INVITATION_TTL_HOURS", 168) // 7 days
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		Environment:   env("ENVIRONMENT", "development"),
		Host:          env("API_HOST", "0.0.0.0"),
		Port:          port,
		LogLevel:      env("LOG_LEVEL", "info"),
		LogFormat:     env("LOG_FORMAT", "json"),
		AIGRPCAddr:    env("AI_GRPC_ADDR", "localhost:9001"),
		DatabaseURL:   env("DATABASE_URL", ""),
		RedisURL:      env("REDIS_URL", ""),
		SessionTTL:    time.Duration(sessionHours) * time.Hour,
		InvitationTTL: time.Duration(inviteHours) * time.Hour,
	}
	return cfg, nil
}

// Addr returns the host:port the HTTP server should bind to.
func (c Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// IsProduction reports whether the service runs in a production environment,
// used to decide cookie security attributes.
func (c Config) IsProduction() bool { return c.Environment == "production" }

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be an integer: %w", key, err)
	}
	return n, nil
}
