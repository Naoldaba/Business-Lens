// Package objectstore is Business Lens's provider-agnostic object-storage layer
// (spec §3.C exports, §3.G report artifacts; CLAUDE.md "Object store: S3-compatible").
//
// It is deliberately written against the S3 HTTP API, so a single adapter serves
// every S3-compatible provider — Amazon S3, MinIO, Cloudflare R2, Google Cloud
// Storage (S3 interop), Backblaze B2 — by configuration alone (endpoint,
// credentials, bucket, path-style). Swapping providers is an env change, not a
// code change, mirroring how the LLM layer (provider-abstracted) and the data
// connectors are already structured.
//
// Providers that are NOT S3-compatible (e.g. Cloudinary, which has its own API)
// would implement this same Store interface in their own adapter — the interface
// is the contract, the S3 client is one implementation of it.
//
// The signer is a compact, dependency-free AWS Signature V4 (stdlib crypto only),
// so adding object storage pulls in no new modules and no Go-toolchain bump.
package objectstore

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
)

// ErrDisabled is returned by every method of the disabled store — the one New
// returns when object storage is not configured. Callers treat it as "no object
// store available" and degrade gracefully (the app runs without one).
var ErrDisabled = errors.New("objectstore: not configured")

// ErrNotFound is returned by Get when the key does not exist.
var ErrNotFound = errors.New("objectstore: object not found")

// Object is a retrieved object: its body (which the caller must Close), content
// type, and size in bytes (−1 when the provider did not report it).
type Object struct {
	Body        io.ReadCloser
	ContentType string
	Size        int64
}

// PutInput describes an object to store.
type PutInput struct {
	Key         string
	Body        io.Reader
	ContentType string
}

// Store is the provider-agnostic contract. Every method is tenant-oblivious: the
// caller is responsible for namespacing keys per organization (e.g.
// "orgs/<org_id>/exports/<id>.csv"), just as every query is tenant-scoped.
type Store interface {
	// Put uploads an object, overwriting any existing object at the key.
	Put(ctx context.Context, in PutInput) error
	// Get retrieves an object; the caller closes Object.Body.
	Get(ctx context.Context, key string) (*Object, error)
	// Delete removes an object; deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// Presign returns a time-limited URL granting GET access to the key, so a
	// client can download directly from the provider without proxying bytes
	// through the API. expiry is clamped to [1s, 7d] (the S3 maximum).
	Presign(ctx context.Context, key string, expiry time.Duration) (string, error)
	// Provider names the backing provider for display/health ("s3", "disabled").
	Provider() string
	// Enabled reports whether a real backend is configured.
	Enabled() bool
}

// Config is the S3-compatible backend configuration. Endpoint's scheme selects
// TLS. PathStyle must be true for MinIO / R2 / most non-AWS providers and false
// for AWS virtual-hosted buckets.
type Config struct {
	Endpoint  string // e.g. https://s3.amazonaws.com, http://localhost:9000
	Region    string // e.g. us-east-1 (R2 uses "auto")
	AccessKey string
	SecretKey string
	Bucket    string
	PathStyle bool
}

// configured reports whether enough is set to talk to a backend.
func (c Config) configured() bool {
	return c.Endpoint != "" && c.Bucket != "" && c.AccessKey != "" && c.SecretKey != ""
}

// New returns an S3-backed Store when cfg is fully configured, otherwise a
// disabled store whose methods return ErrDisabled. This lets the app boot and run
// without object storage (exports fall back to the client-side path), exactly as
// a nil credential cipher is handled elsewhere.
func New(cfg Config) (Store, error) {
	if !cfg.configured() {
		return disabledStore{}, nil
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	return newS3Store(cfg)
}

// disabledStore is the no-op backend used when nothing is configured.
type disabledStore struct{}

func (disabledStore) Put(context.Context, PutInput) error          { return ErrDisabled }
func (disabledStore) Get(context.Context, string) (*Object, error) { return nil, ErrDisabled }
func (disabledStore) Delete(context.Context, string) error         { return ErrDisabled }
func (disabledStore) Presign(context.Context, string, time.Duration) (string, error) {
	return "", ErrDisabled
}
func (disabledStore) Provider() string { return "disabled" }
func (disabledStore) Enabled() bool    { return false }

// cleanKey trims a leading slash so keys are stored consistently.
func cleanKey(key string) string { return strings.TrimPrefix(key, "/") }
