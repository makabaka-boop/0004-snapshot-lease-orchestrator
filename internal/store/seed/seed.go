package seed

import (
	"context"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/store"
)

// Seed registers a default source database so the service is runnable out of
// the box for smoke tests and local development.
func Seed(ctx context.Context, st *store.Store) error {
	existing, err := st.Source().GetByID(ctx, "source-default")
	if err == nil && existing != nil {
		return nil
	}
	now := time.Now()
	src := &domain.SourceDatabase{
		ID:        "source-default",
		Name:      "default-postgres",
		Host:      "127.0.0.1",
		Port:      5432,
		DBName:    "appdb",
		Engine:    domain.EnginePostgres,
		Status:    domain.SourceStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := st.Source().Create(ctx, src); err != nil {
		return err
	}
	return st.Event().AppendNoTx(ctx, domain.EntitySource, src.ID, domain.EventCreated, "", domain.SourceStatusActive, "seeded source")
}
