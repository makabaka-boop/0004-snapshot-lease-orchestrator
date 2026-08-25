package service

import (
	"context"
	"fmt"

	"snapshot-lease/internal/domain"
)

// ListResult contains one page of leases and their snapshots.
type ListResult struct {
	Leases    []*domain.Lease
	Snapshots []*domain.Snapshot
}

// ListLeases returns a page of leases matching the filter. For each lease the
// associated snapshot is resolved so callers can render a summary.
func (s *Service) ListLeases(ctx context.Context, f domain.LeaseListFilter) (*ListResult, error) {
	if f.Status != "" && !validLeaseStatus(f.Status) {
		return nil, fmt.Errorf("%w: unsupported status filter %q", domain.ErrInvalidArgument, f.Status)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = s.defaultPageSize
	}
	if limit > s.maxPageSize {
		limit = s.maxPageSize
	}
	if f.Offset < 0 {
		return nil, fmt.Errorf("%w: offset must be non-negative", domain.ErrInvalidArgument)
	}
	f.Limit = limit

	leases, err := s.store.Lease().List(ctx, f)
	if err != nil {
		return nil, err
	}
	snapshots := make([]*domain.Snapshot, 0, len(leases))
	for _, l := range leases {
		snap, err := s.store.Snapshot().GetByID(ctx, l.SnapshotID)
		if err != nil {
			// A snapshot should always exist (FK); surface the inconsistency.
			return nil, err
		}
		snapshots = append(snapshots, snap)
	}
	return &ListResult{Leases: leases, Snapshots: snapshots}, nil
}

func validLeaseStatus(s string) bool {
	switch s {
	case domain.LeaseStatusActive, domain.LeaseStatusReleased, domain.LeaseStatusExpired:
		return true
	}
	return false
}
