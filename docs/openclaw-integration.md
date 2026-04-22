# OpenClaw integration

Minimal guide for pointing an OpenClaw agent at a local `wacli` instance.
The goal: the agent gets read-only access to your WhatsApp data — it can
search messages, look up contacts, list groups — but cannot send on your
behalf.

## 1. One-time setup

```bash
# Authenticate wacli if you haven't already
wacli auth

# Issue a read-only key for OpenClaw. --expires is optional but highly
# recommended.
wacli api-keys create \
  --name openclaw-read \
  --scopes 'read:*' \
  --expires 30d
# → wacli_8kF3zN...  (SAVE THIS — it is only shown once)
```

Store the plaintext key in OpenClaw's secret store (env var, 1Password,
whatever it already uses). wacli only keeps a SHA-256 hash, so losing it
means rotating.

## 2. Start the server

```bash
wacli serve  # binds to 127.0.0.1:8080 by default and runs sync in the background
```

If OpenClaw is running on the same machine, leave the default
`127.0.0.1`. If it needs to reach wacli over your LAN, use
`--host 0.0.0.0` and put the server behind an HTTPS reverse proxy or use
`--tls-cert` / `--tls-key`.

## 3. Point the agent at wacli

OpenClaw only needs the base URL and the bearer token:

```
WACLI_BASE_URL=http://127.0.0.1:8080
WACLI_API_KEY=wacli_8kF3zN...
```

Every request includes:

```
Authorization: Bearer wacli_8kF3zN...
```

## 4. Sanity-check with curl

```bash
export WACLI_KEY=wacli_8kF3zN...

# Verify the key and see what it's allowed to do.
curl -s -H "Authorization: Bearer $WACLI_KEY" \
  http://127.0.0.1:8080/v1/me | jq

# Pull the most recent messages.
curl -s -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/messages?limit=10" | jq

# Search messages.
curl -s -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/messages?q=invoice" | jq

# Look up a contact.
curl -s -H "Authorization: Bearer $WACLI_KEY" \
  "http://127.0.0.1:8080/v1/contacts?q=alice" | jq

# Any POST should 403 with a read:* key — good.
curl -s -X POST -H "Authorization: Bearer $WACLI_KEY" \
  -H "Content-Type: application/json" \
  -d '{"to":"123","text":"hi"}' \
  http://127.0.0.1:8080/v1/messages
# → {"error":"insufficient_scope","required":"write:messages"}
```

## 5. Revoke when the agent is gone

```bash
wacli api-keys list
wacli api-keys revoke --id k_xxxxxxxx
```

Revocation takes effect on the next request.

## Tips

- **Scope narrowly.** If the agent only needs message search, issue
  `read:messages` instead of `read:*`.
- **Rotate on a schedule.** `wacli api-keys rotate --id k_…` revokes the
  old key and returns a new plaintext.
- **Watch the logs.** `wacli serve` emits one structured log line per
  request with the key ID so you can see what the agent is doing.

See [`docs/api.md`](./api.md) for the full endpoint reference.
