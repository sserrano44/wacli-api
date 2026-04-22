package api

// routeScope is the authoritative mapping between route (method + path
// pattern) and the scope required to access it. All routes MUST be listed
// here — the server registration code pulls required scopes from this
// table at startup, and any route not present is treated as no-scope
// (auth still required).
//
// Routes use Go 1.22+ ServeMux patterns ("METHOD /path/{param}").
var routeScopes = []routeScope{
	// Messages
	{"GET /v1/messages", "read:messages"},
	{"GET /v1/messages/{id}", "read:messages"},
	{"GET /v1/messages/{id}/media", "read:media"},
	{"POST /v1/messages", "write:messages"},

	// Chats
	{"GET /v1/chats", "read:messages"},
	{"GET /v1/chats/{jid}", "read:messages"},

	// Contacts
	{"GET /v1/contacts", "read:contacts"},
	{"GET /v1/contacts/{jid}", "read:contacts"},

	// Groups
	{"GET /v1/groups", "read:groups"},
	{"GET /v1/groups/{jid}", "read:groups"},
	{"POST /v1/groups/{jid}/rename", "write:groups"},
	{"POST /v1/groups/{jid}/participants/add", "write:groups"},
	{"POST /v1/groups/{jid}/participants/remove", "write:groups"},

	// System — auth required but no scope gate.
	{"GET /v1/health", ""},
	{"GET /v1/me", ""},
}

type routeScope struct {
	pattern string
	scope   string
}
