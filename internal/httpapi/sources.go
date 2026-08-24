package httpapi

import (
	"net/http"
	"strings"

	"snapshot-lease/internal/domain"
	"snapshot-lease/internal/service"
)

type sourceUpsertRequest struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	DBName string `json:"db_name"`
	Engine string `json:"engine"`
}

type sourceStatusRequest struct {
	Status string `json:"status"`
}

type sourceResponse struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	DBName    string `json:"db_name"`
	Engine    string `json:"engine"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func toSourceResponse(s *domain.SourceDatabase) sourceResponse {
	return sourceResponse{
		ID:        s.ID,
		Name:      s.Name,
		Host:      s.Host,
		Port:      s.Port,
		DBName:    s.DBName,
		Engine:    s.Engine,
		Status:    s.Status,
		CreatedAt: s.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt: s.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

func (s *Server) handleSourcesCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		s.handleCreateSource(w, r)
	case http.MethodGet:
		s.handleListSources(w, r)
	default:
		w.Header().Set("Allow", http.MethodPost+", "+http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
}

func (s *Server) handleCreateSource(w http.ResponseWriter, r *http.Request) {
	var req sourceUpsertRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", "malformed request body")
		return
	}
	src, err := s.svc.CreateSource(r.Context(), service.CreateSourceRequest{
		ID:     req.ID,
		Name:   req.Name,
		Host:   req.Host,
		Port:   req.Port,
		DBName: req.DBName,
		Engine: req.Engine,
	})
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toSourceResponse(src))
}

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.svc.ListSources(r.Context())
	if err != nil {
		respondError(w, err)
		return
	}
	items := make([]sourceResponse, 0, len(sources))
	for _, src := range sources {
		items = append(items, toSourceResponse(src))
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"sources": items})
}

func (s *Server) handleSourceItem(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/v1/sources/")
	if id == "" {
		writeError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.handleGetSource(w, r, id)
	case http.MethodPatch:
		s.handlePatchSource(w, r, id)
	default:
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodPatch)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
}

func (s *Server) handleGetSource(w http.ResponseWriter, r *http.Request, id string) {
	src, err := s.svc.GetSource(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toSourceResponse(src))
}

func (s *Server) handlePatchSource(w http.ResponseWriter, r *http.Request, id string) {
	var req sourceStatusRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", "malformed request body")
		return
	}
	src, err := s.svc.UpdateSourceStatus(r.Context(), id, req.Status)
	if err != nil {
		respondError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toSourceResponse(src))
}
