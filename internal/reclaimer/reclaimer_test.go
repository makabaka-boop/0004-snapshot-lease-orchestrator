package reclaimer

import (
	"bytes"
	"context"
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/service"
	"snapshot-lease/internal/snapshot"
	"snapshot-lease/internal/store"
)

type reclaimRepeatedScanEngine struct {
	deletes int
}

func (e *reclaimRepeatedScanEngine) Create(context.Context, *domain.SourceDatabase) (string, error) {
	return "snapshot-ref", nil
}

func (e *reclaimRepeatedScanEngine) Delete(context.Context, *domain.SourceDatabase, string) error {
	e.deletes++
	return nil
}

func (e *reclaimRepeatedScanEngine) ConnectionString(*domain.SourceDatabase, string) string {
	return "postgres://snapshot"
}

func countChangeEvents(t *testing.T, st *store.Store, ctx context.Context, entityType, entityID, eventType, fromStatus, toStatus, detail string) int {
	t.Helper()
	var count int
	err := st.DB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM change_event
		WHERE entity_type = ? AND entity_id = ? AND event_type = ?
		  AND from_status = ? AND to_status = ? AND detail = ?`,
		entityType, entityID, eventType, fromStatus, toStatus, detail).Scan(&count)
	if err != nil {
		t.Fatalf("count change events: %v", err)
	}
	return count
}

func countEntityEvents(t *testing.T, st *store.Store, ctx context.Context, entityType, entityID, eventType string) int {
	t.Helper()
	var count int
	err := st.DB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM change_event
		WHERE entity_type = ? AND entity_id = ? AND event_type = ?`,
		entityType, entityID, eventType).Scan(&count)
	if err != nil {
		t.Fatalf("count entity events: %v", err)
	}
	return count
}

func TestReclaimExpiredRepeatedScan(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	now := time.Now()
	src := &domain.SourceDatabase{
		ID: "src-1", Name: "pg", Host: "127.0.0.1", Port: 5432, DBName: "db",
		Engine: domain.EnginePostgres, Status: domain.SourceStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.Source().Create(ctx, src); err != nil {
		t.Fatalf("seed source: %v", err)
	}

	engine := &reclaimRepeatedScanEngine{}
	registry := snapshot.NewRegistry()
	registry.Set(domain.EnginePostgres, engine)
	svc := service.NewWithOptions(st, registry, service.Options{
		MinTTL: 1 * time.Second, MaxTTL: 1 * time.Minute, DefaultOwner: "test-owner",
		WarningLead: 0, Logger: log.New(io.Discard, "", 0),
	})
	acquired, err := svc.Acquire(ctx, service.AcquireRequest{
		IdempotencyKey: "short-lived", SourceDatabaseID: src.ID,
		ResourceType: domain.ResourceTypeReadonlySnapshot, TTLSeconds: 1,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}

	// Make the single lease expired without waiting on wall-clock scheduling.
	if _, err := st.DB().ExecContext(ctx, `UPDATE lease SET expires_at = ? WHERE id = ?`,
		time.Now().Add(-time.Minute).Format(time.RFC3339Nano), acquired.Lease.ID); err != nil {
		t.Fatalf("expire lease: %v", err)
	}

	var logs bytes.Buffer
	r := New(svc, time.Hour, log.New(&logs, "", 0))
	if err := r.tick(ctx); err != nil {
		t.Fatalf("first reclaim tick: %v", err)
	}

	lease, err := st.Lease().GetByID(ctx, acquired.Lease.ID)
	if err != nil {
		t.Fatalf("load lease after first reclaim: %v", err)
	}
	if lease.Status != domain.LeaseStatusExpired {
		t.Fatalf("expected lease status %q, got %q", domain.LeaseStatusExpired, lease.Status)
	}
	snap, err := st.Snapshot().GetByID(ctx, acquired.Snapshot.ID)
	if err != nil {
		t.Fatalf("load snapshot after first reclaim: %v", err)
	}
	if snap.Status != domain.SnapshotStatusReleased {
		t.Fatalf("expected snapshot status %q, got %q", domain.SnapshotStatusReleased, snap.Status)
	}
	if engine.deletes != 1 {
		t.Fatalf("expected one snapshot deletion after first reclaim, got %d", engine.deletes)
	}
	if got := countEntityEvents(t, st, ctx, domain.EntitySnapshot, snap.ID, domain.EventStatusChanged); got != 1 {
		t.Fatalf("expected one snapshot status event, got %d", got)
	}
	if got := countChangeEvents(t, st, ctx, domain.EntitySnapshot, snap.ID, domain.EventStatusChanged,
		domain.SnapshotStatusReady, domain.SnapshotStatusReleased, "expired, snapshot cleaned"); got != 1 {
		t.Fatalf("expected released snapshot audit event, got %d", got)
	}
	if got := countEntityEvents(t, st, ctx, domain.EntityLease, lease.ID, domain.EventExpired); got != 1 {
		t.Fatalf("expected one lease expiration event, got %d", got)
	}
	if got := countChangeEvents(t, st, ctx, domain.EntityLease, lease.ID, domain.EventExpired,
		domain.LeaseStatusActive, domain.LeaseStatusExpired, "lease expired"); got != 1 {
		t.Fatalf("expected expired lease audit event, got %d", got)
	}

	var activeExpired int
	if err := st.DB().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM lease WHERE status = ? AND expires_at <= ?`,
		domain.LeaseStatusActive, time.Now().Format(time.RFC3339Nano)).Scan(&activeExpired); err != nil {
		t.Fatalf("count active expired leases: %v", err)
	}
	if activeExpired != 0 {
		t.Fatalf("expected no active expired leases before second scan, got %d", activeExpired)
	}

	totalEventsBeforeSecond := 0
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM change_event`).Scan(&totalEventsBeforeSecond); err != nil {
		t.Fatalf("count events before second scan: %v", err)
	}
	logLenBeforeSecond := logs.Len()
	if err := r.tick(ctx); err != nil {
		t.Fatalf("second reclaim tick: %v", err)
	}

	if engine.deletes != 1 {
		t.Fatalf("expected no repeated snapshot deletion, got %d calls", engine.deletes)
	}
	var totalEventsAfterSecond int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM change_event`).Scan(&totalEventsAfterSecond); err != nil {
		t.Fatalf("count events after second scan: %v", err)
	}
	if totalEventsAfterSecond != totalEventsBeforeSecond {
		t.Fatalf("expected no new audit events on second scan, grew from %d to %d", totalEventsBeforeSecond, totalEventsAfterSecond)
	}
	if got := countEntityEvents(t, st, ctx, domain.EntitySnapshot, snap.ID, domain.EventStatusChanged); got != 1 {
		t.Fatalf("expected one snapshot status event after second scan, got %d", got)
	}
	if got := countEntityEvents(t, st, ctx, domain.EntityLease, lease.ID, domain.EventExpired); got != 1 {
		t.Fatalf("expected one lease expiration event after second scan, got %d", got)
	}
	secondLog := logs.String()[logLenBeforeSecond:]
	if strings.Contains(secondLog, "expired=1") {
		t.Fatalf("second scan reported expired=1: %q", secondLog)
	}
	if secondLog != "" && !strings.Contains(secondLog, "expired=0") {
		t.Fatalf("second scan log did not report expired=0: %q", secondLog)
	}
}
