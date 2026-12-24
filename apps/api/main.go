// Command api is the Business Lens Go core backend.
//
// Phase 0 scope: health/readiness endpoints, config + structured logging,
// and the cross-service smoke call to the Python AI service. Phase 1 adds
// tenancy, authentication, RBAC, and audit (see docs/implementation_plan.md).
// Later phases add connectors and the SQL safety gate.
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
	"github.com/business-lens/business-lens/internal/server"
	"github.com/business-lens/business-lens/internal/store"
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
		"ai_grpc_addr", cfg.AIGRPCAddr,
	)

	ai, err := aiclient.New(cfg.AIGRPCAddr, aiclient.Options{
		TLS:   cfg.AIGRPCTLS,
		Token: cfg.AISharedSecret,
	})
	if err != nil {
		logger.Error("ai client init failed", "error", err)
		os.Exit(1)
	}
	defer ai.Close()

	// Application database. Phase 1 requires it; fail fast if it is misconfigured.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer st.Close()

	api := server.New(st, logger, cfg, ai)

	// Phase 8: the in-process scheduler evaluates due KPI alerts and generates
	// weekly summaries. It stops with ctx on shutdown.
	if cfg.SchedulerEnabled {
		api.StartScheduler(ctx)
	}

	mux := http.NewServeMux()

	// Liveness: the process is up.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Readiness: dependencies this service needs are reachable — the database
	// and the AI service.
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		checks := map[string]string{"database": "ok", "ai_service": "ok"}
		ready := true
		if err := st.Ping(r.Context()); err != nil {
			logger.WarnContext(r.Context(), "readiness: database unreachable", "error", err)
			checks["database"] = "unreachable"
			ready = false
		}
		if _, err := ai.Ping(r.Context()); err != nil {
			logger.WarnContext(r.Context(), "readiness: ai service unreachable", "error", err)
			checks["ai_service"] = "unreachable"
			ready = false
		}
		if !ready {
			httpx.JSON(w, http.StatusServiceUnavailable, map[string]any{"status": "degraded", "checks": checks})
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"status": "ready", "checks": checks})
	})

	// Cross-service smoke call: Go -> Python contract in action.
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

	// Phase 1 API: auth, admin (members/roles/org), and audit.
	mux.Handle("/v1/", api.Routes())

	handler := httpx.Middleware(logger)(mux)

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Graceful shutdown on SIGINT/SIGTERM (ctx/stop created above).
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
