package reclaimer

import (
	"context"
	"log"
	"time"

	"snapshot-lease/internal/service"
)

// Reclaimer periodically scans for expired leases and failed release retries.
type Reclaimer struct {
	svc      *service.Service
	interval time.Duration
	logger   *log.Logger
}

// New constructs a background reclaimer.
func New(svc *service.Service, interval time.Duration, logger *log.Logger) *Reclaimer {
	return &Reclaimer{svc: svc, interval: interval, logger: logger}
}

// Run blocks until the context is cancelled, ticking at the configured interval.
func (r *Reclaimer) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := r.tick(ctx); err != nil {
				r.logger.Printf("reclaimer tick error: %v", err)
			}
		}
	}
}

func (r *Reclaimer) tick(ctx context.Context) error {
	now := time.Now()
	r.svc.ReportActiveGauge(ctx)
	warned, err := r.svc.SendExpiryWarnings(ctx, now)
	if err != nil {
		return err
	}
	if warned.Candidates > 0 {
		r.logger.Printf("reclaimer: expiry warnings delivered=%d candidates=%d", warned.Delivered, warned.Candidates)
	}
	expired, err := r.svc.ReclaimExpired(ctx, now)
	if err != nil {
		return err
	}
	retried, err := r.svc.RetryFailedReleases(ctx)
	if err != nil {
		return err
	}
	if expired > 0 || retried > 0 {
		r.logger.Printf("reclaimer: expired=%d retried=%d", expired, retried)
	}
	return nil
}
