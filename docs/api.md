# wacli HTTP API

`wacli serve` starts an HTTP/JSON API that exposes the same data and
operations the CLI commands work with. It's designed for a single
operator (the person who ran `wacli auth`) to grant scoped access to
external agents — e.g. an OpenClaw agent that needs read-only access
to messages and contacts.

Features this server does **not** include (by design):

- OAuth / JWT / refresh tokens
- Multi-user / multi-tenant concepts
- Webhooks / server-sent events
- Rate limiting
- A web UI

API keys are the only auth primitive. Keys are managed from the CLI.

---

## Quick start

```bash
# 1. Authenticate (only needed once per machine)
wacli auth

# 2. Create a scoped API key — this prints the plaintext key ONCE
wacli api-keys create --name openclaw --scopes 'read:*'
# → wacli_8kF3zN...

# 3. Start the server (binds to 127.0.0.1:8080 by default)
wacli serve

# 4. Call the API
curl -H "Authorization: Bearer wacli_8kF3zN..." http://127.0.0.1:8080/v1/me
```

---

## Authentication

Every request must include a bearer token:

```
Authorization: Bearer wacli_<opaque-base64url>
```

API keys are 32 random bytes, base64url-encoded (no padding), prefixed
with `wacli_`. The server stores only a SHA-256 hash; the plaintext is
shown exactly once at creation time.

### Error shape

All error responses are JSON:

```json
{ "error": "insufficient_scope", "required": "write:messages" }
```

| HTTP | `error` code            | When                                                            |
|------|-------------------------|-----------------------------------------------------------------|
| 401  | `missing_authorization` | `Authorization` header absent or not a `Bearer <token>`         |
| 401  | `invalid_key`           | Token doesn't match any stored key hash                         |
| 401  | `key_revoked`           | Key was revoked via `wacli api-keys revoke`                     |
| 401  | `key_expired`           | Key was created with `--expires` and the deadline has passed    |
| 403  | `insufficient_scope`    | Key is valid but lacks the scope required by this route         |
| 400  | `invalid_request`       | Missing / malformed query or body parameters                    |
| 404  | `not_found`             | Resource does not exist                                         |
| 500  | `internal_error`        | Panic or unexpected server-side failure                         |
| 502  | `send_failed`, …        | Upstream WhatsApp operation failed                              |
| 503  | `not_connected`         | The WhatsApp session is not currently connected                 |

---

## Scopes

Scopes are dot-namespaced `category:action` strings. A request is allowed
when **any** of the key's scopes match the route's required scope by
exact match or by wildcard:

| Scope              | Grants                                                          |
|--------------------|-----------------------------------------------------------------|
| `read:messages`    | Read/search messages, list chats                                |
| `read:contacts`    | Search/read contacts                                            |
| `read:groups`      | List/read groups (including participants)                       |
| `read:media`       | Download media attachments for messages                         |
| `write:messages`   | Send text, files, and media                                     |
| `write:groups`     | Rename groups, add/remove participants                          |
| `read:*`           | Every `read:<x>` scope above                                    |
| `write:*`          | Every `write:<x>` scope above                                   |
| `*`                | Every scope (both reads and writes)                             |

> Key management (`admin:keys`) is intentionally **CLI-only**. There is
> no API for creating/revoking keys — issue them from a terminal you
> already trust.

### Route → scope table

| Method | Path                                       | Required scope     |
|--------|--------------------------------------------|--------------------|
| GET    | `/v1/health`                               | — (any valid key)  |
| GET    | `/v1/me`                                   | — (any valid key)  |
| GET    | `/v1/messages`                             | `read:messages`    |
| GET    | `/v1/messages/{id}`                        | `read:messages`    |
| GET    | `/v1/messages/{id}/media`                  | `read:media`       |
| POST   | `/v1/messages`                             | `write:messages`   |
| GET    | `/v1/chats`                                | `read:messages`    |
| GET    | `/v1/chats/{jid}`                          | `read:messages`    |
| GET    | `/v1/contacts`                             | `read:contacts`    |
| GET    | `/v1/contacts/{jid}`                       | `read:contacts`    |
| GET    | `/v1/groups`                               | `read:groups`      |
| GET    | `/v1/groups/{jid}`                         | `read:groups`      |
| POST   | `/v1/groups/{jid}/rename`                  | `write:groups`     |
| POST   | `/v1/groups/{jid}/participants/add`        | `write:groups`     |
| POST   | `/v1/groups/{jid}/participants/remove`     | `write:groups`     |

The source of truth is [`internal/api/scopes.go`](../internal/api/scopes.go)
and the registration in [`internal/api/server.go`](../internal/api/server.go).

---

## Managing keys (CLI)

### Create

```bash
wacli api-keys create --name <label> --scopes <scope1,scope2,…> [--expires <duration>]
```

- `--name` — free-form label shown in `list` output.
- `--scopes` — comma-separated list of scopes (`read:*`, `write:messages`, …).
- `--expires` — duration until expiry. Accepts Go duration strings
  (`720h`, `15m`) and day/week suffixes (`30d`, `2w`). Default: `never`.

The plaintext key is printed to stdout on a single line so it's easy to
capture:

```bash
WACLI_KEY=$(wacli api-keys create --name openclaw --scopes 'read:*')
```

### List

```bash
wacli api-keys list           # table output
wacli --json api-keys list    # machine-readable
```

### Revoke

```bash
wacli api-keys revoke --id k_xxxxxxxx
```

Revocation is immediate — the next request with that key returns
`401 key_revoked`.

### Rotate

```bash
wacli api-keys rotate --id k_xxxxxxxx
```

Revokes the old key and issues a new one with the same `name` and
`scopes`. New plaintext is printed once.

---

## Endpoint reference

All list endpoints accept:

- `limit` (default 50, max 500)
- `cursor` (opaque string; pass back the `next_cursor` from the previous
  response to paginate)

All timestamps are RFC3339 in UTC.

### GET `/v1/health`

No scope required beyond a valid, non-revoked key.

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  http://127.0.0.1:8080/v1/health
```

```json
{
  "status": "ok",
  "connected": true,
  "store_path": "/Users/me/.wacli",
  "version": "0.5.0"
}
```

### GET `/v1/me`

Returns metadata about the API key presenting this request — useful for
agents to self-check their capabilities.

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  http://127.0.0.1:8080/v1/me
```

```json
{
  "key_id": "k_xw4ehjxk",
  "name": "openclaw",
  "scopes": ["read:*"],
  "created_at": "2026-04-22T17:01:27Z"
}
```

### GET `/v1/messages`

List or search messages.

Query parameters:

- `chat` — filter by chat JID (e.g. `5491112223344@s.whatsapp.net`)
- `q` — full-text query; runs the same FTS5/LIKE search as `wacli messages search`
- `from` — sender JID filter
- `since` / `until` — RFC3339 or `YYYY-MM-DD`
- `type` — media type filter (`image`, `video`, `audio`, `document`)
- `limit`, `cursor`

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/messages?q=invoice&limit=20"
```

```json
{
  "messages": [
    {
      "id": "3EB0ABC123",
      "chat_jid": "5491112223344@s.whatsapp.net",
      "chat_name": "Alice",
      "sender_jid": "5491112223344@s.whatsapp.net",
      "direction": "in",
      "timestamp": "2026-04-22T14:03:17Z",
      "type": "text",
      "text": "here's the invoice",
      "display_text": "here's the invoice",
      "has_media": false,
      "snippet": "here's the [invoice]"
    }
  ],
  "next_cursor": ""
}
```

> Text fields in list views are capped at 500 characters with
> `"truncated": true`. Fetch the individual message for the full body.

### GET `/v1/messages/{id}`

Full message detail.

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/messages/3EB0ABC123?chat=5491112223344@s.whatsapp.net"
```

### GET `/v1/messages/{id}/media`

Returns the raw media bytes. If the file hasn't been downloaded yet and
the WhatsApp session is connected, it's downloaded synchronously into
the same path `wacli media download` would use.

Requires scope `read:media`.

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  -o pic.jpg \
  "http://127.0.0.1:8080/v1/messages/3EB0ABC123/media?chat=5491112223344@s.whatsapp.net"
```

### POST `/v1/messages`

Send a text or file message.

Body:

```jsonc
{
  "to": "5491112223344",        // phone number or JID
  "text": "hello from the API"  // OR one of the file fields below
  // "file_base64": "...",
  // "file_url": "https://…",
  // "filename": "report.pdf",
  // "caption": "attached",
  // "mime_type": "application/pdf"
}
```

`file_url` must be `http(s)` — local paths and `file://` are rejected.

```bash
curl -X POST \
  -H "Authorization: Bearer $WACLI_KEY" \
  -H "Content-Type: application/json" \
  -d '{"to":"5491112223344","text":"hi"}' \
  http://127.0.0.1:8080/v1/messages
```

```json
{
  "id": "3EB0ZZZ777",
  "timestamp": "2026-04-22T17:05:01Z",
  "to": "5491112223344@s.whatsapp.net"
}
```

### GET `/v1/chats` and `/v1/chats/{jid}`

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/chats?q=alice"
```

### GET `/v1/contacts`

Requires `q`. Returns `jid`, `push_name`, `full_name`, `phone`, `alias`, `tags`.

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/contacts?q=alice"
```

### GET `/v1/contacts/{jid}`

```bash
curl -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/contacts/5491112223344@s.whatsapp.net"
```

### GET `/v1/groups` and `/v1/groups/{jid}`

`GET /v1/groups/{jid}` prefers a live WhatsApp round-trip when connected
so participant info is fresh. Falls back to the local store if not.

### POST `/v1/groups/{jid}/rename`

Body: `{"name": "New name"}`. Requires `write:groups`.

### POST `/v1/groups/{jid}/participants/add` and `/participants/remove`

Body: `{"participants": ["5491111111@s.whatsapp.net", "5492222222"]}`.
Requires `write:groups`.

---

## Deployment notes

### Binding

The server binds to `127.0.0.1` by default. Exposing it on `0.0.0.0`
requires an explicit flag and prints a warning at startup:

```bash
wacli serve --host 0.0.0.0 --port 8080
```

Only do this on a trusted network. Anyone who can reach the port and
possesses a valid API key can read/send as you.

### TLS

```bash
wacli serve --tls-cert cert.pem --tls-key key.pem
```

### Single-session constraint

`whatsmeow` only allows one active device session per login. `wacli serve`
acquires the same flock the CLI uses — you cannot run
`wacli serve` and `wacli sync --follow` simultaneously. `wacli serve`
runs its own sync loop in the background by default (`--sync`, default
`true`), so you don't need a separate sync process.

### Logs

All requests are logged as structured JSON to stderr, one line per
request:

```json
{"time":"…","level":"INFO","msg":"api request","request_id":"req_…","method":"GET","path":"/v1/me","status":200,"duration_ms":1,"key_id":"k_xw4ehjxk","scope_required":""}
```

Bearer tokens are **never** logged — only the key's short ID.
