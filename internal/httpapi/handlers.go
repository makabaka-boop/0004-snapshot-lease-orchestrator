package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/service"
)

type acquireRequest struct {
	IdempotencyKey   string `json:"idempotency_key"`
	SourceDatabaseID string `json:"source_database_id"`
	ResourceType     string `json:"resource_type"`
	TTLSeconds       int    `json:"ttl_seconds"`
	Owner            string `json:"owner"`
}

type renewRequest struct {
	TTLSeconds int `json:"ttl_seconds"`
}

func (s *Server) handleLeasesCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handleAcquire(w, r)
	case http.MethodGet:
		s.handleListLeases(w, r)
	default:
		w.Header().Set("Allow", http.MethodPost+", "+http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
}

func (s *Server) handleListLeases(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := domain.LeaseListFilter{
		Status: q.Get("status"),
		Owner:  q.Get("owner"),
		Limit:  parseIntDefault(q.Get("limit"), 0),
		Offset: parseIntDefault(q.Get("offset"), 0),
	}
	result, err := s.svc.ListLeases(r.Context(), f)
	if err != nil {
		respondError(w, err)
		return
	}
	items := make([]leaseResponse, 0, len(result.Leases))
	for i := range result.Leases {
		items = append(items, toLeaseResponse(result.Leases[i], result.Snapshots[i]))
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"leases": items, "count": len(items)})
}

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func (s *Server) handleAcquire(w http.ResponseWriter, r *http.Request) {
	var req acquireRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", "malformed request body")
		return
	}
	owner := req.Owner
	if owner == "" {
		owner = s.svc.DefaultOwner()
	}
	result, err := s.svc.Acquire(r.Context(), service.AcquireRequest{
		IdempotencyKey:   req.IdempotencyKey,
		SourceDatabaseID: req.SourceDatabaseID,
		ResourceType:     req.ResourceType,
		TTLSeconds:       req.TTLSeconds,
		Owner:            owner,
	})
	if err != nil {
		respondError(w, err)
		return
	}
	status := http.StatusCreated
	if !result.Created {
		status = http.StatusOK
	}
	writeJSON(w, status, toLeaseResponse(result.Lease, result.Snapshot))
}

func (s *Server) handleLeaseItem(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/leases/")
	if path == "" {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	parts := strings.Split(path, "/")
	leaseID := parts[0]
	if len(parts) == 1 {
		switch r.Method {
		case http.MethodGet:
			s.handleGet(w, r, leaseID)
		default:
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
		return
	}
	action := parts[1]
	switch action {
	case "renew":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleRenew(w, r, leaseID)
	case "release":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		s.handleRelease(w, r, leaseID)
	default:
		writeError(w, http.StatusNotFound, "not_found", "not found")
	}
}

func (s *Server) handleGet(w http.ResponseWriter, r *http.Request, leaseID string) {
	lease, snap, err := s.svc.Get(r.Context(), leaseID)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toLeaseResponse(lease, snap))
}

func (s *Server) handleRenew(w http.ResponseWriter, r *http.Request, leaseID string) {
	req := renewRequest{}
	if err := decodeJSON(r, &req); err != nil {
		if r.ContentLength != 0 {
			writeError(w, http.StatusBadRequest, "invalid_argument", "malformed request body")
			return
		}
	}
	expiresAt, err := s.svc.Renew(r.Context(), leaseID, req.TTLSeconds)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"expires_at": expiresAt})
}

func releaseRequestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok || !deadline.After(time.Now()) {
		return ctx, func() {}
	}
	releaseCtx, cancel := context.WithDeadline(ctx, deadline)
	return releaseCtx, cancel
}

func (s *Server) handleRelease(w http.ResponseWriter, r *http.Request, leaseID string) {
	releaseCtx, cancelRelease := releaseRequestContext(r.Context())
	defer cancelRelease()

	lease, err := s.svc.Release(releaseCtx, leaseID)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": lease.ID, "status": lease.Status})
}
