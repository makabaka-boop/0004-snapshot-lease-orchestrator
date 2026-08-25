package service

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/store"
)

// Renew extends an active lease's expiry. A zero ttl means "keep previous".
func (s *Service) Renew(ctx context.Context, leaseID string, ttlSeconds int) (time.Time, error) {
	lease, err := s.store.Lease().GetByID(ctx, leaseID)
	if err != nil {
		return time.Time{}, err
	}
	if lease.Status != domain.LeaseStatusActive {
		return time.Time{}, fmt.Errorf("%w: lease is not active", domain.ErrConflict)
	}
	if domain.LeaseExpired(lease.ExpiresAt, time.Now()) {
		return time.Time{}, fmt.Errorf("%w: lease already expired", domain.ErrConflict)
	}

	effectiveTTL := lease.TTLSeconds
	if ttlSeconds > 0 {
		if err := s.validateTTL(ttlSeconds); err != nil {
			return time.Time{}, err
		}
		effectiveTTL = ttlSeconds
	} else if ttlSeconds != 0 {
		return time.Time{}, fmt.Errorf("%w: ttl_seconds must be positive", domain.ErrInvalidArgument)
	}

	newExpiry := time.Now().Add(time.Duration(effectiveTTL) * time.Second)
	err = store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := s.store.Lease().UpdateExpiry(ctx, tx, leaseID, newExpiry); err != nil {
			return err
		}
		if err := s.store.Lease().UpdateTTL(ctx, tx, leaseID, effectiveTTL); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntityLease, leaseID, domain.EventRenewed,
			domain.LeaseStatusActive, domain.LeaseStatusActive, fmt.Sprintf("ttl=%d", effectiveTTL))
	})
	if err != nil {
		return time.Time{}, err
	}
	return newExpiry, nil
}

func (s *Service) validateTTL(ttlSeconds int) error {
	if ttlSeconds <= 0 || time.Duration(ttlSeconds)*time.Second < s.minTTL || time.Duration(ttlSeconds)*time.Second > s.maxTTL {
		return fmt.Errorf("%w: ttl_seconds out of range", domain.ErrInvalidArgument)
	}
	return nil
}

// Get returns the lease and its snapshot.
func (s *Service) Get(ctx context.Context, leaseID string) (*domain.Lease, *domain.Snapshot, error) {
	lease, err := s.store.Lease().GetByID(ctx, leaseID)
	if err != nil {
		return nil, nil, err
	}
	snap, err := s.store.Snapshot().GetByID(ctx, lease.SnapshotID)
	if err != nil {
		return nil, nil, err
	}
	return lease, snap, nil
}

// Release triggers snapshot deletion for an active lease. It is idempotent:
// releasing an already released/expired lease returns the current state.
func (s *Service) Release(releaseCtx context.Context, leaseID string) (*domain.Lease, error) {
	lease, err := s.store.Lease().GetByID(releaseCtx, leaseID)
	if err != nil {
		return nil, err
	}
	if lease.Status != domain.LeaseStatusActive {
		// Idempotent repeat-release: return current state.
		return lease, nil
	}
	if err := s.releaseActive(releaseCtx, lease); err != nil {
		return nil, err
	}
	return s.store.Lease().GetByID(releaseCtx, leaseID)
}

// releaseActive performs the actual release: mark snapshot releasing, attempt
// engine delete, then finalize. A delete failure leaves the snapshot in
// releasing/retry for the reclaimer.
func (s *Service) releaseActive(releaseCtx context.Context, lease *domain.Lease) error {
	ctx := releaseCtx
	snap, err := s.store.Snapshot().GetByID(ctx, lease.SnapshotID)
	if err != nil {
		return err
	}
	src, err := s.store.Source().GetByID(ctx, snap.SourceDatabaseID)
	if err != nil {
		return err
	}

	if err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := s.store.Snapshot().UpdateStatus(ctx, tx, snap.ID, domain.SnapshotStatusReleasing, nil); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntitySnapshot, snap.ID, domain.EventStatusChanged,
			domain.SnapshotStatusReady, domain.SnapshotStatusReleasing, "release requested")
	}); err != nil {
		return err
	}

	engine, ok := s.registry.Get(src.Engine)
	if !ok {
		return fmt.Errorf("%w: unsupported engine %s", domain.ErrInvalidArgument, src.Engine)
	}

	deleteCtx, cancelDelete := releaseDeleteContext(releaseCtx)
	if err := engine.Delete(deleteCtx, src, snap.EngineSnapshotRef); err != nil {
		cancelDelete()
		// Delete failed: mark failed for retry AND enqueue a durable outbox
		// entry driving exponential-backoff retries via the reclaimer.
		return s.enqueueReleaseRetry(releaseCtx, lease, snap, src)
	}
	cancelDelete()

	// Finalize on the request context, not the (now canceled) delete context:
	// the cancellation only scopes the engine.Delete call and must not abort
	// the commit that records the released state.
	return s.finalizeReleased(releaseCtx, lease, snap)
}

func releaseDeleteContext(releaseCtx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := releaseCtx.Deadline()
	if !ok || !deadline.After(time.Now()) {
		return releaseCtx, func() {}
	}
	return context.WithCancel(releaseCtx)
}

// enqueueReleaseRetry marks the snapshot failed and persists an outbox entry
// with an initial backoff delay for the next retry attempt.
func (s *Service) enqueueReleaseRetry(ctx context.Context, lease *domain.Lease, snap *domain.Snapshot, src *domain.SourceDatabase) error {
	now := time.Now()
	next := now.Add(s.backoffDelay(0))
	return store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := s.store.Snapshot().UpdateStatus(ctx, tx, snap.ID, domain.SnapshotStatusFailed, nil); err != nil {
			return err
		}
		if err := s.store.Event().Append(ctx, tx, domain.EntitySnapshot, snap.ID, domain.EventStatusChanged,
			domain.SnapshotStatusReleasing, domain.SnapshotStatusFailed, "delete failed, will retry"); err != nil {
			return err
		}
		out := &domain.ReleaseOutbox{
			SnapshotID:    snap.ID,
			LeaseID:       lease.ID,
			SourceID:      src.ID,
			EngineRef:     snap.EngineSnapshotRef,
			Attempts:      0,
			NextAttemptAt: next,
			Status:        domain.OutboxStatusPending,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if err := s.store.Outbox().Create(ctx, tx, out); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntityOutbox, fmt.Sprintf("snap-%s", snap.ID),
			domain.EventStatusChanged, "", domain.OutboxStatusPending, "release retry queued")
	})
}

// finalizeReleased marks both snapshot and lease as released once deletion succeeded.
func (s *Service) finalizeReleased(releaseCtx context.Context, lease *domain.Lease, snap *domain.Snapshot) error {
	ctx := releaseCtx
	now := time.Now()
	return store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := s.store.Snapshot().UpdateStatus(ctx, tx, snap.ID, domain.SnapshotStatusReleased, &now); err != nil {
			return err
		}
		if err := s.store.Event().Append(ctx, tx, domain.EntitySnapshot, snap.ID, domain.EventStatusChanged,
			domain.SnapshotStatusReleasing, domain.SnapshotStatusReleased, "snapshot deleted"); err != nil {
			return err
		}
		if err := s.store.Lease().UpdateStatus(ctx, tx, lease.ID, domain.LeaseStatusReleased, &now); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntityLease, lease.ID, domain.EventReleased,
			domain.LeaseStatusActive, domain.LeaseStatusReleased, "lease released")
	})
}
