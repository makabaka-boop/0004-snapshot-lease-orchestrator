package store

import (
	"context"
	"database/sql"
	"time"

	"snapshot-lease/internal/domain"
)

// SourceRepository persists source_database rows.
type SourceRepository struct {
	db *sql.DB
}

func NewSourceRepository(db *sql.DB) *SourceRepository {
	return &SourceRepository{db: db}
}

// Create inserts a new source database row.
func (r *SourceRepository) Create(ctx context.Context, s *domain.SourceDatabase) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO source_database (id, name, host, port, db_name, engine, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Name, s.Host, s.Port, s.DBName, s.Engine, s.Status,
		s.CreatedAt.Format(time.RFC3339Nano), s.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

// GetByID fetches a source database by id.
func (r *SourceRepository) GetByID(ctx context.Context, id string) (*domain.SourceDatabase, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, name, host, port, db_name, engine, status, created_at, updated_at
		FROM source_database WHERE id = ?`, id)
	var s domain.SourceDatabase
	var createdAt, updatedAt string
	if err := row.Scan(&s.ID, &s.Name, &s.Host, &s.Port, &s.DBName, &s.Engine, &s.Status, &createdAt, &updatedAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	s.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return &s, nil
}

// UpdateStatus transitions a source between active and disabled within a tx.
func (r *SourceRepository) UpdateStatus(ctx context.Context, tx *sql.Tx, id, status string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE source_database SET status = ?, updated_at = ? WHERE id = ?`,
		status, time.Now().Format(time.RFC3339Nano), id)
	return err
}

// List returns all registered sources, newest first.
func (r *SourceRepository) List(ctx context.Context) ([]*domain.SourceDatabase, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, name, host, port, db_name, engine, status, created_at, updated_at
		FROM source_database ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.SourceDatabase
	for rows.Next() {
		var s domain.SourceDatabase
		var createdAt, updatedAt string
		if err := rows.Scan(&s.ID, &s.Name, &s.Host, &s.Port, &s.DBName, &s.Engine,
			&s.Status, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		s.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		s.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		out = append(out, &s)
	}
	return out, rows.Err()
}
