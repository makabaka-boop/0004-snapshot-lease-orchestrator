package domain

import "time"

// SourceDatabase is a whitelisted source database.
type SourceDatabase struct {
	ID        string
	Name      string
	Host      string
	Port      int
	DBName    string
	Engine    string
	Status    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Snapshot is a single readonly snapshot in the resource pool.
type Snapshot struct {
	ID                string
	SourceDatabaseID  string
	ResourceType      string
	EngineSnapshotRef string
	ConnectionString  string
	Status            string
	RetryCount        int
	CreatedAt         time.Time
	UpdatedAt         time.Time
	ReleasedAt        *time.Time
}

// Lease is a time-bounded reservation of a snapshot.
type Lease struct {
	ID             string
	SnapshotID     string
	IdempotencyKey string
	Owner          string
	TTLSeconds     int
	Status         string
	ExpiresAt      time.Time
	ReleasedAt     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ChangeEvent is an audit trail entry for a state transition.
type ChangeEvent struct {
	ID         int64
	EntityType string
	EntityID   string
	EventType  string
	FromStatus string
	ToStatus   string
	Detail     string
	CreatedAt  time.Time
}

// ReleaseOutbox is a durable retry entry for a failed snapshot deletion.
// It drives the release-retry path with exponential backoff independent of
// the in-band release request.
type ReleaseOutbox struct {
	ID            int64
	SnapshotID    string
	LeaseID       string
	SourceID      string
	EngineRef     string
	Attempts      int
	NextAttemptAt time.Time
	Status        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// LeaseListFilter captures the query parameters for listing leases.
type LeaseListFilter struct {
	Status string
	Owner  string
	Limit  int
	Offset int
}

// SourceUpsert carries the fields accepted for source create/update.
type SourceUpsert struct {
	Name   string
	Host   string
	Port   int
	DBName string
	Engine string
}
