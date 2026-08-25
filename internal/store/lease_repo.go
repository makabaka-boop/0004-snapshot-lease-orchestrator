package store

import (
	"context"
	"database/sql"
	"time"

	"snapshot-lease/internal/domain"
)

// LeaseRepository persists lease rows.
type LeaseRepository struct {
	db            *sql.DB
	expiredActive []*domain.Lease
}

func NewLeaseRepository(db *sql.DB) *LeaseRepository {
	return &LeaseRepository{db: db}
}

// Create inserts a new lease row.
func (r *LeaseRepository) Create(ctx context.Context, tx *sql.Tx, l *domain.Lease) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO lease (id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.ID, l.SnapshotID, l.IdempotencyKey, l.Owner, l.TTLSeconds, l.Status,
		l.ExpiresAt.Format(time.RFC3339Nano), nil,
		l.CreatedAt.Format(time.RFC3339Nano), l.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

// UpdateStatus transitions a lease to a new status.
func (r *LeaseRepository) UpdateStatus(ctx context.Context, tx *sql.Tx, id, to string, releasedAt *time.Time) error {
	var released interface{}
	if releasedAt != nil {
		released = releasedAt.Format(time.RFC3339Nano)
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE lease SET status = ?, updated_at = ?, released_at = ? WHERE id = ?`,
		to, time.Now().Format(time.RFC3339Nano), released, id)
	return err
}

// UpdateExpiry updates the lease expiry (renewal path).
func (r *LeaseRepository) UpdateExpiry(ctx context.Context, tx *sql.Tx, id string, expiresAt time.Time) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE lease SET expires_at = ?, updated_at = ? WHERE id = ?`,
		expiresAt.Format(time.RFC3339Nano), time.Now().Format(time.RFC3339Nano), id)
	return err
}

// UpdateTTL updates the lease ttl_seconds (renewal path).
func (r *LeaseRepository) UpdateTTL(ctx context.Context, tx *sql.Tx, id string, ttl int) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE lease SET ttl_seconds = ? WHERE id = ?`, ttl, id)
	return err
}

// GetByID fetches a lease by id.
func (r *LeaseRepository) GetByID(ctx context.Context, id string) (*domain.Lease, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at
		FROM lease WHERE id = ?`, id)
	return scanLease(row)
}

// GetByIdempotencyKey fetches a lease by its unique idempotency key.
func (r *LeaseRepository) GetByIdempotencyKey(ctx context.Context, key string) (*domain.Lease, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at
		FROM lease WHERE idempotency_key = ?`, key)
	return scanLease(row)
}

// ListExpiredActive returns active leases whose expiry has passed.
func (r *LeaseRepository) ListExpiredActive(ctx context.Context, now time.Time) ([]*domain.Lease, error) {
	return r.listExpiredActive(ctx, now, r.expiredActive)
}

// ListExpiredActiveInto scans expired active leases into a caller-owned batch.
// The batch's backing storage is reused across scans, but its length is reset
// to zero before scanning so a previously retained result cannot bleed into a
// later scan. Without that reset the same backing slice (still holding the
// previous scan's lease pointers) would be returned even when the query
// matches no rows, causing the caller to reprocess already-reclaimed leases.
func (r *LeaseRepository) ListExpiredActiveInto(ctx context.Context, now time.Time, batch []*domain.Lease) ([]*domain.Lease, error) {
	return r.listExpiredActive(ctx, now, batch)
}

func (r *LeaseRepository) listExpiredActive(ctx context.Context, now time.Time, batch []*domain.Lease) ([]*domain.Lease, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at
		FROM lease WHERE status = 'active' AND expires_at <= ? ORDER BY expires_at`,
		now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := r.selectExpiredBatch(batch)
	out = out[:0] // drop prior scan's pointers without reallocating the backing array
	for rows.Next() {
		l, err := scanLease(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return r.rememberExpiredBatch(out), nil
}

func (r *LeaseRepository) selectExpiredBatch(batch []*domain.Lease) []*domain.Lease {
	if batch != nil {
		return batch
	}
	if r.expiredActive != nil {
		return r.expiredActive
	}
	return make([]*domain.Lease, 0, 16)
}

func (r *LeaseRepository) rememberExpiredBatch(batch []*domain.Lease) []*domain.Lease {
	r.expiredActive = batch
	return batch
}

// ListExpiringWithin returns active leases whose expiry falls between now and
// now+lead, used to drive expiry warning notifications.
func (r *LeaseRepository) ListExpiringWithin(ctx context.Context, now time.Time, lead time.Duration) ([]*domain.Lease, error) {
	if lead <= 0 {
		return nil, nil
	}
	upper := now.Add(lead)
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at
		FROM lease WHERE status = 'active' AND expires_at > ? AND expires_at <= ?
		ORDER BY expires_at`,
		now.Format(time.RFC3339Nano), upper.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Lease
	for rows.Next() {
		l, err := scanLease(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

type leaseScanner interface {
	Scan(dest ...interface{}) error
}

func scanLease(sc leaseScanner) (*domain.Lease, error) {
	var l domain.Lease
	var expiresAt, createdAt, updatedAt string
	var releasedAt sql.NullString
	if err := sc.Scan(&l.ID, &l.SnapshotID, &l.IdempotencyKey, &l.Owner, &l.TTLSeconds, &l.Status,
		&expiresAt, &releasedAt, &createdAt, &updatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	l.ExpiresAt, _ = time.Parse(time.RFC3339Nano, expiresAt)
	l.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	l.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	if releasedAt.Valid {
		t, _ := time.Parse(time.RFC3339Nano, releasedAt.String)
		l.ReleasedAt = &t
	}
	return &l, nil
}
