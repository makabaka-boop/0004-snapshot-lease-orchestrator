package store

import (
	"context"

	"snapshot-lease/internal/domain"
)

// GetBySnapshotIDSync fetches the lease for a snapshot outside a transaction.
func (r *LeaseRepository) GetBySnapshotIDSync(ctx context.Context, snapshotID string) (*domain.Lease, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at
		FROM lease WHERE snapshot_id = ?`, snapshotID)
	return scanLease(row)
}
