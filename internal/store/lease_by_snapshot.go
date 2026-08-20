package store

import (
	"context"
	"database/sql"

	"snapshot-lease/internal/domain"
)

// GetBySnapshotID fetches the lease attached to a snapshot within a transaction.
func (r *LeaseRepository) GetBySnapshotID(ctx context.Context, tx *sql.Tx, snapshotID string) (*domain.Lease, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at
		FROM lease WHERE snapshot_id = ?`, snapshotID)
	return scanLease(row)
}
