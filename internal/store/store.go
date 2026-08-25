package store

import (
	"context"
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// Store owns the SQLite connection pool and exposes repositories.
type Store struct {
	db *sql.DB
}

// Source, Snapshot, Lease, Event and Outbox expose typed repositories.
func (s *Store) Source() *SourceRepository     { return NewSourceRepository(s.db) }
func (s *Store) Snapshot() *SnapshotRepository { return NewSnapshotRepository(s.db) }
func (s *Store) Lease() *LeaseRepository       { return NewLeaseRepository(s.db) }
func (s *Store) Event() *EventRepository       { return NewEventRepository(s.db) }
func (s *Store) Outbox() *OutboxRepository     { return NewOutboxRepository(s.db) }

// Open opens (or creates) the SQLite database and runs migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// A single connection keeps :memory: databases coherent (each pooled
	// connection would otherwise see a separate empty database) and matches
	// SQLite's single-writer model, simplifying the transactional guarantees.
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA journal_mode=WAL;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable wal: %w", err)
	}
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys=ON;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// DB exposes the raw handle for repositories requiring transactions.
func (s *Store) DB() *sql.DB { return s.db }

// Close closes the underlying database handle.
func (s *Store) Close() error { return s.db.Close() }

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS source_database (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	host TEXT NOT NULL,
	port INTEGER NOT NULL,
	db_name TEXT NOT NULL,
	engine TEXT NOT NULL,
	status TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS snapshot (
	id TEXT PRIMARY KEY,
	source_database_id TEXT NOT NULL REFERENCES source_database(id),
	resource_type TEXT NOT NULL,
	engine_snapshot_ref TEXT NOT NULL,
	connection_string TEXT NOT NULL,
	status TEXT NOT NULL,
	retry_count INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	released_at TEXT
);
CREATE TABLE IF NOT EXISTS lease (
	id TEXT PRIMARY KEY,
	snapshot_id TEXT NOT NULL UNIQUE REFERENCES snapshot(id),
	idempotency_key TEXT NOT NULL UNIQUE,
	owner TEXT NOT NULL,
	ttl_seconds INTEGER NOT NULL,
	status TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	released_at TEXT,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS change_event (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	entity_type TEXT NOT NULL,
	entity_id TEXT NOT NULL,
	event_type TEXT NOT NULL,
	from_status TEXT NOT NULL,
	to_status TEXT NOT NULL,
	detail TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_lease_status ON lease(status);
CREATE INDEX IF NOT EXISTS idx_lease_expires ON lease(expires_at);
CREATE INDEX IF NOT EXISTS idx_snapshot_status ON snapshot(status);
CREATE INDEX IF NOT EXISTS idx_lease_owner ON lease(owner);
CREATE TABLE IF NOT EXISTS release_outbox (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	snapshot_id TEXT NOT NULL,
	lease_id TEXT NOT NULL,
	source_id TEXT NOT NULL,
	engine_ref TEXT NOT NULL,
	attempts INTEGER NOT NULL DEFAULT 0,
	next_attempt_at TEXT NOT NULL,
	status TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_outbox_due ON release_outbox(status, next_attempt_at);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}
