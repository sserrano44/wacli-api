package api

import (
	"net/http"
	"time"
)

type healthResponse struct {
	Status    string `json:"status"`
	Connected bool   `json:"connected"`
	StorePath string `json:"store_path"`
	Version   string `json:"version,omitempty"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	connected := false
	if wa := s.deps.App.WA(); wa != nil {
		connected = wa.IsConnected()
	}
	writeJSON(w, http.StatusOK, healthResponse{
		Status:    "ok",
		Connected: connected,
		StorePath: s.deps.StoreDir,
		Version:   s.deps.Version,
	})
}

type meResponse struct {
	KeyID     string    `json:"key_id"`
	Name      string    `json:"name"`
	Scopes    []string  `json:"scopes"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	rec := apiKeyFrom(r.Context())
	resp := meResponse{
		KeyID:     rec.ID,
		Name:      rec.Name,
		Scopes:    rec.Scopes,
		CreatedAt: rec.CreatedAt,
	}
	if !rec.ExpiresAt.IsZero() {
		t := rec.ExpiresAt
		resp.ExpiresAt = &t
	}
	writeJSON(w, http.StatusOK, resp)
}
