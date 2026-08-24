package snapshot

import (
	"context"
	"fmt"
	"time"

	"snapshot-lease/internal/domain"
)

// MySQLEngine implements Engine for MySQL.
type MySQLEngine struct{}

// Create returns a deterministic snapshot reference.
func (e *MySQLEngine) Create(_ context.Context, src *domain.SourceDatabase) (string, error) {
	return fmt.Sprintf("mysql-snap-%s-%d", src.ID, time.Now().UnixNano()), nil
}

// Delete models removing the engine-side snapshot.
func (e *MySQLEngine) Delete(_ context.Context, _ *domain.SourceDatabase, _ string) error {
	return nil
}

// ConnectionString builds a readonly DSN for the snapshot.
func (e *MySQLEngine) ConnectionString(src *domain.SourceDatabase, ref string) string {
	return fmt.Sprintf("mysql://readonly@%s:%d/%s?read-only=true&snapshot=%s",
		src.Host, src.Port, src.DBName, ref)
}
