package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// errorPayload is the canonical JSON error body used for every non-2xx
// response. Fields are optional so handlers can include context like
// `required` for scope violations without inflating every response.
type errorPayload struct {
	Error    string `json:"error"`
	Required string `json:"required,omitempty"`
	Message  string `json:"message,omitempty"`
}

func writeError(w http.ResponseWriter, status int, code, message, required string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	b, _ := json.Marshal(errorPayload{Error: code, Message: message, Required: required})
	_, _ = w.Write(b)
	_, _ = w.Write([]byte("\n"))
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(body); err != nil {
		slog.Error("api: encode response", "err", err)
	}
}
