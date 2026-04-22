package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/steipete/wacli/internal/store"
	"github.com/steipete/wacli/internal/wa"
)

const (
	messagesDefaultLimit = 50
	messagesMaxLimit     = 500
	// previewMaxChars caps the text returned in list views. Full text is
	// always available via GET /v1/messages/{id}.
	previewMaxChars = 500
)

type messageSummary struct {
	ID              string    `json:"id"`
	ChatJID         string    `json:"chat_jid"`
	ChatName        string    `json:"chat_name,omitempty"`
	SenderJID       string    `json:"sender_jid,omitempty"`
	SenderName      string    `json:"sender_name,omitempty"`
	Direction       string    `json:"direction"`
	Timestamp       time.Time `json:"timestamp"`
	Type            string    `json:"type"`
	Text            string    `json:"text,omitempty"`
	DisplayText     string    `json:"display_text,omitempty"`
	QuotedMessageID string    `json:"quoted_message_id,omitempty"`
	HasMedia        bool      `json:"has_media"`
	MediaType       string    `json:"media_type,omitempty"`
	Snippet         string    `json:"snippet,omitempty"`
	Truncated       bool      `json:"truncated,omitempty"`
}

type listMessagesResponse struct {
	Messages   []messageSummary `json:"messages"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

// handleListMessages serves GET /v1/messages. When `q` is supplied, it
// runs a full-text search; otherwise it's a straight list.
func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	limit, cursor := paginationDefaults(r, messagesDefaultLimit, messagesMaxLimit)

	after, err := parseTimeParam(r, "since")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}
	before, err := parseTimeParam(r, "until")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}

	// Decode cursor as an RFC3339Nano timestamp — list/search returns
	// messages in descending ts order, so the cursor is the ts of the last
	// item from the previous page. Searches (with q) ignore the cursor
	// (FTS ranks by bm25, not time) and clients are expected to paginate
	// via time windows.
	if cursor != "" {
		raw, err := cursorDecode(cursor)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_cursor", "could not decode cursor", "")
			return
		}
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err == nil {
			before = &t
		}
	}

	chatJID := r.URL.Query().Get("chat")
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	msgType := r.URL.Query().Get("type")
	from := r.URL.Query().Get("from")

	var msgs []store.Message
	if query != "" {
		msgs, err = s.deps.Store.SearchMessages(store.SearchMessagesParams{
			Query:   query,
			ChatJID: chatJID,
			From:    from,
			Limit:   limit,
			After:   after,
			Before:  before,
			Type:    msgType,
		})
	} else {
		msgs, err = s.deps.Store.ListMessages(store.ListMessagesParams{
			ChatJID: chatJID,
			Limit:   limit,
			After:   after,
			Before:  before,
		})
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}

	out := make([]messageSummary, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, toMessageSummary(m, true))
	}

	resp := listMessagesResponse{Messages: out}
	if len(msgs) == limit && query == "" {
		resp.NextCursor = cursorEncode(msgs[len(msgs)-1].Timestamp.UTC().Format(time.RFC3339Nano))
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleGetMessage serves GET /v1/messages/{id}?chat=<jid>.
func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	chat := r.URL.Query().Get("chat")
	if id == "" || chat == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "id and chat are required", "")
		return
	}

	msg, err := s.deps.Store.GetMessage(chat, id)
	if err != nil {
		if store.IsNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "no such message", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, toMessageSummary(msg, false))
}

// handleGetMedia serves GET /v1/messages/{id}/media?chat=<jid>. Returns
// the raw bytes with proper Content-Type / Content-Disposition. If the
// media isn't downloaded yet and a live connection is available, the
// handler downloads it synchronously into the same path the CLI would use.
func (s *Server) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	chat := r.URL.Query().Get("chat")
	if id == "" || chat == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "id and chat are required", "")
		return
	}

	info, err := s.deps.Store.GetMediaDownloadInfo(chat, id)
	if err != nil {
		if store.IsNotFound(err) {
			writeError(w, http.StatusNotFound, "not_found", "no such message", "")
			return
		}
		writeError(w, http.StatusInternalServerError, "store_error", err.Error(), "")
		return
	}
	if info.MediaType == "" {
		writeError(w, http.StatusNotFound, "no_media", "message has no media attachment", "")
		return
	}

	localPath := strings.TrimSpace(info.LocalPath)
	if localPath == "" || !fileExists(localPath) {
		// Not downloaded yet; try to fetch now if we have the prerequisites.
		if info.DirectPath == "" || len(info.MediaKey) == 0 {
			writeError(w, http.StatusNotFound, "media_unavailable", "media metadata not yet synced", "")
			return
		}
		wa := s.deps.App.WA()
		if wa == nil || !wa.IsConnected() {
			writeError(w, http.StatusServiceUnavailable, "not_connected", "not connected to WhatsApp", "")
			return
		}
		target, err := s.deps.App.ResolveMediaOutputPath(info, "")
		if err != nil {
			writeError(w, http.StatusInternalServerError, "media_path_error", err.Error(), "")
			return
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			writeError(w, http.StatusInternalServerError, "media_path_error", err.Error(), "")
			return
		}
		if _, err := wa.DownloadMediaToFile(r.Context(), info.DirectPath, info.FileEncSHA256, info.FileSHA256, info.MediaKey, info.FileLength, info.MediaType, "", target); err != nil {
			writeError(w, http.StatusBadGateway, "download_failed", err.Error(), "")
			return
		}
		now := s.deps.NowFunc()
		_ = s.deps.Store.MarkMediaDownloaded(info.ChatJID, info.MsgID, target, now)
		localPath = target
	}

	f, err := os.Open(localPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "media_read_error", err.Error(), "")
		return
	}
	defer f.Close()

	if info.MimeType != "" {
		w.Header().Set("Content-Type", info.MimeType)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	filename := strings.TrimSpace(info.Filename)
	if filename == "" {
		filename = filepath.Base(localPath)
	}
	w.Header().Set("Content-Disposition", "inline; filename="+strconv.Quote(filename))
	if st, err := f.Stat(); err == nil {
		w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	}
	_, _ = io.Copy(w, f)
}

type sendMessageRequest struct {
	To         string `json:"to"`
	Text       string `json:"text,omitempty"`
	FileURL    string `json:"file_url,omitempty"`
	FileBase64 string `json:"file_base64,omitempty"`
	Filename   string `json:"filename,omitempty"`
	Caption    string `json:"caption,omitempty"`
	MimeType   string `json:"mime_type,omitempty"`
}

type sendMessageResponse struct {
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	To        string    `json:"to"`
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	var req sendMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "body must be JSON", "")
		return
	}
	req.To = strings.TrimSpace(req.To)
	if req.To == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "to is required", "")
		return
	}
	toJID, err := wa.ParseUserOrJID(req.To)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error(), "")
		return
	}

	hasText := strings.TrimSpace(req.Text) != ""
	hasFile := strings.TrimSpace(req.FileURL) != "" || strings.TrimSpace(req.FileBase64) != ""
	switch {
	case !hasText && !hasFile:
		writeError(w, http.StatusBadRequest, "invalid_request", "text, file_url, or file_base64 is required", "")
		return
	case hasText && hasFile:
		writeError(w, http.StatusBadRequest, "invalid_request", "send text or file, not both", "")
		return
	}

	if hasText {
		res, err := s.deps.App.SendText(r.Context(), toJID, req.Text)
		if err != nil {
			writeError(w, http.StatusBadGateway, "send_failed", err.Error(), "")
			return
		}
		writeJSON(w, http.StatusOK, sendMessageResponse{ID: res.MessageID, Timestamp: res.Timestamp, To: res.Chat.String()})
		return
	}

	// File path.
	data, fetchErr := loadFilePayload(r.Context(), &req)
	if fetchErr != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", fetchErr.Error(), "")
		return
	}
	filename := req.Filename
	if filename == "" {
		filename = "file.bin"
	}
	res, err := s.deps.App.SendFile(r.Context(), toJID, data, filename, req.Caption, req.MimeType)
	if err != nil {
		writeError(w, http.StatusBadGateway, "send_failed", err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, sendMessageResponse{ID: res.MessageID, Timestamp: res.Timestamp, To: res.Chat.String()})
}

// loadFilePayload resolves the file bytes from either base64 or a URL.
func loadFilePayload(ctx context.Context, req *sendMessageRequest) ([]byte, error) {
	if req.FileBase64 != "" {
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.FileBase64))
		if err != nil {
			return nil, errors.New("file_base64 is not valid base64")
		}
		return data, nil
	}
	// file_url: only http(s) URLs are accepted here. We deliberately do
	// NOT follow file:// or local paths (SSRF-ish; the agent should upload
	// explicit bytes if it has them).
	u := strings.TrimSpace(req.FileURL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return nil, errors.New("file_url must be http(s)")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, errors.New("failed to fetch file_url: " + resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 100*1024*1024)) // 100 MiB cap
}

func toMessageSummary(m store.Message, truncate bool) messageSummary {
	direction := "in"
	if m.FromMe {
		direction = "out"
	}
	text := m.Text
	truncated := false
	if truncate && len(text) > previewMaxChars {
		text = text[:previewMaxChars]
		truncated = true
	}

	s := messageSummary{
		ID:          m.MsgID,
		ChatJID:     m.ChatJID,
		ChatName:    m.ChatName,
		SenderJID:   m.SenderJID,
		Direction:   direction,
		Timestamp:   m.Timestamp,
		Type:        classifyMessageType(m),
		Text:        text,
		DisplayText: m.DisplayText,
		HasMedia:    m.MediaType != "",
		MediaType:   m.MediaType,
		Snippet:     m.Snippet,
		Truncated:   truncated,
	}
	return s
}

func classifyMessageType(m store.Message) string {
	if m.MediaType != "" {
		return m.MediaType
	}
	if m.Text != "" || m.DisplayText != "" {
		return "text"
	}
	return "unknown"
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
