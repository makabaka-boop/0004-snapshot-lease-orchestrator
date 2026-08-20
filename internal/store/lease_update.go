package store

import (
	"context"
	"fmt"
	"strings"

	"snapshot-lease/internal/domain"
)

// List returns leases matching the filter with limit/offset pagination.
// Rows are returned newest-first by created_at.
func (r *LeaseRepository) List(ctx context.Context, f domain.LeaseListFilter) ([]*domain.Lease, error) {
	var conds []string
	var args []interface{}
	if f.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, f.Status)
	}
	if f.Owner != "" {
		conds = append(conds, "owner = ?")
		args = append(args, f.Owner)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	q := fmt.Sprintf(`
		SELECT id, snapshot_id, idempotency_key, owner, ttl_seconds, status,
			expires_at, released_at, created_at, updated_at
		FROM lease %s ORDER BY created_at DESC LIMIT ? OFFSET ?`, where)
	args = append(args, f.Limit, f.Offset)

	rows, err := r.db.QueryContext(ctx, q, args...)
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

// CountActiveByOwner returns the number of active leases held by an owner,
// used to enforce per-tenant concurrency quotas.
func (r *LeaseRepository) CountActiveByOwner(ctx context.Context, owner string) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM lease WHERE owner = ? AND status = ?`,
		owner, domain.LeaseStatusActive).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// CountActive returns the total number of active leases across all tenants.
func (r *LeaseRepository) CountActive(ctx context.Context) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM lease WHERE status = ?`, domain.LeaseStatusActive).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
