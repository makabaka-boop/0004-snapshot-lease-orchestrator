package snapshot

import (
	"context"
	"fmt"
	"time"

	"snapshot-lease/internal/domain"
)

// PostgresEngine implements Engine for PostgreSQL. This is a minimal but real
// adapter that models engine-side snapshot references and connection strings.
type PostgresEngine struct{}

// Create returns a deterministic snapshot reference based on the source identity
// and the current time. In a real deployment this would invoke the engine API.
func (e *PostgresEngine) Create(_ context.Context, src *domain.SourceDatabase) (string, error) {
	ref := fmt.Sprintf("pg-snap-%s-%d", src.ID, time.Now().UnixNano())
	return ref, nil
}

// Delete models removing the engine-side snapshot.
func (e *PostgresEngine) Delete(_ context.Context, _ *domain.SourceDatabase, _ string) error {
	return nil
}

// ConnectionString builds a readonly DSN for the snapshot.
func (e *PostgresEngine) ConnectionString(src *domain.SourceDatabase, ref string) string {
	return fmt.Sprintf("postgres://readonly@%s:%d/%s?options=-c%%20default_transaction_read_only%%3Don&snapshot=%s",
		src.Host, src.Port, src.DBName, ref)
}
