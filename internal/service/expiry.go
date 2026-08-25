package service

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/store"
)

// ExpiryScanResult reports how many leases fell within the warning window and
// how many notifications were successfully delivered.
type ExpiryScanResult struct {
	Candidates int
	Delivered  int
}

// SendExpiryWarnings scans active leases that will expire within the warning
// lead time and posts a webhook notification for each. A WARNED change event
// is written for every delivered (or no-op) notification, within the same
// transaction as the warning acknowledgment.
func (s *Service) SendExpiryWarnings(ctx context.Context, now time.Time) (*ExpiryScanResult, error) {
	leases, err := s.store.Lease().ListExpiringWithin(ctx, now, s.warningLead)
	if err != nil {
		return nil, err
	}
	res := &ExpiryScanResult{Candidates: len(leases)}
	for _, l := range leases {
		snap, err := s.store.Snapshot().GetByID(ctx, l.SnapshotID)
		if err != nil {
			continue
		}
		src, err := s.store.Source().GetByID(ctx, snap.SourceDatabaseID)
		if err != nil {
			continue
		}
		w := ExpiryWarning{
			LeaseID:      l.ID,
			SnapshotID:   snap.ID,
			Owner:        l.Owner,
			ExpiresAt:    l.ExpiresAt,
			SourceName:   src.Name,
			NotifiedAt:   now,
			Lead:         s.warningLead.String(),
			WebhookURL:   s.webhookURLForWarning(),
			WebhookReady: s.webhookURLForWarning() != "",
		}
		if err := s.notifier.Notify(ctx, w); err != nil {
			s.logger.Printf("expiry warning for lease %s failed: %v", l.ID, err)
			continue
		}
		if err := s.recordWarning(ctx, l.ID); err != nil {
			s.logger.Printf("record warning for lease %s failed: %v", l.ID, err)
			continue
		}
		res.Delivered++
	}
	return res, nil
}

func (s *Service) webhookURLForWarning() string {
	if h, ok := s.notifier.(*httpNotifier); ok {
		return h.url
	}
	return ""
}

func (s *Service) recordWarning(ctx context.Context, leaseID string) error {
	return store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		return s.store.Event().Append(ctx, tx, domain.EntityLease, leaseID, domain.EventWarned,
			domain.LeaseStatusActive, domain.LeaseStatusActive, "expiry warning notified")
	})
}

// SetWebhookURL configures the target for expiry warning notifications.
func (s *Service) SetWebhookURL(url string) {
	if h, ok := s.notifier.(*httpNotifier); ok {
		h.url = url
	}
}

// String satisfies fmt.Stringer for debugging.
func (w ExpiryWarning) String() string {
	return fmt.Sprintf("lease %s expires at %s", w.LeaseID, w.ExpiresAt.Format(time.RFC3339))
}
