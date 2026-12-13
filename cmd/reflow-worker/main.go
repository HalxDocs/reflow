// reflow-worker — Temporal worker executing BackfillWorkflow + activities.
//
// Kubernetes note: stateless Deployment; separate image; separate service
// account; readiness/liveness; graceful shutdown stops claiming new batches
// and lets in-flight activities finish or safely abandon; recovery relies on
// Temporal + the idempotent batch protocol, not pod restarts.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"time"

	sdkworker "go.temporal.io/sdk/worker"

	"github.com/HalxDocs/reflow/internal/config"
	"github.com/HalxDocs/reflow/internal/observability"
	"github.com/HalxDocs/reflow/internal/secrets"
	postgresx "github.com/HalxDocs/reflow/internal/storage/postgres"
	temporalx "github.com/HalxDocs/reflow/internal/temporal"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "error", observability.SafeError(err))
		os.Exit(1)
	}
}

func run() error {
	cfg := config.Load()
	logger := observability.NewLogger(os.Stdout, cfg.LogLevel)
	slog.SetDefault(logger)

	if err := cfg.Validate(); err != nil {
		return err
	}
	logger.Info("starting reflow-worker", "config", cfg.SafeSummary())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := postgresx.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if cfg.AutoMigrate {
		if err := postgresx.Migrate(ctx, pool); err != nil {
			return err
		}
	}

	store := postgresx.New(pool)

	temporalClient, err := temporalx.Dial(cfg.TemporalHostPort, cfg.TemporalNamespace)
	if err != nil {
		return err
	}
	defer temporalClient.Close()

	sec := secrets.EnvFileResolver{AllowedFileRoots: cfg.SecretFileRoots}
	metrics := observability.NewRegistry()

	activities := &temporalx.Activities{
		Runs:        store,
		Checkpoints: postgresx.NewCheckpointStore(pool),
		Secrets:     sec,
		Metrics:     metrics,
		Logger:      logger,
	}

	conc := cfg.WorkerMaxConcurrentActivities
	if conc <= 0 {
		conc = 10 // zero-value Configs (tests, embeddings): apply the default
	}
	w := sdkworker.New(temporalClient, cfg.TemporalTaskQueue, sdkworker.Options{
		// Bounded worker concurrency (REFLOW_WORKER_MAX_CONCURRENT_ACTIVITIES);
		// per-job/per-connector/per-destination limits are enforced inside
		// connectors + workflow pacing.
		MaxConcurrentActivityExecutionSize:     conc,
		MaxConcurrentWorkflowTaskExecutionSize: 5,
		WorkerStopTimeout:                      30 * time.Second,
	})
	temporalx.Register(w, activities)

	// Prometheus scrape endpoint: batch/record counters live in this
	// process's registry, so the worker must expose them itself.
	var metricsServer *http.Server
	if cfg.MetricsAddr != "" {
		metricsServer = &http.Server{
			Addr:              cfg.MetricsAddr,
			Handler:           observability.Handler(metrics),
			ReadHeaderTimeout: 5 * time.Second,
		}
		go func() {
			if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("metrics server failed", "error", observability.SafeError(err))
			}
		}()
		logger.Info("metrics listening", "addr", cfg.MetricsAddr)
	}

	logger.Info("worker started", "task_queue", cfg.TemporalTaskQueue, "namespace", cfg.TemporalNamespace)
	// w.Run blocks until interrupt; it installs SIGINT/SIGTERM handling and
	// stops claiming new work; in-flight work is allowed to drain.
	runErr := w.Run(sdkworker.InterruptCh())
	if metricsServer != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = metricsServer.Shutdown(shutdownCtx)
	}
	return runErr
}
