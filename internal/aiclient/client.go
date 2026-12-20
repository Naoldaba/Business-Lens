// Package aiclient is the Go backend's gRPC client for the Python AI service.
//
// It implements the Go <-> Python contract in proto/businesslens/v1/ai.proto.
// Phase 0/1 exercise only Ping (the cross-service smoke call and readiness
// probe); Phase 4 adds the analysis RPCs.
package aiclient

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/business-lens/business-lens/internal/logging"
	aiv1 "github.com/business-lens/business-lens/proto/gen/go/businesslens/v1"
)

// correlationMetadataKey carries the request correlation id across the gRPC
// boundary, mirroring the HTTP X-Correlation-ID header (spec §9).
const correlationMetadataKey = "x-correlation-id"

// Client talks to the Python AI service over gRPC.
type Client struct {
	conn *grpc.ClientConn
	svc  aiv1.AIServiceClient
}

// New returns a Client for the AI service at addr (host:port). The underlying
// connection is lazy, so this does not fail when the AI service is down —
// calls do.
func New(addr string) (*Client, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("aiclient: dial %q: %w", addr, err)
	}
	return &Client{conn: conn, svc: aiv1.NewAIServiceClient(conn)}, nil
}

// Close releases the gRPC connection.
func (c *Client) Close() error { return c.conn.Close() }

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
	if cid := logging.CorrelationID(ctx); cid != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, correlationMetadataKey, cid)
	}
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
