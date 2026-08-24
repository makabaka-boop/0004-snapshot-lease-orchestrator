package store

import (
	"context"
	"database/sql"
	"time"

	"snapshot-lease/internal/domain"
)

// EventRepository appends change events; rows are immutable.
type EventRepository struct {
	db *sql.DB
}

func NewEventRepository(db *sql.DB) *EventRepository {
	return &EventRepository{db: db}
}

// Append records a change event within a transaction.
func (r *EventRepository) Append(ctx context.Context, tx *sql.Tx, entityType, entityID, eventType, fromStatus, toStatus, detail string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO change_event (entity_type, entity_id, event_type, from_status, to_status, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		entityType, entityID, eventType, fromStatus, toStatus, detail, time.Now().Format(time.RFC3339Nano))
	return err
}

// AppendNoTx records a change event outside an explicit transaction.
func (r *EventRepository) AppendNoTx(ctx context.Context, entityType, entityID, eventType, fromStatus, toStatus, detail string) error {
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO change_event (entity_type, entity_id, event_type, from_status, to_status, detail, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		entityType, entityID, eventType, fromStatus, toStatus, detail, time.Now().Format(time.RFC3339Nano))
	return err
}

// ListByEntity returns all events for a given entity, newest first.
func (r *EventRepository) ListByEntity(ctx context.Context, entityType, entityID string) ([]*domain.ChangeEvent, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, entity_type, entity_id, event_type, from_status, to_status, detail, created_at
		FROM change_event WHERE entity_type = ? AND entity_id = ? ORDER BY id DESC`,
		entityType, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.ChangeEvent
	for rows.Next() {
		var e domain.ChangeEvent
		var createdAt string
		if err := rows.Scan(&e.ID, &e.EntityType, &e.EntityID, &e.EventType, &e.FromStatus, &e.ToStatus, &e.Detail, &createdAt); err != nil {
			return nil, err
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		out = append(out, &e)
	}
	return out, rows.Err()
}
