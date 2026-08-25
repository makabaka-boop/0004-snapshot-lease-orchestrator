package service

import (
	"context"
	"testing"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/snapshot"
	"snapshot-lease/internal/store"
)

func newTestService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	now := time.Now()
	src := &domain.SourceDatabase{
		ID: "src-1", Name: "pg", Host: "127.0.0.1", Port: 5432, DBName: "db",
		Engine: domain.EnginePostgres, Status: domain.SourceStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.Source().Create(ctx, src); err != nil {
		t.Fatalf("seed source: %v", err)
	}
	svc := New(st, snapshot.NewRegistry(), 60*time.Second, 24*time.Hour, "test-owner")
	return svc, st
}

func TestAcquireIdempotency(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	req := AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: domain.ResourceTypeReadonlySnapshot, TTLSeconds: 3600,
	}

	r1, err := svc.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if !r1.Created {
		t.Fatalf("expected created=true")
	}

	r2, err := svc.Acquire(ctx, req)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if r2.Created {
		t.Fatalf("expected idempotent hit created=false")
	}
	if r2.Lease.ID != r1.Lease.ID {
		t.Fatalf("expected same lease id, got %s vs %s", r2.Lease.ID, r1.Lease.ID)
	}
}

func TestAcquireIdempotencyMismatch(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	req := AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: domain.ResourceTypeReadonlySnapshot, TTLSeconds: 3600,
	}
	if _, err := svc.Acquire(ctx, req); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	req.SourceDatabaseID = "src-other"
	_, err := svc.Acquire(ctx, req)
	if err != domain.ErrIdempotencyMismatch {
		t.Fatalf("expected idempotency mismatch, got %v", err)
	}
}

func TestAcquireValidation(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	cases := []AcquireRequest{
		{IdempotencyKey: "", SourceDatabaseID: "src-1", ResourceType: "readonly_snapshot", TTLSeconds: 3600},
		{IdempotencyKey: "k", SourceDatabaseID: "src-1", ResourceType: "bad", TTLSeconds: 3600},
		{IdempotencyKey: "k", SourceDatabaseID: "src-1", ResourceType: "readonly_snapshot", TTLSeconds: 1},
		{IdempotencyKey: "k", SourceDatabaseID: "missing", ResourceType: "readonly_snapshot", TTLSeconds: 3600},
	}
	for i, c := range cases {
		if _, err := svc.Acquire(ctx, c); err == nil {
			t.Fatalf("case %d: expected error", i)
		}
	}
}

func TestRenew(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	newExpiry, err := svc.Renew(ctx, r.Lease.ID, 7200)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if !newExpiry.After(r.Lease.ExpiresAt) {
		t.Fatalf("expected extended expiry")
	}
}

func TestRenewReleasedConflict(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if _, err := svc.Release(ctx, r.Lease.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	if _, err := svc.Renew(ctx, r.Lease.ID, 7200); err == nil {
		t.Fatalf("expected conflict renewing released lease")
	}
}

func TestReleaseAndRepeatIdempotent(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	rel, err := svc.Release(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if rel.Status != domain.LeaseStatusReleased {
		t.Fatalf("expected released, got %s", rel.Status)
	}
	rel2, err := svc.Release(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("repeat release: %v", err)
	}
	if rel2.Status != domain.LeaseStatusReleased {
		t.Fatalf("expected released on repeat, got %s", rel2.Status)
	}
}

func TestReclaimExpired(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	// Simulate expiry by scanning with a far-future now.
	count, err := svc.ReclaimExpired(ctx, time.Now().Add(2*time.Hour))
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 reclaimed, got %d", count)
	}
	lease, _, err := svc.Get(ctx, r.Lease.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if lease.Status != domain.LeaseStatusExpired {
		t.Fatalf("expected expired, got %s", lease.Status)
	}
}
