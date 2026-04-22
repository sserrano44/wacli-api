package api

import (
	"net/http"

	"github.com/steipete/wacli/internal/app"
	"github.com/steipete/wacli/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// persistLiveGroup refetches group info and upserts it into the store. It
// is best-effort — errors are swallowed since the caller already performed
// the primary mutation (rename / participant change).
func persistLiveGroup(db *store.DB, a *app.App, r *http.Request, jid types.JID) {
	waCli := a.WA()
	if waCli == nil || !waCli.IsConnected() {
		return
	}
	info, err := waCli.GetGroupInfo(r.Context(), jid)
	if err != nil || info == nil {
		return
	}
	_ = db.UpsertGroup(info.JID.String(), info.GroupName.Name, info.OwnerJID.String(), info.GroupCreated)
	var ps []store.GroupParticipant
	for _, p := range info.Participants {
		role := "member"
		switch {
		case p.IsSuperAdmin:
			role = "superadmin"
		case p.IsAdmin:
			role = "admin"
		}
		ps = append(ps, store.GroupParticipant{
			GroupJID: info.JID.String(),
			UserJID:  p.JID.String(),
			Role:     role,
		})
	}
	_ = db.ReplaceGroupParticipants(info.JID.String(), ps)
}
