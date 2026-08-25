package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/snapshot"
	"snapshot-lease/internal/store"
)

// Options carries tunable business parameters for the orchestrator service.
// Defaults are populated by New; NewWithOptions allows full control.
type Options struct {
	MinTTL            time.Duration
	MaxTTL            time.Duration
	DefaultOwner      string
	MaxLeasesPerOwner int
	DefaultPageSize   int
	MaxPageSize       int
	WarningLead       time.Duration
	GracePeriod       time.Duration
	OutboxMaxAttempts int
	Logger            *log.Logger
}

// Service orchestrates lease acquisition, renewal, release and compensation.
type Service struct {
	store        *store.Store
	registry     *snapshot.Registry
	reclaimBatch []*domain.Lease
	minTTL       time.Duration
	maxTTL       time.Duration
	defaultOwner string

	maxLeasesPerOwner int
	defaultPageSize   int
	maxPageSize       int
	warningLead       time.Duration
	gracePeriod       time.Duration
	outboxMaxAttempts int
	logger            *log.Logger
	notifier          Notifier
	metrics           Metrics
}

// New constructs the orchestrator service with production defaults.
func New(st *store.Store, reg *snapshot.Registry, minTTL, maxTTL time.Duration, defaultOwner string) *Service {
	opts := Options{
		MinTTL:            minTTL,
		MaxTTL:            maxTTL,
		DefaultOwner:      defaultOwner,
		MaxLeasesPerOwner: 100,
		DefaultPageSize:   20,
		MaxPageSize:       100,
		WarningLead:       5 * time.Minute,
		GracePeriod:       0,
		OutboxMaxAttempts: 8,
		Logger:            log.New(log.Writer(), "", log.LstdFlags),
	}
	return NewWithOptions(st, reg, opts)
}

// NewWithOptions constructs the service from an explicit Options value.
func NewWithOptions(st *store.Store, reg *snapshot.Registry, opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = log.New(log.Writer(), "", log.LstdFlags)
	}
	if opts.DefaultPageSize <= 0 {
		opts.DefaultPageSize = 20
	}
	if opts.MaxPageSize <= 0 {
		opts.MaxPageSize = 100
	}
	if opts.OutboxMaxAttempts <= 0 {
		opts.OutboxMaxAttempts = 8
	}
	if opts.MaxLeasesPerOwner <= 0 {
		opts.MaxLeasesPerOwner = 100
	}
	s := &Service{
		store:             st,
		registry:          reg,
		minTTL:            opts.MinTTL,
		maxTTL:            opts.MaxTTL,
		defaultOwner:      opts.DefaultOwner,
		maxLeasesPerOwner: opts.MaxLeasesPerOwner,
		defaultPageSize:   opts.DefaultPageSize,
		maxPageSize:       opts.MaxPageSize,
		warningLead:       opts.WarningLead,
		gracePeriod:       opts.GracePeriod,
		outboxMaxAttempts: opts.OutboxMaxAttempts,
		logger:            opts.Logger,
		notifier:          &httpNotifier{},
		metrics:           &noopMetrics{},
	}
	return s
}

// SetNotifier installs a custom expiry-notification sender (default: HTTP webhook).
func (s *Service) SetNotifier(n Notifier) { s.notifier = n }

// ReportActiveGauge publishes the current active lease count to the metrics
// collector, giving operators a live view of concurrency pressure.
func (s *Service) ReportActiveGauge(ctx context.Context) {
	n, err := s.store.Lease().CountActive(ctx)
	if err != nil {
		s.logger.Printf("count active leases: %v", err)
		return
	}
	s.metrics.SetGauge("active_leases", int64(n))
}

// SetMetrics installs a metrics collector; a no-op is used when unset.
func (s *Service) SetMetrics(m Metrics) { s.metrics = m }

// Ping verifies the backing store is healthy.
func (s *Service) Ping(ctx context.Context) error { return s.store.Ping(ctx) }

// DefaultOwner returns the configured fallback owner.
func (s *Service) DefaultOwner() string { return s.defaultOwner }

// AcquireRequest is the input for lease acquisition.
type AcquireRequest struct {
	IdempotencyKey   string
	SourceDatabaseID string
	ResourceType     string
	TTLSeconds       int
	Owner            string
}

// AcquireResult carries the lease and snapshot back to the caller.
type AcquireResult struct {
	Lease    *domain.Lease
	Snapshot *domain.Snapshot
	Created  bool
}

// Acquire implements the full acquisition flow with idempotency handling.
func (s *Service) Acquire(ctx context.Context, req AcquireRequest) (*AcquireResult, error) {
	if req.IdempotencyKey == "" {
		return nil, fmt.Errorf("%w: idempotency_key is required", domain.ErrInvalidArgument)
	}
	if !domain.ValidateResourceType(req.ResourceType) {
		return nil, fmt.Errorf("%w: unsupported resource_type", domain.ErrInvalidArgument)
	}
	if req.TTLSeconds <= 0 || time.Duration(req.TTLSeconds)*time.Second < s.minTTL || time.Duration(req.TTLSeconds)*time.Second > s.maxTTL {
		return nil, fmt.Errorf("%w: ttl_seconds out of range", domain.ErrInvalidArgument)
	}
	owner := req.Owner
	if owner == "" {
		owner = s.defaultOwner
	}

	if err := s.enforceQuota(ctx, owner); err != nil {
		return nil, err
	}

	// Idempotency fast path: return existing lease when parameters match.
	if existing, err := s.store.Lease().GetByIdempotencyKey(ctx, req.IdempotencyKey); err == nil {
		snap, serr := s.store.Snapshot().GetByID(ctx, existing.SnapshotID)
		if serr != nil {
			return nil, serr
		}
		if snap.SourceDatabaseID != req.SourceDatabaseID || snap.ResourceType != req.ResourceType {
			return nil, domain.ErrIdempotencyMismatch
		}
		return &AcquireResult{Lease: existing, Snapshot: snap, Created: false}, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return nil, err
	}

	src, err := s.store.Source().GetByID(ctx, req.SourceDatabaseID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, fmt.Errorf("%w: source_database not whitelisted", domain.ErrInvalidArgument)
		}
		return nil, err
	}
	if src.Status != domain.SourceStatusActive {
		return nil, domain.ErrSourceDisabled
	}

	engine, ok := s.registry.Get(src.Engine)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported engine %s", domain.ErrInvalidArgument, src.Engine)
	}

	now := time.Now()
	leaseID := newID()
	snapID := newID()

	ref, err := engine.Create(ctx, src)
	if err != nil {
		s.metrics.Inc("acquire_engine_create_failures")
		return nil, fmt.Errorf("%w: engine create failed", domain.ErrUnavailable)
	}
	connStr := engine.ConnectionString(src, ref)

	lease := &domain.Lease{
		ID:             leaseID,
		SnapshotID:     snapID,
		IdempotencyKey: req.IdempotencyKey,
		Owner:          owner,
		TTLSeconds:     req.TTLSeconds,
		Status:         domain.LeaseStatusActive,
		ExpiresAt:      now.Add(time.Duration(req.TTLSeconds) * time.Second),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	snapshotRow := &domain.Snapshot{
		ID:                snapID,
		SourceDatabaseID:  req.SourceDatabaseID,
		ResourceType:      req.ResourceType,
		EngineSnapshotRef: ref,
		ConnectionString:  connStr,
		Status:            domain.SnapshotStatusReady,
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	err = store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := s.store.Snapshot().Create(ctx, tx, snapshotRow); err != nil {
			return err
		}
		if err := s.store.Event().Append(ctx, tx, domain.EntitySnapshot, snapID, domain.EventCreated, "", domain.SnapshotStatusReady, "snapshot created"); err != nil {
			return err
		}
		if err := s.store.Lease().Create(ctx, tx, lease); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntityLease, leaseID, domain.EventCreated, "", domain.LeaseStatusActive, "lease issued")
	})
	if err != nil {
		// Compensation: snapshot was created engine-side; roll it back.
		_ = engine.Delete(ctx, src, ref)
		_ = s.store.Event().AppendNoTx(ctx, domain.EntitySnapshot, snapID, domain.EventCompensated,
			domain.SnapshotStatusReady, domain.SnapshotStatusFailed, "lease write failed, snapshot rolled back")
		s.metrics.Inc("acquire_compensations")
		return nil, fmt.Errorf("orchestration failed: %w", err)
	}

	s.metrics.Inc("leases_acquired")
	s.logger.Printf("acquired lease id=%s snapshot=%s conn=%s", lease.ID, snapshotRow.ID, maskConnectionString(connStr))
	return &AcquireResult{Lease: lease, Snapshot: snapshotRow, Created: true}, nil
}

// maskConnectionString redacts credentials from a connection string for safe
// logging. It preserves only the scheme and host, replacing everything after
// the authority with a placeholder.
func maskConnectionString(conn string) string {
	if len(conn) == 0 {
		return ""
	}
	schemeEnd := 0
	for i := 0; i < len(conn); i++ {
		if conn[i] == ':' && i+2 < len(conn) && conn[i+1] == '/' && conn[i+2] == '/' {
			schemeEnd = i + 3
			break
		}
	}
	if schemeEnd == 0 {
		return "***"
	}
	hostEnd := schemeEnd
	for i := schemeEnd; i < len(conn); i++ {
		if conn[i] == '/' || conn[i] == '?' || conn[i] == '@' {
			hostEnd = i
			break
		}
	}
	if hostEnd == schemeEnd {
		hostEnd = len(conn)
	}
	return conn[schemeEnd:hostEnd]
}
