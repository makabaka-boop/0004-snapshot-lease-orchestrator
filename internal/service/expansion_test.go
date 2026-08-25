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

func newConfiguredService(t *testing.T, opts Options) (*Service, *store.Store) {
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
	if opts.MinTTL == 0 {
		opts.MinTTL = 60 * time.Second
	}
	if opts.MaxTTL == 0 {
		opts.MaxTTL = 24 * time.Hour
	}
	if opts.DefaultOwner == "" {
		opts.DefaultOwner = "test-owner"
	}
	svc := NewWithOptions(st, snapshot.NewRegistry(), opts)
	return svc, st
}

func TestListLeasesFilterAndPagination(t *testing.T) {
	svc, _ := newConfiguredService(t, Options{})
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		_, err := svc.Acquire(ctx, AcquireRequest{
			IdempotencyKey:   "k" + string(rune('a'+i)),
			SourceDatabaseID: "src-1",
			ResourceType:     "readonly_snapshot",
			TTLSeconds:       3600,
			Owner:            "alice",
		})
		if err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
	}

	res, err := svc.ListLeases(ctx, domain.LeaseListFilter{Owner: "alice", Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(res.Leases) != 3 {
		t.Fatalf("expected 3 leases, got %d", len(res.Leases))
	}

	res, err = svc.ListLeases(ctx, domain.LeaseListFilter{Owner: "bob"})
	if err != nil {
		t.Fatalf("list bob: %v", err)
	}
	if len(res.Leases) != 0 {
		t.Fatalf("expected 0 bob leases, got %d", len(res.Leases))
	}

	res, err = svc.ListLeases(ctx, domain.LeaseListFilter{Limit: 2, Offset: 0})
	if err != nil {
		t.Fatalf("paginated list: %v", err)
	}
	if len(res.Leases) != 2 {
		t.Fatalf("expected 2 on first page, got %d", len(res.Leases))
	}
}

func TestSourceCreateAndPatch(t *testing.T) {
	svc, _ := newConfiguredService(t, Options{})
	ctx := context.Background()

	src, err := svc.CreateSource(ctx, CreateSourceRequest{
		Name: "mysql-prod", Host: "10.0.0.1", Port: 3306, DBName: "app", Engine: domain.EngineMySQL,
	})
	if err != nil {
		t.Fatalf("create source: %v", err)
	}
	if src.ID == "" || src.Status != domain.SourceStatusActive {
		t.Fatalf("unexpected source: %+v", src)
	}

	upd, err := svc.UpdateSourceStatus(ctx, src.ID, domain.SourceStatusDisabled)
	if err != nil {
		t.Fatalf("disable: %v", err)
	}
	if upd.Status != domain.SourceStatusDisabled {
		t.Fatalf("expected disabled, got %s", upd.Status)
	}

	// Disabling a source prevents new acquisitions.
	_, err = svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: src.ID,
		ResourceType: "readonly_snapshot", TTLSeconds: 3600,
	})
	if err != domain.ErrSourceDisabled {
		t.Fatalf("expected source disabled error, got %v", err)
	}
}

func TestQuotaEnforcement(t *testing.T) {
	svc, _ := newConfiguredService(t, Options{MaxLeasesPerOwner: 1})
	ctx := context.Background()

	if _, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600, Owner: "alice",
	}); err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	_, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k2", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 3600, Owner: "alice",
	})
	if err == nil || !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("expected quota error, got %v", err)
	}
}

func TestOutboxBackoffRetry(t *testing.T) {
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
	svc := NewWithOptions(st, reg, Options{
		MinTTL: 60 * time.Second, MaxTTL: 24 * time.Hour,
		DefaultOwner: "owner", OutboxMaxAttempts: 8,
	})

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

	// Initial backoff delay is 2s; a retry before it elapses does nothing.
	done, err := svc.ProcessOutboxDue(ctx, time.Now())
	if err != nil {
		t.Fatalf("process early: %v", err)
	}
	if done != 0 {
		t.Fatalf("expected 0 done before backoff elapses, got %d", done)
	}
	// After the window, the retry succeeds (failEngine fails once, then succeeds).
	done, err = svc.ProcessOutboxDue(ctx, time.Now().Add(3*time.Second))
	if err != nil {
		t.Fatalf("process late: %v", err)
	}
	if done != 1 {
		t.Fatalf("expected 1 done after backoff, got %d", done)
	}
	if !eng.deleted {
		t.Fatalf("expected engine delete to succeed on retry")
	}
}

func TestExpiryWarning(t *testing.T) {
	svc, _ := newConfiguredService(t, Options{WarningLead: 10 * time.Minute})
	ctx := context.Background()
	r, err := svc.Acquire(ctx, AcquireRequest{
		IdempotencyKey: "k1", SourceDatabaseID: "src-1",
		ResourceType: "readonly_snapshot", TTLSeconds: 600, // 10 min
	})
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	res, err := svc.SendExpiryWarnings(ctx, time.Now())
	if err != nil {
		t.Fatalf("warn: %v", err)
	}
	if res.Delivered != 1 {
		t.Fatalf("expected 1 delivered, got %d", res.Delivered)
	}
	_ = r.Lease.ID
}
