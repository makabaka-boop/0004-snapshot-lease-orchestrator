package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"snapshot-lease/internal/domain"
)

type leaseResponse struct {
	ID             string           `json:"id"`
	Snapshot       snapshotResponse `json:"snapshot"`
	IdempotencyKey string           `json:"idempotency_key"`
	Owner          string           `json:"owner"`
	TTLSeconds     int              `json:"ttl_seconds"`
	Status         string           `json:"status"`
	ExpiresAt      time.Time        `json:"expires_at"`
	CreatedAt      time.Time        `json:"created_at"`
}

type snapshotResponse struct {
	ID               string `json:"id"`
	SourceDatabaseID string `json:"source_database_id"`
	ResourceType     string `json:"resource_type"`
	ConnectionString string `json:"connection_string"`
	Status           string `json:"status"`
	RetryCount       int    `json:"retry_count"`
}

func toLeaseResponse(lease *domain.Lease, snap *domain.Snapshot) leaseResponse {
	return leaseResponse{
		ID:             lease.ID,
		IdempotencyKey: lease.IdempotencyKey,
		Owner:          lease.Owner,
		TTLSeconds:     lease.TTLSeconds,
		Status:         lease.Status,
		ExpiresAt:      lease.ExpiresAt,
		CreatedAt:      lease.CreatedAt,
		Snapshot: snapshotResponse{
			ID:               snap.ID,
			SourceDatabaseID: snap.SourceDatabaseID,
			ResourceType:     snap.ResourceType,
			ConnectionString: snap.ConnectionString,
			Status:           snap.Status,
			RetryCount:       snap.RetryCount,
		},
	}
}

func decodeJSON(r *http.Request, v interface{}) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}
