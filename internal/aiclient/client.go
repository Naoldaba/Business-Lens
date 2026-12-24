// Package aiclient is the Go backend's gRPC client for the Python AI service.
//
// It implements the Go <-> Python contract in proto/businesslens/v1/ai.proto.
// Phase 0/1 exercise only Ping (the cross-service smoke call and readiness
// probe); Phase 4 adds the analysis RPCs.
package aiclient

import (
	"context"
	"crypto/tls"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/business-lens/business-lens/internal/logging"
	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// correlationMetadataKey carries the request correlation id across the gRPC
// boundary, mirroring the HTTP X-Correlation-ID header (spec §9).
const correlationMetadataKey = "x-correlation-id"

// aiTokenMetadataKey carries the shared-secret token that authenticates the
// backend to the AI service. The AI service enforces it only when it has a
// secret configured, so local/Docker runs without a secret are unaffected.
const aiTokenMetadataKey = "x-ai-token"

// Options configures how the client reaches the AI service.
type Options struct {
	// TLS dials over TLS instead of plaintext. Required when the AI service is
	// a public endpoint that terminates TLS (e.g. a Render web service on
	// :443); leave false for the local plaintext gRPC on the Docker network.
	TLS bool
	// Token, when non-empty, is sent as the x-ai-token metadata header on every
	// RPC so the AI service can authenticate the caller.
	Token string
}

// Generator is the subset of the AI service the backend's analyst depends on.
// Defining it here lets handlers take an interface (so it can be faked in
// tests) while the concrete *Client remains the production implementation.
type Generator interface {
	GenerateQuery(ctx context.Context, req *aiv1.GenerateQueryRequest) (*aiv1.GenerateQueryResponse, error)
	// DetectInsights runs automated insight / anomaly detection (Phase 9) over
	// aggregated governed-metric series; it never receives business rows.
	DetectInsights(ctx context.Context, req *aiv1.DetectInsightsRequest) (*aiv1.DetectInsightsResponse, error)
	// Forecast projects a governed metric's aggregated series forward (Phase 11)
	// with a confidence range and scenarios; it never receives business rows.
	Forecast(ctx context.Context, req *aiv1.ForecastRequest) (*aiv1.ForecastResponse, error)
}

// Client talks to the Python AI service over gRPC.
type Client struct {
	conn  *grpc.ClientConn
	svc   aiv1.AIServiceClient
	token string
}

var _ Generator = (*Client)(nil)

// New returns a Client for the AI service at addr (host:port). The underlying
// connection is lazy, so this does not fail when the AI service is down —
// calls do. opts selects TLS and the shared-secret token (both off/empty by
// default, matching the local plaintext Docker-network setup).
func New(addr string, opts Options) (*Client, error) {
	creds := credentials.TransportCredentials(insecure.NewCredentials())
	if opts.TLS {
		creds = credentials.NewTLS(&tls.Config{})
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(creds))
	if err != nil {
		return nil, fmt.Errorf("aiclient: dial %q: %w", addr, err)
	}
	return &Client{conn: conn, svc: aiv1.NewAIServiceClient(conn), token: opts.Token}, nil
}

// Close releases the gRPC connection.
func (c *Client) Close() error { return c.conn.Close() }

// outgoing attaches the correlation id and (when configured) the shared-secret
// token to the context's outgoing gRPC metadata.
func (c *Client) outgoing(ctx context.Context) context.Context {
	if cid := logging.CorrelationID(ctx); cid != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, correlationMetadataKey, cid)
	}
	if c.token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, aiTokenMetadataKey, c.token)
	}
	return ctx
}

// PingResult is the response from the AI service's Ping RPC.
type PingResult struct {
	Service string `json:"service"`
	Status  string `json:"status"`
	Model   string `json:"model"`
	Mode    string `json:"mode"` // "live" | "stub"
}

// Ping calls the AI service Ping RPC. This proves the Go <-> Python gRPC
// contract works and backs the readiness probe.
func (c *Client) Ping(ctx context.Context) (PingResult, error) {
	ctx = c.outgoing(ctx)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	resp, err := c.svc.Ping(ctx, &aiv1.PingRequest{})
	if err != nil {
		return PingResult{}, fmt.Errorf("aiclient: ping: %w", err)
	}
	return PingResult{
		Service: resp.GetService(),
		Status:  resp.GetStatus(),
		Model:   resp.GetModel(),
		Mode:    resp.GetMode(),
	}, nil
}

// GenerateQuery performs NL→SQL (Phase 4). The Go backend passes schema/metric
// metadata and receives either a clarification or a SQL plan — never business
// rows, which stay in the Go plane. It is exported through the aiv1 message
// types directly so callers can build rich grounding context without a second
// mapping layer; the request is bounded by a 60s timeout.
func (c *Client) GenerateQuery(ctx context.Context, req *aiv1.GenerateQueryRequest) (*aiv1.GenerateQueryResponse, error) {
	ctx = c.outgoing(ctx)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	resp, err := c.svc.GenerateQuery(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aiclient: generate query: %w", err)
	}
	return resp, nil
}

// DetectInsights performs automated insight / anomaly detection (Phase 9). The
// Go backend resolves each governed metric to a bounded, aggregated time series
// and sends only those figures — never business rows. Detection is deterministic
// and fast, so a 30s timeout is ample.
func (c *Client) DetectInsights(ctx context.Context, req *aiv1.DetectInsightsRequest) (*aiv1.DetectInsightsResponse, error) {
	ctx = c.outgoing(ctx)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	resp, err := c.svc.DetectInsights(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aiclient: detect insights: %w", err)
	}
	return resp, nil
}

// Forecast projects a governed metric forward (Phase 11). Like DetectInsights the
// Go backend resolves the metric to a bounded, aggregated time series and sends
// only those figures — never business rows. Forecasting is deterministic and fast,
// so a 30s timeout is ample.
func (c *Client) Forecast(ctx context.Context, req *aiv1.ForecastRequest) (*aiv1.ForecastResponse, error) {
	ctx = c.outgoing(ctx)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	resp, err := c.svc.Forecast(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aiclient: forecast: %w", err)
	}
	return resp, nil
}
