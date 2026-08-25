package service

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/store"
)

// CreateSourceRequest carries the fields for registering a new source.
type CreateSourceRequest struct {
	ID     string
	Name   string
	Host   string
	Port   int
	DBName string
	Engine string
}

// CreateSource registers a new whitelisted source database. The caller may
// supply an explicit ID; otherwise one is generated.
func (s *Service) CreateSource(ctx context.Context, req CreateSourceRequest) (*domain.SourceDatabase, error) {
	if req.Name == "" {
		return nil, fmt.Errorf("%w: name is required", domain.ErrInvalidArgument)
	}
	if req.Host == "" {
		return nil, fmt.Errorf("%w: host is required", domain.ErrInvalidArgument)
	}
	if req.Port <= 0 || req.Port > 65535 {
		return nil, fmt.Errorf("%w: port out of range", domain.ErrInvalidArgument)
	}
	if req.DBName == "" {
		return nil, fmt.Errorf("%w: db_name is required", domain.ErrInvalidArgument)
	}
	if !domain.ValidateEngine(req.Engine) {
		return nil, fmt.Errorf("%w: unsupported engine", domain.ErrInvalidArgument)
	}

	id := req.ID
	if id == "" {
		id = newID()
	}
	if existing, err := s.store.Source().GetByID(ctx, id); err == nil && existing != nil {
		return nil, fmt.Errorf("%w: source id %s already exists", domain.ErrAlreadyExists, id)
	}

	now := time.Now()
	src := &domain.SourceDatabase{
		ID:        id,
		Name:      req.Name,
		Host:      req.Host,
		Port:      req.Port,
		DBName:    req.DBName,
		Engine:    req.Engine,
		Status:    domain.SourceStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.Source().Create(ctx, src); err != nil {
		return nil, err
	}
	if err := s.store.Event().AppendNoTx(ctx, domain.EntitySource, src.ID, domain.EventCreated,
		"", domain.SourceStatusActive, "source registered"); err != nil {
		return nil, err
	}
	s.metrics.Inc("sources_created")
	return src, nil
}

// UpdateSourceStatus enables or disables a source database, writing an audit
// event for the transition.
func (s *Service) UpdateSourceStatus(ctx context.Context, id, status string) (*domain.SourceDatabase, error) {
	if status != domain.SourceStatusActive && status != domain.SourceStatusDisabled {
		return nil, fmt.Errorf("%w: status must be active or disabled", domain.ErrInvalidArgument)
	}
	src, err := s.store.Source().GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if src.Status == status {
		return src, nil
	}
	err = store.WithTx(ctx, s.store.DB(), func(tx *sql.Tx) error {
		if err := s.store.Source().UpdateStatus(ctx, tx, id, status); err != nil {
			return err
		}
		return s.store.Event().Append(ctx, tx, domain.EntitySource, id, domain.EventStatusChanged,
			src.Status, status, fmt.Sprintf("source %s", status))
	})
	if err != nil {
		return nil, err
	}
	src.Status = status
	s.metrics.Inc("source_status_changes")
	return src, nil
}

// GetSource fetches a single source database by id.
func (s *Service) GetSource(ctx context.Context, id string) (*domain.SourceDatabase, error) {
	return s.store.Source().GetByID(ctx, id)
}

// ListSources returns all registered source databases.
func (s *Service) ListSources(ctx context.Context) ([]*domain.SourceDatabase, error) {
	return s.store.Source().List(ctx)
}
