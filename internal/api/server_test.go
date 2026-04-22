package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steipete/wacli/internal/app"
	"github.com/steipete/wacli/internal/apikeys"
	"github.com/steipete/wacli/internal/store"
)

// testHarness bundles everything a test needs to drive the API server
// against an ephemeral SQLite DB + an App. No WhatsApp connection is
// opened — handlers that require it (send, group mutations) are covered
// only for their 4xx / precondition paths here.
type testHarness struct {
	t      *testing.T
	app    *app.App
	db     *store.DB
	server *httptest.Server
}

func newTestHarness(t *testing.T) *testHarness {
	t.Helper()

	dir := t.TempDir()
	a, err := app.New(app.Options{StoreDir: dir})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(func() { a.Close() })

	// Seed some data so read handlers have something to return.
	chat := "555@s.whatsapp.net"
	if err := a.DB().UpsertChat(chat, "dm", "Alice", time.Now()); err != nil {
		t.Fatalf("UpsertChat: %v", err)
	}
	if err := a.DB().UpsertContact(chat, "555", "AlicePush", "Alice Wonderland", "Alice", ""); err != nil {
		t.Fatalf("UpsertContact: %v", err)
	}
	_ = a.DB().UpsertMessage(store.UpsertMessageParams{
		ChatJID:    chat,
		ChatName:   "Alice",
		MsgID:      "m1",
		SenderJID:  chat,
		SenderName: "Alice",
		Timestamp:  time.Now().Add(-2 * time.Hour),
		FromMe:     false,
		Text:       "hello from alice",
	})
	_ = a.DB().UpsertMessage(store.UpsertMessageParams{
		ChatJID:    chat,
		ChatName:   "Alice",
		MsgID:      "m2",
		SenderJID:  "",
		SenderName: "me",
		Timestamp:  time.Now().Add(-1 * time.Hour),
		FromMe:     true,
		Text:       "reply from me",
	})
	_ = a.DB().UpsertGroup("g1@g.us", "GroupOne", "owner@s.whatsapp.net", time.Now().Add(-24*time.Hour))

	srv, err := New(Deps{
		App:      a,
		Store:    a.DB(),
		APIKeys:  a.DB(),
		StoreDir: dir,
		Version:  "test",
		Logger:   slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("api.New: %v", err)
	}

	h := &testHarness{
		t:      t,
		app:    a,
		db:     a.DB(),
		server: httptest.NewServer(srv.Handler()),
	}
	t.Cleanup(h.server.Close)
	return h
}

// createKey returns a plaintext bearer token for a new key with the given
// scopes. The record is returned for assertions that need to inspect it.
func (h *testHarness) createKey(name string, scopes []string, expires time.Time) (string, apikeys.Record) {
	h.t.Helper()
	plaintext, err := apikeys.GenerateKey()
	if err != nil {
		h.t.Fatalf("GenerateKey: %v", err)
	}
	id, err := apikeys.GenerateID()
	if err != nil {
		h.t.Fatalf("GenerateID: %v", err)
	}
	rec, err := h.db.CreateAPIKey(apikeys.CreateParams{
		ID:        id,
		Name:      name,
		KeyHash:   apikeys.HashKey(plaintext),
		KeyPrefix: apikeys.DisplayPrefix(plaintext),
		Scopes:    scopes,
		ExpiresAt: expires,
	})
	if err != nil {
		h.t.Fatalf("CreateAPIKey: %v", err)
	}
	return plaintext, rec
}

func (h *testHarness) request(t *testing.T, method, path, bearer string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, h.server.URL+path, nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := h.server.Client().Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	return resp
}

func decodeJSON(t *testing.T, body io.Reader, v any) {
	t.Helper()
	if err := json.NewDecoder(body).Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

func readJSONError(t *testing.T, resp *http.Response) errorPayload {
	t.Helper()
	var p errorPayload
	decodeJSON(t, resp.Body, &p)
	_ = resp.Body.Close()
	return p
}

// ---- Auth paths (401) ----

func TestAuth_MissingHeader(t *testing.T) {
	h := newTestHarness(t)
	resp := h.request(t, "GET", "/v1/health", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := readJSONError(t, resp).Error; got != "missing_authorization" {
		t.Fatalf("error = %q, want missing_authorization", got)
	}
}

func TestAuth_BadPrefix(t *testing.T) {
	h := newTestHarness(t)
	req, _ := http.NewRequest("GET", h.server.URL+"/v1/health", nil)
	req.Header.Set("Authorization", "Token abc")
	resp, err := h.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := readJSONError(t, resp).Error; got != "missing_authorization" {
		t.Fatalf("error = %q, want missing_authorization", got)
	}
}

func TestAuth_UnknownKey(t *testing.T) {
	h := newTestHarness(t)
	unknown, _ := apikeys.GenerateKey()
	resp := h.request(t, "GET", "/v1/health", unknown)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := readJSONError(t, resp).Error; got != "invalid_key" {
		t.Fatalf("error = %q, want invalid_key", got)
	}
}

func TestAuth_RevokedKey(t *testing.T) {
	h := newTestHarness(t)
	key, rec := h.createKey("t", []string{"read:*"}, time.Time{})
	if err := h.db.RevokeAPIKey(rec.ID); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	resp := h.request(t, "GET", "/v1/health", key)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := readJSONError(t, resp).Error; got != "key_revoked" {
		t.Fatalf("error = %q, want key_revoked", got)
	}
}

func TestAuth_ExpiredKey(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("t", []string{"read:*"}, time.Now().Add(-time.Minute))
	resp := h.request(t, "GET", "/v1/health", key)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := readJSONError(t, resp).Error; got != "key_expired" {
		t.Fatalf("error = %q, want key_expired", got)
	}
}

// ---- Scope path (403) ----

func TestScope_InsufficientReturns403(t *testing.T) {
	h := newTestHarness(t)
	// read:messages key trying to send a message
	key, _ := h.createKey("ro", []string{"read:messages"}, time.Time{})
	req, _ := http.NewRequest("POST", h.server.URL+"/v1/messages", strings.NewReader(`{"to":"12345","text":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	body := readJSONError(t, resp)
	if body.Error != "insufficient_scope" {
		t.Fatalf("error = %q, want insufficient_scope", body.Error)
	}
	if body.Required != "write:messages" {
		t.Fatalf("required = %q, want write:messages", body.Required)
	}
}

// ---- Happy paths ----

func TestMe_ReturnsKeyMetadata(t *testing.T) {
	h := newTestHarness(t)
	key, rec := h.createKey("openclaw", []string{"read:*"}, time.Time{})
	resp := h.request(t, "GET", "/v1/me", key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", resp.StatusCode, readBody(t, resp))
	}
	var out meResponse
	decodeJSON(t, resp.Body, &out)
	_ = resp.Body.Close()
	if out.KeyID != rec.ID {
		t.Errorf("key_id = %q, want %q", out.KeyID, rec.ID)
	}
	if out.Name != "openclaw" {
		t.Errorf("name = %q, want openclaw", out.Name)
	}
	if len(out.Scopes) != 1 || out.Scopes[0] != "read:*" {
		t.Errorf("scopes = %v, want [read:*]", out.Scopes)
	}
}

func TestHealth_Responds(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("t", []string{"read:*"}, time.Time{})
	resp := h.request(t, "GET", "/v1/health", key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var out healthResponse
	decodeJSON(t, resp.Body, &out)
	_ = resp.Body.Close()
	if out.Status != "ok" {
		t.Errorf("status = %q, want ok", out.Status)
	}
}

func TestListMessages_HappyPath(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("t", []string{"read:messages"}, time.Time{})
	resp := h.request(t, "GET", "/v1/messages?chat=555@s.whatsapp.net", key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", resp.StatusCode, readBody(t, resp))
	}
	var out listMessagesResponse
	decodeJSON(t, resp.Body, &out)
	_ = resp.Body.Close()
	if len(out.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(out.Messages))
	}
	// Newest first: m2 then m1
	if out.Messages[0].ID != "m2" || out.Messages[1].ID != "m1" {
		t.Errorf("message order: %q %q, want m2 m1", out.Messages[0].ID, out.Messages[1].ID)
	}
	if out.Messages[0].Direction != "out" {
		t.Errorf("m2 direction = %q, want out", out.Messages[0].Direction)
	}
}

func TestGetMessage_HappyPath(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("t", []string{"read:messages"}, time.Time{})
	resp := h.request(t, "GET", "/v1/messages/m1?chat=555@s.whatsapp.net", key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", resp.StatusCode, readBody(t, resp))
	}
	var m messageSummary
	decodeJSON(t, resp.Body, &m)
	_ = resp.Body.Close()
	if m.ID != "m1" || !strings.Contains(m.Text, "hello") {
		t.Errorf("unexpected message: %+v", m)
	}
}

func TestListContacts_HappyPath(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("t", []string{"read:contacts"}, time.Time{})
	resp := h.request(t, "GET", "/v1/contacts?q=Alice", key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", resp.StatusCode, readBody(t, resp))
	}
	var out listContactsResponse
	decodeJSON(t, resp.Body, &out)
	_ = resp.Body.Close()
	if len(out.Contacts) != 1 {
		t.Fatalf("contacts = %d, want 1", len(out.Contacts))
	}
	if out.Contacts[0].JID != "555@s.whatsapp.net" {
		t.Errorf("contact jid = %q", out.Contacts[0].JID)
	}
}

func TestListContacts_WrongScope(t *testing.T) {
	h := newTestHarness(t)
	// read:messages is NOT read:contacts
	key, _ := h.createKey("t", []string{"read:messages"}, time.Time{})
	resp := h.request(t, "GET", "/v1/contacts?q=Alice", key)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
}

func TestListGroups_HappyPath(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("t", []string{"read:*"}, time.Time{})
	resp := h.request(t, "GET", "/v1/groups", key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", resp.StatusCode, readBody(t, resp))
	}
	var out listGroupsResponse
	decodeJSON(t, resp.Body, &out)
	_ = resp.Body.Close()
	if len(out.Groups) != 1 || out.Groups[0].JID != "g1@g.us" {
		t.Errorf("unexpected groups: %+v", out.Groups)
	}
}

func TestReadStar_GrantsAllReadsRejectsWrites(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("readonly", []string{"read:*"}, time.Time{})

	// All GETs succeed.
	for _, path := range []string{
		"/v1/health",
		"/v1/me",
		"/v1/messages?chat=555@s.whatsapp.net",
		"/v1/messages/m1?chat=555@s.whatsapp.net",
		"/v1/chats",
		"/v1/chats/555@s.whatsapp.net",
		"/v1/contacts?q=Alice",
		"/v1/contacts/555@s.whatsapp.net",
		"/v1/groups",
	} {
		t.Run("GET "+path, func(t *testing.T) {
			resp := h.request(t, "GET", path, key)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("GET %s: status = %d, want 200 (body=%s)", path, resp.StatusCode, readBody(t, resp))
			}
		})
	}

	// All POSTs get 403.
	for _, path := range []string{
		"/v1/messages",
		"/v1/groups/g1@g.us/rename",
		"/v1/groups/g1@g.us/participants/add",
		"/v1/groups/g1@g.us/participants/remove",
	} {
		t.Run("POST "+path, func(t *testing.T) {
			req, _ := http.NewRequest("POST", h.server.URL+path, strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/json")
			resp, err := h.server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("POST %s: status = %d, want 403 (body=%s)", path, resp.StatusCode, readBody(t, resp))
			}
		})
	}
}

func TestMediaPreview_NoMediaReturns404(t *testing.T) {
	h := newTestHarness(t)
	key, _ := h.createKey("t", []string{"read:*"}, time.Time{})
	resp := h.request(t, "GET", "/v1/messages/m1/media?chat=555@s.whatsapp.net", key)
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404 (no media)", resp.StatusCode)
	}
}

// Guard against future breakage of the last_used write path.
func TestLastUsedIsTouched(t *testing.T) {
	h := newTestHarness(t)
	key, rec := h.createKey("t", []string{"read:*"}, time.Time{})
	resp := h.request(t, "GET", "/v1/health", key)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	// The middleware touches last_used asynchronously; poll briefly.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, err := h.db.GetAPIKeyByID(rec.ID)
		if err == nil && !got.LastUsedAt.IsZero() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Errorf("last_used was not updated within deadline")
}

// ---- Helpers ----

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return string(b)
}

// Ensure the filepath import is used (silences unused-import lint if we
// later remove it from handlers_messages.go).
var _ = filepath.Base
