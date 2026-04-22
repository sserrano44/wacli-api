package api

import (
	"net/http"
	"strings"

	"github.com/steipete/wacli/internal/store"
)

const (
	contactsDefaultLimit = 50
	contactsMaxLimit     = 500
)

type contactSummary struct {
	JID        string   `json:"jid"`
	PushName   string   `json:"push_name,omitempty"`
	FullName   string   `json:"full_name,omitempty"`
	Phone      string   `json:"phone,omitempty"`
	Alias      string   `json:"alias,omitempty"`
	IsBusiness bool     `json:"is_business,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

type listContactsResponse struct {
	Contacts   []contactSummary `json:"contacts"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

func (s *Server) handleListContacts(w http.ResponseWriter, r *http.Request) {
	limit, _ := paginationDefaults(r, contactsDefaultLimit, contactsMaxLimit)
	query := strings.TrimSpace(r.URL.Query().Get("q"))

	// SearchContacts requires a query; treat a missing query as "list some".
	// The store layer currently has no bare "list all contacts" — running
	// search with a single-character space-safe fallback would be wrong,
	// so instead we require q to be present for the collection endpoint.
	if query == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "q is required", "")
		return
	}

	cs, err := s.deps.Store.SearchContacts(query, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	out := make([]contactSummary, 0, len(cs))
	for _, c := range cs {
		out = append(out, toContactSummary(c))
	}
	writeJSON(w, http.StatusOK, listContactsResponse{Contacts: out})
}

func (s *Server) handleGetContact(w http.ResponseWriter, r *http.Request) {
	jid := r.PathValue("jid")
	if jid == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "jid is required", "")
		return
	}
	c, err := s.deps.Store.GetContact(jid)
	if err != nil {
		if store.IsNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "no such contact", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, toContactSummary(c))
}

func toContactSummary(c store.Contact) contactSummary {
	return contactSummary{
		JID:      c.JID,
		Phone:    c.Phone,
		FullName: c.Name,
		Alias:    c.Alias,
		Tags:     c.Tags,
	}
}
