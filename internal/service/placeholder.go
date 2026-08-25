package service

import (
	"context"
	"fmt"

	"snapshot-lease/internal/domain"
)

// enforceQuota rejects acquisition when the owner already holds the maximum
// number of concurrent active leases, protecting the resource pool from a
// single tenant exhausting all available snapshots.
func (s *Service) enforceQuota(ctx context.Context, owner string) error {
	n, err := s.store.Lease().CountActiveByOwner(ctx, owner)
	if err != nil {
		return err
	}
	if n >= s.maxLeasesPerOwner {
		s.metrics.Inc("quota_rejections")
		return fmt.Errorf("%w: owner %s holds %d active leases", domain.ErrQuotaExceeded, owner, n)
	}
	return nil
}
