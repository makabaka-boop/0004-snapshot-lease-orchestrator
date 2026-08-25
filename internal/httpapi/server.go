package httpapi

import (
	"net/http"

	"snapshot-lease/internal/service"
)

// Server wires routes to the service.
type Server struct {
	svc     *service.Service
	metrics http.Handler
}

// NewServer builds a server with the default (empty) metrics handler.
func NewServer(svc *service.Service) *Server {
	return &Server{svc: svc, metrics: http.NotFoundHandler()}
}

// WithMetrics installs a metrics handler served at /metrics.
func (s *Server) WithMetrics(h http.Handler) *Server {
	s.metrics = h
	return s
}

// Handler builds the HTTP mux with all routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealth)
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/v1/leases", s.handleLeasesCollection)
	mux.HandleFunc("/v1/leases/", s.handleLeaseItem)
	mux.HandleFunc("/v1/sources", s.handleSourcesCollection)
	mux.HandleFunc("/v1/sources/", s.handleSourceItem)
	return mux
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	s.metrics.ServeHTTP(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	if err := s.svc.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "database unhealthy")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
