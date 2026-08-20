package snapshot

import (
	"context"

	"snapshot-lease/internal/domain"
)

// Engine is an adapter that creates and deletes snapshots on a database engine.
type Engine interface {
	// Create produces a readonly snapshot and returns an engine-side reference.
	Create(ctx context.Context, src *domain.SourceDatabase) (ref string, err error)
	// Delete removes the snapshot identified by ref.
	Delete(ctx context.Context, src *domain.SourceDatabase, ref string) error
	// ConnectionString builds the DSN for an existing snapshot.
	ConnectionString(src *domain.SourceDatabase, ref string) string
}

// Registry maps an engine identifier (postgres|mysql) to an Engine implementation.
type Registry struct {
	engines map[string]Engine
}

// NewRegistry builds a registry with the known engine adapters.
func NewRegistry() *Registry {
	return &Registry{engines: map[string]Engine{
		domain.EnginePostgres: &PostgresEngine{},
		domain.EngineMySQL:    &MySQLEngine{},
	}}
}

// Get returns the engine adapter for the given identifier.
func (r *Registry) Get(engine string) (Engine, bool) {
	e, ok := r.engines[engine]
	return e, ok
}

// Set replaces (or adds) the engine adapter for the given identifier.
func (r *Registry) Set(engine string, e Engine) {
	r.engines[engine] = e
}
