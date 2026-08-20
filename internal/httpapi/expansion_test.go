package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/metrics"
	"snapshot-lease/internal/service"
	"snapshot-lease/internal/snapshot"
	"snapshot-lease/internal/store"
)

func TestListLeasesEndpoint(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()

	// Acquire two leases for alice.
	for _, key := range []string{"ka", "kb"} {
		rec := doJSON(t, h, http.MethodPost, "/v1/leases", map[string]interface{}{
			"idempotency_key": key, "source_database_id": "src-1",
			"resource_type": "readonly_snapshot", "ttl_seconds": 3600, "owner": "alice",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("acquire: expected 201, got %d", rec.Code)
		}
	}

	rec := doJSON(t, h, http.MethodGet, "/v1/leases?owner=alice", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: expected 200, got %d", rec.Code)
	}
	var body struct {
		Leases []struct {
			ID string `json:"id"`
		} `json:"leases"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Count != 2 || len(body.Leases) != 2 {
		t.Fatalf("expected 2 leases, got count=%d len=%d", body.Count, len(body.Leases))
	}
}

func TestSourcesEndpoints(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()

	rec := doJSON(t, h, http.MethodPost, "/v1/sources", map[string]interface{}{
		"name": "mysql-prod", "host": "10.0.0.1", "port": 3306,
		"db_name": "app", "engine": "mysql",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create source: expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var src struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &src); err != nil {
		t.Fatalf("decode source: %v", err)
	}

	rec = doJSON(t, h, http.MethodPatch, "/v1/sources/"+src.ID, map[string]string{"status": "disabled"})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch source: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var patched struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &patched); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if patched.Status != domain.SourceStatusDisabled {
		t.Fatalf("expected disabled, got %s", patched.Status)
	}

	rec = doJSON(t, h, http.MethodGet, "/v1/sources", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list sources: expected 200, got %d", rec.Code)
	}
}

func TestMetricsEndpoint(t *testing.T) {
	st, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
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
	reg := metrics.NewRegistry()
	svc.SetMetrics(reg)

	s := NewServer(svc).WithMetrics(metricsHandlerForTest(reg))
	h := s.Handler()

	// Trigger a metric increment so the registry has at least one counter.
	rec := doJSON(t, h, http.MethodPost, "/v1/leases", map[string]interface{}{
		"idempotency_key": "k1", "source_database_id": "src-1",
		"resource_type": "readonly_snapshot", "ttl_seconds": 3600,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("acquire: expected 201, got %d", rec.Code)
	}

	rec = doJSON(t, h, http.MethodGet, "/metrics", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics: expected 200, got %d", rec.Code)
	}
	if rec.Body.Len() == 0 {
		t.Fatalf("expected non-empty metrics body")
	}
}

func metricsHandlerForTest(r *metrics.Registry) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_ = r.Write(w)
	})
}
