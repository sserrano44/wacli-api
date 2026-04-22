package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/steipete/wacli/internal/store"
	"github.com/steipete/wacli/internal/wa"
	"go.mau.fi/whatsmeow/types"
)

const (
	groupsDefaultLimit = 50
	groupsMaxLimit     = 500
)

type groupSummary struct {
	JID              string             `json:"jid"`
	Name             string             `json:"name"`
	OwnerJID         string             `json:"owner_jid,omitempty"`
	ParticipantCount int                `json:"participant_count"`
	Participants     []groupParticipant `json:"participants,omitempty"`
}

type groupParticipant struct {
	JID     string `json:"jid"`
	Role    string `json:"role,omitempty"`
	IsAdmin bool   `json:"is_admin"`
}

type listGroupsResponse struct {
	Groups     []groupSummary `json:"groups"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

// handleListGroups serves GET /v1/groups. Data is read from the local DB
// (populated by sync / refresh) — there's no live round-trip per request.
func (s *Server) handleListGroups(w http.ResponseWriter, r *http.Request) {
	limit, _ := paginationDefaults(r, groupsDefaultLimit, groupsMaxLimit)
	query := strings.TrimSpace(r.URL.Query().Get("q"))

	gs, err := s.deps.Store.ListGroups(query, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	out := make([]groupSummary, 0, len(gs))
	for _, g := range gs {
		out = append(out, toGroupSummary(g, nil))
	}
	writeJSON(w, http.StatusOK, listGroupsResponse{Groups: out})
}

// handleGetGroup serves GET /v1/groups/{jid}. Prefers a live GetGroupInfo
// call when connected (so participant info is fresh), falls back to the
// local store otherwise.
func (s *Server) handleGetGroup(w http.ResponseWriter, r *http.Request) {
	jid := r.PathValue("jid")
	if jid == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "jid is required", "")
		return
	}

	gjid, err := types.ParseJID(jid)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}

	// Try live info first; it's the only source with up-to-date participants.
	if waCli := s.deps.App.WA(); waCli != nil && waCli.IsConnected() {
		if info, err := waCli.GetGroupInfo(r.Context(), gjid); err == nil && info != nil {
			ps := make([]groupParticipant, 0, len(info.Participants))
			for _, p := range info.Participants {
				ps = append(ps, groupParticipant{
					JID:     p.JID.String(),
					Role:    participantRole(p),
					IsAdmin: p.IsAdmin || p.IsSuperAdmin,
				})
			}
			writeJSON(w, http.StatusOK, groupSummary{
				JID:              info.JID.String(),
				Name:             info.GroupName.Name,
				OwnerJID:         info.OwnerJID.String(),
				ParticipantCount: len(info.Participants),
				Participants:     ps,
			})
			return
		}
	}

	// Fall back to whatever the store knows.
	g, err := s.deps.Store.GetGroup(gjid.String())
	if err != nil {
		if store.IsNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "no such group", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, toGroupSummary(g, nil))
}

type renameGroupRequest struct {
	Name string `json:"name"`
}

func (s *Server) handleRenameGroup(w http.ResponseWriter, r *http.Request) {
	jid := r.PathValue("jid")
	gjid, err := types.ParseJID(jid)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}
	var req renameGroupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "body must be JSON", "")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name is required", "")
		return
	}
	if err := s.deps.App.EnsureAuthed(); err != nil {
		writeError(w, http.StatusPreconditionFailed, "not_authed", err.Error(), "")
		return
	}
	if err := s.deps.App.Connect(r.Context(), false, nil); err != nil {
		writeError(w, http.StatusServiceUnavailable, "not_connected", err.Error(), "")
		return
	}
	if err := s.deps.App.WA().SetGroupName(r.Context(), gjid, req.Name); err != nil {
		writeError(w, http.StatusBadGateway, "rename_failed", err.Error(), "")
		return
	}
	persistLiveGroup(s.deps.Store, s.deps.App, r, gjid)
	writeJSON(w, http.StatusOK, map[string]any{"jid": gjid.String(), "name": req.Name})
}

type participantsRequest struct {
	Participants []string `json:"participants"`
}

func (s *Server) handleAddParticipants(w http.ResponseWriter, r *http.Request) {
	s.doParticipants(w, r, wa.GroupParticipantAdd)
}

func (s *Server) handleRemoveParticipants(w http.ResponseWriter, r *http.Request) {
	s.doParticipants(w, r, wa.GroupParticipantRemove)
}

func (s *Server) doParticipants(w http.ResponseWriter, r *http.Request, action wa.GroupParticipantAction) {
	gjid, err := types.ParseJID(r.PathValue("jid"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}
	var req participantsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "body must be JSON", "")
		return
	}
	if len(req.Participants) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "participants is required", "")
		return
	}
	jids := make([]types.JID, 0, len(req.Participants))
	for _, p := range req.Participants {
		j, err := wa.ParseUserOrJID(p)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
			return
		}
		jids = append(jids, j)
	}
	if err := s.deps.App.EnsureAuthed(); err != nil {
		writeError(w, http.StatusPreconditionFailed, "not_authed", err.Error(), "")
		return
	}
	if err := s.deps.App.Connect(r.Context(), false, nil); err != nil {
		writeError(w, http.StatusServiceUnavailable, "not_connected", err.Error(), "")
		return
	}
	updated, err := s.deps.App.WA().UpdateGroupParticipants(r.Context(), gjid, jids, action)
	if err != nil {
		writeError(w, http.StatusBadGateway, "participants_failed", err.Error(), "")
		return
	}
	persistLiveGroup(s.deps.Store, s.deps.App, r, gjid)

	out := make([]groupParticipant, 0, len(updated))
	for _, p := range updated {
		out = append(out, groupParticipant{
			JID:     p.JID.String(),
			Role:    participantRole(p),
			IsAdmin: p.IsAdmin || p.IsSuperAdmin,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"jid": gjid.String(), "participants": out})
}

func participantRole(p types.GroupParticipant) string {
	switch {
	case p.IsSuperAdmin:
		return "superadmin"
	case p.IsAdmin:
		return "admin"
	default:
		return "member"
	}
}

func toGroupSummary(g store.Group, participants []groupParticipant) groupSummary {
	return groupSummary{
		JID:              g.JID,
		Name:             g.Name,
		OwnerJID:         g.OwnerJID,
		ParticipantCount: len(participants),
		Participants:     participants,
	}
}
