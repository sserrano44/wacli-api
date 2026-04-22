package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/steipete/wacli/internal/store"
)

const (
	chatsDefaultLimit = 50
	chatsMaxLimit     = 500
)

type chatSummary struct {
	JID           string    `json:"jid"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`
	IsGroup       bool      `json:"is_group"`
	LastMessageAt time.Time `json:"last_message_at,omitempty"`
}

type listChatsResponse struct {
	Chats      []chatSummary `json:"chats"`
	NextCursor string        `json:"next_cursor,omitempty"`
}

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	limit, _ := paginationDefaults(r, chatsDefaultLimit, chatsMaxLimit)
	// store.ListChats supports a query filter; we expose it via `q`.
	q := strings.TrimSpace(r.URL.Query().Get("q"))

	chats, err := s.deps.Store.ListChats(q, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	out := make([]chatSummary, 0, len(chats))
	for _, c := range chats {
		out = append(out, toChatSummary(c))
	}
	writeJSON(w, http.StatusOK, listChatsResponse{Chats: out})
}

func (s *Server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	jid := r.PathValue("jid")
	if jid == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "jid is required", "")
		return
	}
	c, err := s.deps.Store.GetChat(jid)
	if err != nil {
		if store.IsNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "no such chat", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, toChatSummary(c))
}

func toChatSummary(c store.Chat) chatSummary {
	name := c.Name
	if name == "" {
		name = c.JID
	}
	return chatSummary{
		JID:           c.JID,
		Name:          name,
		Kind:          c.Kind,
		IsGroup:       c.Kind == "group",
		LastMessageAt: c.LastMessageTS,
	}
}
