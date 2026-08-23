package store

import (
	"context"
	"database/sql"
	"time"

	"snapshot-lease/internal/domain"
)

// SnapshotRepository persists snapshot rows.
type SnapshotRepository struct {
	db *sql.DB
}

func NewSnapshotRepository(db *sql.DB) *SnapshotRepository {
	return &SnapshotRepository{db: db}
}

// Create inserts a new snapshot row within the given transaction scope.
func (r *SnapshotRepository) Create(ctx context.Context, tx *sql.Tx, s *domain.Snapshot) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO snapshot (id, source_database_id, resource_type, engine_snapshot_ref,
			connection_string, status, retry_count, created_at, updated_at, released_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.SourceDatabaseID, s.ResourceType, s.EngineSnapshotRef, s.ConnectionString,
		s.Status, s.RetryCount, s.CreatedAt.Format(time.RFC3339Nano), s.UpdatedAt.Format(time.RFC3339Nano), nil)
	return err
}

// UpdateStatus atomically transitions a snapshot to a new status, incrementing
// retry_count when transitioning into failed. The change event is recorded by
// the caller within the same transaction.
func (r *SnapshotRepository) UpdateStatus(ctx context.Context, tx *sql.Tx, id, to string, releasedAt *time.Time) error {
	var released interface{}
	if releasedAt != nil {
		released = releasedAt.Format(time.RFC3339Nano)
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE snapshot SET status = ?, updated_at = ?, released_at = ?,
			retry_count = retry_count + CASE WHEN ? = 'failed' THEN 1 ELSE 0 END
		WHERE id = ?`,
		to, time.Now().Format(time.RFC3339Nano), released, to, id)
	return err
}

// SetReady finalizes connection string and marks the snapshot ready.
func (r *SnapshotRepository) SetReady(ctx context.Context, tx *sql.Tx, id, connStr string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE snapshot SET status = 'ready', connection_string = ?, updated_at = ? WHERE id = ?`,
		connStr, time.Now().Format(time.RFC3339Nano), id)
	return err
}

// GetByID fetches a snapshot by id.
func (r *SnapshotRepository) GetByID(ctx context.Context, id string) (*domain.Snapshot, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, source_database_id, resource_type, engine_snapshot_ref, connection_string,
			status, retry_count, created_at, updated_at, released_at
		FROM snapshot WHERE id = ?`, id)
	return scanSnapshot(row)
}

// ListByStatus returns snapshots in the given status for the reclaimer.
func (r *SnapshotRepository) ListByStatus(ctx context.Context, status string) ([]*domain.Snapshot, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, source_database_id, resource_type, engine_snapshot_ref, connection_string,
			status, retry_count, created_at, updated_at, released_at
		FROM snapshot WHERE status = ? ORDER BY created_at`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Snapshot
	for rows.Next() {
		s, err := scanSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanSnapshot(sc rowScanner) (*domain.Snapshot, error) {
	var s domain.Snapshot
	var createdAt, updatedAt string
	var releasedAt sql.NullString
	if err := sc.Scan(&s.ID, &s.SourceDatabaseID, &s.ResourceType, &s.EngineSnapshotRef, &s.ConnectionString,
		&s.Status, &s.RetryCount, &createdAt, &updatedAt, &releasedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	s.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	if releasedAt.Valid {
		t, _ := time.Parse(time.RFC3339Nano, releasedAt.String)
		s.ReleasedAt = &t
	}
	return &s, nil
}
