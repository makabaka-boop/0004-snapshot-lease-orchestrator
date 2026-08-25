package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/service"
	"snapshot-lease/internal/snapshot"
	"snapshot-lease/internal/store"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now()
	src := &domain.SourceDatabase{
		ID: "src-1", Name: "pg", Host: "127.0.0.1", Port: 5432, DBName: "db",
		Engine: domain.EnginePostgres, Status: domain.SourceStatusActive,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := st.Source().Create(context.Background(), src); err != nil {
		t.Fatalf("seed: %v", err)
	}
	svc := service.New(st, snapshot.NewRegistry(), 60*time.Second, 24*time.Hour, "owner")
	return NewServer(svc)
}

func doJSON(t *testing.T, h http.Handler, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	s := newTestServer(t)
	rec := doJSON(t, s.Handler(), http.MethodGet, "/healthz", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}

func TestAcquireLifecycle(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()

	rec := doJSON(t, h, http.MethodPost, "/v1/leases", map[string]interface{}{
		"idempotency_key": "k1", "source_database_id": "src-1",
		"resource_type": "readonly_snapshot", "ttl_seconds": 3600,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("acquire: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.ID == "" {
		t.Fatalf("expected lease id")
	}

	rec = doJSON(t, h, http.MethodGet, "/v1/leases/"+resp.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: expected 200, got %d", rec.Code)
	}

	rec = doJSON(t, h, http.MethodPost, "/v1/leases/"+resp.ID+"/renew", map[string]int{"ttl_seconds": 7200})
	if rec.Code != http.StatusOK {
		t.Fatalf("renew: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/v1/leases/"+resp.ID+"/release", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release: expected 200, got %d", rec.Code)
	}

	rec = doJSON(t, h, http.MethodPost, "/v1/leases/"+resp.ID+"/release", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("repeat release: expected 200, got %d", rec.Code)
	}
}

func TestAcquireMissingIdempotency(t *testing.T) {
	s := newTestServer(t)
	rec := doJSON(t, s.Handler(), http.MethodPost, "/v1/leases", map[string]interface{}{
		"source_database_id": "src-1", "resource_type": "readonly_snapshot", "ttl_seconds": 3600,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}
