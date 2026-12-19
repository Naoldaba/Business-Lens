// Command api is the Business Lens Go core backend.
//
// Phase 0 scope: health/readiness endpoints, config + structured logging,
// and the cross-service smoke call to the Python AI service. Later phases add
// connectors, the SQL safety gate, tenancy, RBAC, and audit (see
// docs/implementation_plan.md).
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/business-lens/business-lens/internal/aiclient"
	"github.com/business-lens/business-lens/internal/config"
	"github.com/business-lens/business-lens/internal/httpx"
	"github.com/business-lens/business-lens/internal/logging"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		// Logger not built yet; fail loudly to stderr.
		panic(err)
	}

	logger := logging.New(cfg.LogLevel, cfg.LogFormat)
	logger.Info("starting api",
		"environment", cfg.Environment,
		"addr", cfg.Addr(),
		"ai_service_url", cfg.AIServiceURL,
	)

	ai := aiclient.New(cfg.AIServiceURL)

	mux := http.NewServeMux()

	// Liveness: the process is up.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Readiness: dependencies this service needs are reachable. Phase 0
	// checks only the AI service; DB/Redis checks are added as those land.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if _, err := ai.Ping(r.Context()); err != nil {
			logger.WarnContext(r.Context(), "readiness: ai service unreachable", "error", err)
			httpx.JSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "degraded",
				"checks": map[string]string{"ai_service": "unreachable"},
			})
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{
			"status": "ready",
			"checks": map[string]string{"ai_service": "ok"},
		})
	})

	// Phase 0 cross-service smoke call: Go -> Python contract in action.
	mux.HandleFunc("GET /v1/smoke", func(w http.ResponseWriter, r *http.Request) {
		res, err := ai.Ping(r.Context())
		if err != nil {
			logger.ErrorContext(r.Context(), "smoke call failed", "error", err)
			httpx.JSON(w, http.StatusBadGateway, map[string]string{
				"error": "ai service unreachable",
			})
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{
			"go_api":     "ok",
			"ai_service": res,
		})
	})

	handler := httpx.Middleware(logger)(mux)

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Graceful shutdown on SIGINT/SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	logger.Info("stopped")
}
