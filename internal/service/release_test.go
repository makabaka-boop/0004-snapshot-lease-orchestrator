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
func (e *failEngine) Delete(_ context.Context, _ *domain.SourceDatabase, _ string) error {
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

func TestReleaseDeleteFailureAndRetry(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	now := time.Now()
	src := &domain.SourceDatabase{
		ID: "src-1", Name: "pg", Host: "127.0.0.1", Port: 5432, DBName: "db",
		Engine: domain.EnginePostgres, Status: domain.SourceStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.Source().Create(ctx, src); err != nil {
		t.Fatalf("seed: %v", err)
	}

	eng := &failEngine{failuresRemaining: 1}
	reg := snapshot.NewRegistry()
	reg.Set(domain.EnginePostgres, eng)

	svc := New(st, reg, 60*time.Second, 24*time.Hour, "owner")

	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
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

	// Reclaimer retry succeeds once the backoff window has elapsed.
	if _, err := svc.ProcessOutboxDue(ctx, time.Now().Add(5*time.Second)); err != nil {
		t.Fatalf("retry: %v", err)
	}
	lease, _, err := svc.Get(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("get lease: %v", err)
	}
	if lease.Status != domain.LeaseStatusReleased {
		t.Fatalf("expected released after retry, got %s", lease.Status)
	}
	if !eng.deleted {
		t.Fatalf("expected engine delete to succeed on retry")
	}
}
