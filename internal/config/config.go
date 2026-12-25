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
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/business-lens/business-lens/internal/secrets"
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
	// AIGRPCTLS dials the AI service over TLS. Required when it is a public
	// endpoint that terminates TLS (e.g. a Render web service on :443); leave
	// false for the local plaintext gRPC on the Docker network.
	AIGRPCTLS bool
	// AISharedSecret, when set, is sent to the AI service as a bearer token so
	// it can authenticate the backend. Set the same value on both services when
	// the AI service is reachable over a public network; leave empty on a
	// private network (the AI service then enforces no token).
	AISharedSecret string

	DatabaseURL string
	RedisURL    string

	// SessionTTL is how long a login session stays valid.
	SessionTTL time.Duration
	// InvitationTTL is how long an invitation token stays valid.
	InvitationTTL time.Duration

	// SchedulerEnabled turns the in-process alert/summary scheduler on (Phase 8).
	// Enabled by default; set SCHEDULER_ENABLED=false to run the API without it
	// (e.g. when a dedicated worker owns scheduling).
	SchedulerEnabled bool
	// SchedulerInterval is how often the scheduler scans for due alerts.
	SchedulerInterval time.Duration

	// DataEncryptionKey is the 32-byte master key (KEK) that wraps data-source
	// credentials at rest (internal/secrets). Supplied as base64 in
	// DATA_ENCRYPTION_KEY. In development an unset key falls back to a fixed,
	// clearly-insecure dev key so the stack runs locally; production requires a
	// real key (Load returns an error if it is missing or malformed).
	DataEncryptionKey []byte

	// Object storage (S3-compatible; see internal/objectstore). Provider-agnostic:
	// the same settings reach AWS S3, MinIO, Cloudflare R2, GCS, or Backblaze B2.
	// When endpoint/bucket/keys are unset the store is disabled and the app runs
	// without object storage. PathStyle must be true for MinIO/R2 and false for
	// AWS virtual-hosted buckets.
	S3Endpoint  string
	S3Region    string
	S3AccessKey string
	S3SecretKey string
	S3Bucket    string
	S3PathStyle bool

	// LLM provider configuration (spec §9, provider-agnostic). The Python AI
	// service owns the provider clients; the Go backend reads the same .env only
	// to know which providers are configured (an API key is present) and which
	// model is active, so the governance model allow-list can be drawn from the
	// providers actually configured rather than typed by hand. The keys are read
	// for presence detection only — the Go plane never calls the LLM directly.
	LLMProvider     string // anthropic | google | openai
	LLMModel        string // the active model id
	AnthropicAPIKey string
	GeminiAPIKey    string
	OpenAIAPIKey    string

	// AppBaseURL is the public origin of the web app (e.g. https://app.example.com),
	// used to build the links in account-lifecycle emails (invitation, password
	// reset, email confirmation). Defaults to the local dev web origin.
	AppBaseURL string

	// SMTP delivers transactional emails (Phase 15). When SMTPHost is empty the
	// backend falls back to a log sender, so the stack runs without email infra
	// in dev. SMTPFrom is the envelope/header From address.
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	SMTPFrom     string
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
	schedSecs, err := envInt("SCHEDULER_INTERVAL_SECONDS", 60)
	if err != nil {
		return Config{}, err
	}
	smtpPort, err := envInt("SMTP_PORT", 587)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		Environment:       env("ENVIRONMENT", "development"),
		Host:              env("API_HOST", "0.0.0.0"),
		Port:              port,
		LogLevel:          env("LOG_LEVEL", "info"),
		LogFormat:         env("LOG_FORMAT", "json"),
		AIGRPCAddr:        env("AI_GRPC_ADDR", "localhost:9001"),
		AIGRPCTLS:         envBool("AI_GRPC_TLS", false),
		AISharedSecret:    env("AI_SHARED_SECRET", ""),
		DatabaseURL:       env("DATABASE_URL", ""),
		RedisURL:          env("REDIS_URL", ""),
		SessionTTL:        time.Duration(sessionHours) * time.Hour,
		InvitationTTL:     time.Duration(inviteHours) * time.Hour,
		SchedulerEnabled:  envBool("SCHEDULER_ENABLED", true),
		SchedulerInterval: time.Duration(schedSecs) * time.Second,
		S3Endpoint:        env("S3_ENDPOINT", ""),
		S3Region:          env("S3_REGION", "us-east-1"),
		S3AccessKey:       env("S3_ACCESS_KEY", ""),
		S3SecretKey:       env("S3_SECRET_KEY", ""),
		S3Bucket:          env("S3_BUCKET", ""),
		// Default to path-style: correct for the dev MinIO and for R2; AWS
		// virtual-hosted deployments set S3_PATH_STYLE=false.
		S3PathStyle:     envBool("S3_PATH_STYLE", true),
		LLMProvider:     env("LLM_PROVIDER", "anthropic"),
		LLMModel:        env("LLM_MODEL", ""),
		AnthropicAPIKey: env("ANTHROPIC_API_KEY", ""),
		GeminiAPIKey:    env("GEMINI_API_KEY", ""),
		OpenAIAPIKey:    env("OPENAI_API_KEY", ""),
		AppBaseURL:      strings.TrimRight(env("APP_BASE_URL", "http://localhost:3000"), "/"),
		SMTPHost:        env("SMTP_HOST", ""),
		SMTPPort:        smtpPort,
		SMTPUsername:    env("SMTP_USERNAME", ""),
		SMTPPassword:    env("SMTP_PASSWORD", ""),
		SMTPFrom:        env("SMTP_FROM", "Business Lens <no-reply@business-lens.local>"),
	}

	key, err := loadEncryptionKey(cfg.IsProduction())
	if err != nil {
		return Config{}, err
	}
	cfg.DataEncryptionKey = key

	return cfg, nil
}

// devEncryptionKey is a fixed 32-byte key used only outside production so local
// development works without configuration. It is intentionally not a secret.
var devEncryptionKey = []byte("business-lens-dev-insecure-key!!") // 32 bytes

// loadEncryptionKey decodes DATA_ENCRYPTION_KEY (base64 of 32 bytes). In
// production it is required; elsewhere it falls back to the dev key.
func loadEncryptionKey(production bool) ([]byte, error) {
	raw := env("DATA_ENCRYPTION_KEY", "")
	if raw == "" {
		if production {
			return nil, fmt.Errorf("config: DATA_ENCRYPTION_KEY is required in production")
		}
		return devEncryptionKey, nil
	}
	key, err := secrets.DecodeKey(raw)
	if err != nil {
		return nil, fmt.Errorf("config: DATA_ENCRYPTION_KEY: %w", err)
	}
	return key, nil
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

func envBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	switch v {
	case "1", "true", "TRUE", "True", "yes", "on":
		return true
	case "0", "false", "FALSE", "False", "no", "off":
		return false
	default:
		return def
	}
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
