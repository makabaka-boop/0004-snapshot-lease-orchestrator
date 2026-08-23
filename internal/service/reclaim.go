package service

import (
	"context"
	"database/sql"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/store"
)

// ReclaimExpired marks expired active leases as expired and cleans up snapshots.
// A configured grace period delays expiry beyond the nominal expires_at, giving
// tenants a final window before their snapshot is torn down. It returns the
// count of leases processed.
func (s *Service) ReclaimExpired(ctx context.Context, now time.Time) (int, error) {
	count, _, err := s.ReclaimExpiredWithBatch(ctx, now, s.reclaimBatch)
	return count, err
}

// ReclaimExpiredWithBatch scans and reclaims expired leases using the supplied
// batch, returning it for the next scan. The service also keeps the most recent
// batch for callers that use the simpler ReclaimExpired entry point.
func (s *Service) ReclaimExpiredWithBatch(ctx context.Context, now time.Time, batch []*domain.Lease) (int, []*domain.Lease, error) {
	effectiveNow := now.Add(-s.gracePeriod)
	leases, err := s.store.Lease().ListExpiredActiveInto(ctx, effectiveNow, batch)
	if err != nil {
		return 0, batch, err
	}
	count := 0
	for _, lease := range leases {
		if err := s.reclaimOne(ctx, lease); err != nil {
			// Continue with the next lease even if one fails.
			continue
		}
		count++
	}
	s.reclaimBatch = leases
	return count, leases, nil
}

// RetryFailedReleases delegates retry of failed snapshot deletions to the
// durable outbox, which applies exponential backoff between attempts.
func (s *Service) RetryFailedReleases(ctx context.Context) (int, error) {
	return s.ProcessOutboxDue(ctx, time.Now())
}

func (s *Service) reclaimOne(ctx context.Context, lease *domain.Lease) error {
	snap, err := s.store.Snapshot().GetByID(ctx, lease.SnapshotID)
	if err != nil {
		return err
	}
	src, err := s.store.Source().GetByID(ctx, snap.SourceDatabaseID)
	if err != nil {
		return err
	}
	engine, ok := s.registry.Get(src.Engine)
	if ok {
		_ = engine.Delete(ctx, src, snap.EngineSnapshotRef)
	}
	now := time.Now()
	return store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := s.store.Snapshot().UpdateStatus(ctx, tx, snap.ID, domain.SnapshotStatusReleased, &now); err != nil {
			return err
		}
		if err := s.store.Event().Append(ctx, tx, domain.EntitySnapshot, snap.ID, domain.EventStatusChanged,
			snap.Status, domain.SnapshotStatusReleased, "expired, snapshot cleaned"); err != nil {
			return err
		}
		if err := s.store.Lease().UpdateStatus(ctx, tx, lease.ID, domain.LeaseStatusExpired, &now); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntityLease, lease.ID, domain.EventExpired,
			domain.LeaseStatusActive, domain.LeaseStatusExpired, "lease expired")
	})
}
