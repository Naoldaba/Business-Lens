package objectstore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// s3Store is the S3-compatible backend: one adapter for AWS S3, MinIO, R2, GCS,
// and B2. It talks raw S3 HTTP with the SigV4 signer above, so it carries no
// provider SDK.
type s3Store struct {
	cfg    Config
	scheme string
	host   string // endpoint host (without bucket)
	sign   signer
	http   *http.Client
}

func newS3Store(cfg Config) (Store, error) {
	u, err := url.Parse(cfg.Endpoint)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("objectstore: invalid S3 endpoint %q: %w", cfg.Endpoint, err)
	}
	return &s3Store{
		cfg:    cfg,
		scheme: u.Scheme,
		host:   u.Host,
		sign:   signer{region: cfg.Region, accessKey: cfg.AccessKey, secretKey: cfg.SecretKey},
		http:   &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (s *s3Store) Provider() string { return "s3" }
func (s *s3Store) Enabled() bool    { return true }

// locate resolves a key to (request host, decoded path, canonical encoded URI)
// for either path-style or virtual-hosted addressing.
func (s *s3Store) locate(key string) (host, path, canonicalURI string) {
	key = cleanKey(key)
	if s.cfg.PathStyle {
		host = s.host
		path = "/" + s.cfg.Bucket + "/" + key
	} else {
		host = s.cfg.Bucket + "." + s.host
		path = "/" + key
	}
	canonicalURI = awsURIEncode(path, false)
	return host, path, canonicalURI
}

func (s *s3Store) request(ctx context.Context, method, key string, body io.Reader) (*http.Request, string, error) {
	host, path, canonicalURI := s.locate(key)
	u := &url.URL{Scheme: s.scheme, Host: host, Path: path}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, "", err
	}
	req.URL.Host = host
	req.Host = host
	return req, canonicalURI, nil
}

func (s *s3Store) Put(ctx context.Context, in PutInput) error {
	// Buffer the body so we can set Content-Length and sign the real payload hash
	// — the most compatible mode across providers. Artifacts (exports, reports)
	// are modest in size; stream-chunked upload is a later optimization.
	data, err := io.ReadAll(in.Body)
	if err != nil {
		return fmt.Errorf("objectstore: read body: %w", err)
	}
	req, canonicalURI, err := s.request(ctx, http.MethodPut, in.Key, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.ContentLength = int64(len(data))
	if in.ContentType != "" {
		req.Header.Set("Content-Type", in.ContentType)
	}
	s.sign.signHeaders(req, canonicalURI, sha256Hex(data), time.Now())

	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("objectstore: put: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return s.httpError("put", resp)
	}
	return nil
}

func (s *s3Store) Get(ctx context.Context, key string) (*Object, error) {
	req, canonicalURI, err := s.request(ctx, http.MethodGet, key, nil)
	if err != nil {
		return nil, err
	}
	s.sign.signHeaders(req, canonicalURI, emptyPayloadSHA, time.Now())

	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("objectstore: get: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, ErrNotFound
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, s.httpError("get", resp)
	}
	return &Object{
		Body:        resp.Body,
		ContentType: resp.Header.Get("Content-Type"),
		Size:        resp.ContentLength,
	}, nil
}

func (s *s3Store) Delete(ctx context.Context, key string) error {
	req, canonicalURI, err := s.request(ctx, http.MethodDelete, key, nil)
	if err != nil {
		return err
	}
	s.sign.signHeaders(req, canonicalURI, emptyPayloadSHA, time.Now())

	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("objectstore: delete: %w", err)
	}
	defer resp.Body.Close()
	// S3 returns 204 for a successful delete and treats deleting a missing key as
	// success (404 is tolerated for providers that return it).
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotFound {
		return s.httpError("delete", resp)
	}
	return nil
}

func (s *s3Store) Presign(_ context.Context, key string, expiry time.Duration) (string, error) {
	host, _, canonicalURI := s.locate(key)
	return s.sign.presign(http.MethodGet, s.scheme, host, canonicalURI, expiry, time.Now()), nil
}

func (s *s3Store) httpError(op string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("objectstore: %s failed (%d): %s", op, resp.StatusCode, msg)
}
