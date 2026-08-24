package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/snapshot"
	"snapshot-lease/internal/store"
)

// failEngine deletes successfully only after a configured number of failures.
type failEngine struct {
	failuresRemaining int
	deleted           bool
}

func (e *failEngine) Create(_ context.Context, _ *domain.SourceDatabase) (string, error) {
	return "snap-ref", nil
}
func (e *failEngine) Delete(ctx context.Context, _ *domain.SourceDatabase, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if e.failuresRemaining > 0 {
		e.failuresRemaining--
		return errors.New("engine delete failed")
	}
	e.deleted = true
	return nil
}
func (e *failEngine) ConnectionString(_ *domain.SourceDatabase, ref string) string {
	return "conn://" + ref
}

func TestReleaseSuccessFinalizesLeaseAndSnapshot(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	now := time.Now()
	src := &domain.SourceDatabase{
		ID: "src-success", Name: "test-source", Host: "local", Port: 1, DBName: "test",
		Engine: domain.EngineMySQL, Status: domain.SourceStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.Source().Create(ctx, src); err != nil {
		t.Fatalf("seed source: %v", err)
	}

	eng := &failEngine{}
	reg := snapshot.NewRegistry()
	reg.Set(domain.EngineMySQL, eng)
	svc := New(st, reg, 60*time.Second, 24*time.Hour, "owner")

	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "success-key", SourceDatabaseID: src.ID,
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	beforeLease, beforeSnap, err := svc.Get(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("get initial state: %v", err)
	}
	if beforeLease.Status != domain.LeaseStatusActive || beforeSnap.Status != domain.SnapshotStatusReady {
		t.Fatalf("expected active lease and ready snapshot before release, got lease=%s snapshot=%s", beforeLease.Status, beforeSnap.Status)
	}

	released, err := svc.Release(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if released.Status != domain.LeaseStatusReleased {
		t.Fatalf("expected released lease, got %s", released.Status)
	}
	lease, snap, err := svc.Get(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("get released state: %v", err)
	}
	if lease.Status != domain.LeaseStatusReleased {
		t.Fatalf("expected queried lease released, got %s", lease.Status)
	}
	if snap.Status != domain.SnapshotStatusReleased {
		t.Fatalf("expected queried snapshot released, got %s", snap.Status)
	}
	if !eng.deleted {
		t.Fatal("expected engine deletion")
	}
}

func TestReleaseDeleteFailureAndRetry(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	now := time.Now()
	src := &domain.SourceDatabase{
		ID: "src-1", Name: "test-source", Host: "local", Port: 1, DBName: "test",
		Engine: domain.EngineMySQL, Status: domain.SourceStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.Source().Create(ctx, src); err != nil {
		t.Fatalf("seed: %v", err)
	}

	eng := &failEngine{failuresRemaining: 1}
	reg := snapshot.NewRegistry()
	reg.Set(domain.EngineMySQL, eng)

	svc := New(st, reg, 60*time.Second, 24*time.Hour, "owner")

	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	beforeLease, beforeSnap, err := svc.Get(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("get initial state: %v", err)
	}
	if beforeLease.Status != domain.LeaseStatusActive || beforeSnap.Status != domain.SnapshotStatusReady {
		t.Fatalf("expected active lease and ready snapshot before release, got lease=%s snapshot=%s", beforeLease.Status, beforeSnap.Status)
	}

	// First release fails to delete -> snapshot goes failed with retry_count+1,
	// and a durable outbox entry is enqueued for a backoff retry.
	if _, err := svc.Release(ctx, r.Lease.ID); err != nil {
		t.Fatalf("release should be accepted, got error: %v", err)
	}
	snap, err := st.Snapshot().GetByID(ctx, r.Lease.SnapshotID)
	if err != nil {
		t.Fatalf("get snapshot: %v", err)
	}
	if snap.Status != domain.SnapshotStatusFailed {
		t.Fatalf("expected failed snapshot, got %s", snap.Status)
	}
	if snap.RetryCount != 1 {
		t.Fatalf("expected retry_count=1, got %d", snap.RetryCount)
	}
	lease, _, err := svc.Get(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("get pending state: %v", err)
	}
	if lease.Status != domain.LeaseStatusActive {
		t.Fatalf("expected active lease while retry is pending, got %s", lease.Status)
	}
	pending, err := st.Outbox().ListDue(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("list pending outbox: %v", err)
	}
	if len(pending) != 1 || pending[0].Status != domain.OutboxStatusPending {
		t.Fatalf("expected one pending retry, got %+v", pending)
	}

	// Reclaimer retry succeeds once the backoff window has elapsed.
	done, err := svc.ProcessOutboxDue(ctx, time.Now().Add(5*time.Second))
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if done != 1 {
		t.Fatalf("expected one completed retry, got %d", done)
	}
	lease, snap, err = svc.Get(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("get lease: %v", err)
	}
	if lease.Status != domain.LeaseStatusReleased {
		t.Fatalf("expected released after retry, got %s", lease.Status)
	}
	if snap.Status != domain.SnapshotStatusReleased {
		t.Fatalf("expected snapshot released after retry, got %s", snap.Status)
	}
	pending, err = st.Outbox().ListDue(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("list completed outbox: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("expected no pending retry after completion, got %+v", pending)
	}
	if !eng.deleted {
		t.Fatalf("expected engine delete to succeed on retry")
	}
}
