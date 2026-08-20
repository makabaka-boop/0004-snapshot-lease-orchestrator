package store

import (
	"context"
	"database/sql"
	"time"

	"snapshot-lease/internal/domain"
)

// OutboxRepository persists release-retry outbox entries.
type OutboxRepository struct {
	db *sql.DB
}

func NewOutboxRepository(db *sql.DB) *OutboxRepository {
	return &OutboxRepository{db: db}
}

// Create inserts a new outbox entry within a transaction.
func (r *OutboxRepository) Create(ctx context.Context, tx *sql.Tx, o *domain.ReleaseOutbox) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO release_outbox (snapshot_id, lease_id, source_id, engine_ref,
			attempts, next_attempt_at, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.SnapshotID, o.LeaseID, o.SourceID, o.EngineRef,
		o.Attempts, o.NextAttemptAt.Format(time.RFC3339Nano), o.Status,
		o.CreatedAt.Format(time.RFC3339Nano), o.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	return nil
}

// ListDue returns pending outbox entries whose next attempt has arrived.
func (r *OutboxRepository) ListDue(ctx context.Context, now time.Time) ([]*domain.ReleaseOutbox, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, snapshot_id, lease_id, source_id, engine_ref, attempts,
			next_attempt_at, status, created_at, updated_at
		FROM release_outbox
		WHERE status = ? AND next_attempt_at <= ?
		ORDER BY next_attempt_at`, domain.OutboxStatusPending, now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.ReleaseOutbox
	for rows.Next() {
		o, err := scanOutbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// MarkAttempt increments attempts and advances next_attempt_at within a tx.
func (r *OutboxRepository) MarkAttempt(ctx context.Context, tx *sql.Tx, id int64, nextAttemptAt time.Time) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE release_outbox SET attempts = attempts + 1, next_attempt_at = ?, updated_at = ?
		WHERE id = ?`,
		nextAttemptAt.Format(time.RFC3339Nano), time.Now().Format(time.RFC3339Nano), id)
	return err
}

// Complete marks an outbox entry done after a successful retry.
func (r *OutboxRepository) Complete(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE release_outbox SET status = ?, updated_at = ? WHERE id = ?`,
		domain.OutboxStatusDone, time.Now().Format(time.RFC3339Nano), id)
	return err
}

// MarkDead marks an outbox entry done after exhausting attempts, used to stop
// retries while preserving history.
func (r *OutboxRepository) MarkDead(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE release_outbox SET status = 'dead', updated_at = ? WHERE id = ?`,
		time.Now().Format(time.RFC3339Nano), id)
	return err
}

type outboxScanner interface {
	Scan(dest ...interface{}) error
}

func scanOutbox(sc outboxScanner) (*domain.ReleaseOutbox, error) {
	var o domain.ReleaseOutbox
	var nextAttemptAt, createdAt, updatedAt string
	if err := sc.Scan(&o.ID, &o.SnapshotID, &o.LeaseID, &o.SourceID, &o.EngineRef,
		&o.Attempts, &nextAttemptAt, &o.Status, &createdAt, &updatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	o.NextAttemptAt, _ = time.Parse(time.RFC3339Nano, nextAttemptAt)
	o.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	o.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return &o, nil
}
