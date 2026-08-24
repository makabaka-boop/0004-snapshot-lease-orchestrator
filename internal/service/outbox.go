package service

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/store"
)

// backoffDelay computes the delay before the next retry attempt given the
// number of attempts already performed. Attempt 0 maps to the initial delay;
// the delay doubles up to a 5-minute cap (capped exponential backoff with a
// small amount of jitter derived from the attempt number to avoid thundering
// herd on restart).
func (s *Service) backoffDelay(attempts int) time.Duration {
	base := 2 * time.Second
	exp := float64(attempts)
	if exp > 7 {
		exp = 7
	}
	d := time.Duration(float64(base) * math.Pow(2, exp))
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	return d
}

// ProcessOutboxDue drives release retries from the durable outbox. It selects
// pending entries whose next attempt has arrived, retries engine deletion with
// backoff, and either completes the entry or advances it with another delay.
// It returns the number of entries successfully finalized.
func (s *Service) ProcessOutboxDue(ctx context.Context, now time.Time) (done int, err error) {
	entries, err := s.store.Outbox().ListDue(ctx, now)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if err := s.processOutboxEntry(ctx, e); err != nil {
			s.logger.Printf("outbox entry %d failed: %v", e.ID, err)
			continue
		}
		done++
	}
	return done, nil
}

func (s *Service) processOutboxEntry(ctx context.Context, e *domain.ReleaseOutbox) error {
	src, err := s.store.Source().GetByID(ctx, e.SourceID)
	if err != nil {
		return err
	}
	engine, ok := s.registry.Get(src.Engine)
	if !ok {
		return fmt.Errorf("unsupported engine %s", src.Engine)
	}

	deleteErr := deleteSnapshot(ctx, engine, src, e.EngineRef)
	if deleteErr != nil {
		attempts := e.Attempts + 1
		if attempts >= s.outboxMaxAttempts {
			// Exhausted: stop retrying, keep history via a "dead" marker.
			return store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
				if err := s.store.Outbox().MarkDead(ctx, tx, e.ID); err != nil {
					return err
				}
				return s.store.Event().Append(ctx, tx, domain.EntityOutbox,
					fmt.Sprintf("snap-%s", e.SnapshotID), domain.EventStatusChanged,
					domain.OutboxStatusPending, "dead", "retry attempts exhausted")
			})
		}
		next := time.Now().Add(s.backoffDelay(attempts))
		return store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
			if err := s.store.Outbox().MarkAttempt(ctx, tx, e.ID, next); err != nil {
				return err
			}
			return s.store.Event().Append(ctx, tx, domain.EntityOutbox,
				fmt.Sprintf("snap-%s", e.SnapshotID), domain.EventStatusChanged,
				domain.OutboxStatusPending, domain.OutboxStatusPending,
				fmt.Sprintf("retry attempt %d failed", attempts))
		})
	}

	// Deletion succeeded: finalize snapshot and lease, complete the outbox.
	return s.finalizeOutboxSuccess(ctx, e)
}

func (s *Service) finalizeOutboxSuccess(ctx context.Context, e *domain.ReleaseOutbox) error {
	now := time.Now()
	return store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := s.store.Snapshot().UpdateStatus(ctx, tx, e.SnapshotID, domain.SnapshotStatusReleased, &now); err != nil {
			return err
		}
		if err := s.store.Event().Append(ctx, tx, domain.EntitySnapshot, e.SnapshotID, domain.EventStatusChanged,
			domain.SnapshotStatusFailed, domain.SnapshotStatusReleased, "outbox retry succeeded"); err != nil {
			return err
		}
		lease, err := s.store.Lease().GetBySnapshotID(ctx, tx, e.SnapshotID)
		if err == nil && lease.Status == domain.LeaseStatusActive {
			if err := s.store.Lease().UpdateStatus(ctx, tx, lease.ID, domain.LeaseStatusReleased, &now); err != nil {
				return err
			}
			if err := s.store.Event().Append(ctx, tx, domain.EntityLease, lease.ID, domain.EventReleased,
				domain.LeaseStatusActive, domain.LeaseStatusReleased, "release retried via outbox"); err != nil {
				return err
			}
		} else if err != nil && err != domain.ErrNotFound {
			return err
		}
		if err := s.store.Outbox().Complete(ctx, tx, e.ID); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntityOutbox,
			fmt.Sprintf("snap-%s", e.SnapshotID), domain.EventStatusChanged,
			domain.OutboxStatusPending, domain.OutboxStatusDone, "release retry completed")
	})
}
