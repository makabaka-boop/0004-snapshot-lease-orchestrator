package domain

import "errors"

// Resource types supported by the service.
const (
	ResourceTypeReadonlySnapshot = "readonly_snapshot"
)

// Engine identifiers.
const (
	EnginePostgres = "postgres"
	EngineMySQL    = "mysql"
)

// Snapshot lifecycle states.
const (
	SnapshotStatusCreating  = "creating"
	SnapshotStatusReady     = "ready"
	SnapshotStatusReleasing = "releasing"
	SnapshotStatusReleased  = "released"
	SnapshotStatusFailed    = "failed"
)

// Lease lifecycle states.
const (
	LeaseStatusActive   = "active"
	LeaseStatusReleased = "released"
	LeaseStatusExpired  = "expired"
)

// Source database states.
const (
	SourceStatusActive   = "active"
	SourceStatusDisabled = "disabled"
)

// Change event types.
const (
	EventCreated       = "CREATED"
	EventStatusChanged = "STATUS_CHANGED"
	EventRenewed       = "RENEWED"
	EventReleased      = "RELEASED"
	EventExpired       = "EXPIRED"
	EventCompensated   = "COMPENSATED"
	EventWarned        = "WARNED"
)

// Entity types for change events.
const (
	EntitySource   = "source"
	EntitySnapshot = "snapshot"
	EntityLease    = "lease"
	EntityOutbox   = "outbox"
)

// Outbox state values.
const (
	OutboxStatusPending = "pending"
	OutboxStatusDone    = "done"
)

// Sentinel errors for domain-level failures.
var (
	ErrNotFound            = errors.New("not found")
	ErrConflict            = errors.New("conflict")
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrUnavailable         = errors.New("unavailable")
	ErrAlreadyExists       = errors.New("already exists")
	ErrStateTransition     = errors.New("invalid state transition")
	ErrSourceDisabled      = errors.New("source database disabled")
	ErrIdempotencyMismatch = errors.New("idempotency key parameter mismatch")
	ErrQuotaExceeded       = errors.New("concurrency quota exceeded")
)
