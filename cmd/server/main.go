package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"snapshot-lease/internal/config"
	"snapshot-lease/internal/httpapi"
	"snapshot-lease/internal/logging"
	"snapshot-lease/internal/metrics"
	"snapshot-lease/internal/reclaimer"
	"snapshot-lease/internal/service"
	"snapshot-lease/internal/snapshot"
	"snapshot-lease/internal/store"
	"snapshot-lease/internal/store/seed"
)

func main() {
	cfg := config.Load()
	slog := logging.NewStructuredLogger(os.Stderr)
	logger := slog.Stdlib()

	openCtx, openCancel := context.WithTimeout(context.Background(), 10*time.Second)
	st, err := store.Open(openCtx, cfg.DBPath)
	openCancel()
	if err != nil {
		logger.Fatalf("open store: %v", err)
	}
	defer st.Close()

	seedCtx, seedCancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = seed.Seed(seedCtx, st)
	seedCancel()
	if err != nil {
		logger.Fatalf("seed sources: %v", err)
	}

	reg := snapshot.NewRegistry()
	svc := service.NewWithOptions(st, reg, service.Options{
		MinTTL:            cfg.MinTTL,
		MaxTTL:            cfg.MaxTTL,
		DefaultOwner:      cfg.DefaultOwner,
		MaxLeasesPerOwner: cfg.MaxLeasesPerOwner,
		DefaultPageSize:   cfg.DefaultPageSize,
		MaxPageSize:       cfg.MaxPageSize,
		WarningLead:       cfg.ExpiryWarningLead,
		GracePeriod:       cfg.GracePeriod,
		OutboxMaxAttempts: cfg.OutboxMaxAttempts,
		Logger:            logger,
	})
	svc.SetWebhookURL(cfg.WebhookURL)

	mreg := metrics.NewRegistry()
	svc.SetMetrics(mreg)

	recl := reclaimer.New(svc, cfg.ReclaimEvery, logger)

	reclaimCtx, reclaimCancel := context.WithCancel(context.Background())
	defer reclaimCancel()
	go recl.Run(reclaimCtx)

	api := httpapi.NewServer(svc).WithMetrics(metricsHandler(mreg))
	srv := &http.Server{
		Addr:    cfg.Addr,
		Handler: api.Handler(),
	}

	go func() {
		logger.Printf("listening on %s", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Printf("shutdown error: %v", err)
	}
	reclaimCancel()
	logger.Println("shutdown complete")
}

func metricsHandler(r *metrics.Registry) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_ = r.Write(w)
	})
}
