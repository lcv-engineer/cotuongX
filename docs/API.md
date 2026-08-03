# HTTP API

Base URL: `http://<host>:8080`. All request and response bodies are JSON.
There is no authentication on the game endpoints yet — see Phase 6 of the
[roadmap](ROADMAP.md).

## Conventions

**Coordinates.** `x` is the file, 0–8, left to right. `y` is the rank, 0–9, from
black's home rank (`y=0`) to red's (`y=9`). Red moves first and by default is the
`player` seat.

**Actor vs side.** An *actor* is a seat — `player` or `ai`. A *side* is a colour —
`red` or `black`. `player_side` and `ai_side` on the session map between them, so
the human can be set up on either colour.

**Errors.** Every failure returns `{"error": "<message, in Vietnamese>"}` with a
status that says what kind of failure it was:

| Status | Meaning |
|---|---|
| 400 | Malformed body, unknown JSON field, bad session ID, missing parameter |
| 401 | `/hardware` called without a valid `X-Board-Token` |
| 404 | Session or piece does not exist |
| 405 | Wrong method for that path |
| 409 | Legal request, wrong moment — out of turn, opponent's piece, game over |
| 422 | Well-formed move that breaks the rules of Xiangqi |
| 429 | Rate limited (writes only); honour `Retry-After` |
| 503 | Server at session capacity |

The 409/422 split matters for clients: 422 means *that move is illegal*, 409
means *not now*.

---

## Sessions

### `GET /api/sessions`

Every live session, most recently updated first.

```json
[
  {
    "id": "match-01",
    "status": "playing",
    "turn": "ai",
    "move_count": 7,
    "updated_at": "2026-08-03T09:00:00Z",
    "difficulty": 4
  }
]
```

### `POST /api/sessions?session_id=<id>`

Creates a session, or resets it if the ID already exists. Omit `session_id` and
one is generated. Returns `201` with the full session.

Session IDs must match `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`. Anything else is
rejected with 400.

### `GET /api/sessions/{id}`

Returns the session, creating it if this is the first request for that ID — which
is what lets a viewer link be shared before the match starts.

```json
{
  "id": "match-01",
  "status": "playing",
  "turn": "ai",
  "player_side": "red",
  "ai_side": "black",
  "winner": "",
  "draw_reason": "",
  "auto_ai": false,
  "difficulty": 4,
  "created_at": "2026-08-03T09:00:00Z",
  "updated_at": "2026-08-03T09:01:12Z",
  "pieces": [
    { "id": "r-g", "side": "red", "kind": "general", "label": "帥", "x": 4, "y": 9, "alive": true }
  ],
  "moves": [
    {
      "id": 1,
      "actor": "player",
      "side": "red",
      "piece_id": "r-s3",
      "from": { "x": 4, "y": 6 },
      "to":   { "x": 4, "y": 5 },
      "captured": "",
      "path": [ { "x": 4, "y": 6 }, { "x": 4, "y": 5 } ],
      "started_at": "2026-08-03T09:01:12Z",
      "ended_at":   "2026-08-03T09:01:13.2Z",
      "note": ""
    }
  ],
  "last_move": { "…": "same shape as a moves entry" }
}
```

Captured pieces stay in `pieces` with `"alive": false`, so the viewer can render
the captured tray and piece IDs stay stable for the whole game.

**`status`** is one of:

| Value | Meaning |
|---|---|
| `waiting` | Opening position, no moves yet |
| `playing` | In progress |
| `check` | The side to move is in check |
| `checkmate` | The side to move is mated. `winner` holds the other actor |
| `stalemate` | The side to move has no legal move. **In Xiangqi that is a loss**, so `winner` is set |
| `draw` | Drawn. `draw_reason` is `repetition` or `move_limit` |

### `DELETE /api/sessions/{id}`

Removes the session. `204` on success, `404` if it was not there.

### `POST /api/sessions/{id}/reset`

Returns the session to the opening position.

---

## Playing

### `POST /api/sessions/{id}/moves`

```json
{
  "actor": "player",
  "piece_id": "r-s3",
  "from": { "x": 4, "y": 6 },
  "to":   { "x": 4, "y": 5 },
  "note": "optional"
}
```

- `actor` may be omitted, in which case it defaults to whoever is on turn.
- If `piece_id` is set it selects the piece and `from` is ignored. Otherwise the
  piece is looked up by `from`.
- Unknown fields are rejected with 400.

Returns the full updated session. The move is also pushed to every SSE subscriber.

### `GET /api/sessions/{id}/legal-moves?piece_id=<id>`

Every square that piece can legally reach, check rules included.

```json
{ "piece_id": "r-r1", "legal_moves": [ { "x": 0, "y": 8 }, { "x": 1, "y": 9 } ] }
```

An unknown or captured piece is not an error — it returns an empty array.

### `POST /api/sessions/{id}/ai-move`

Runs the engine for the AI seat and plays its choice. `409` if it is not the AI's
turn or the game is over.

```json
{
  "session": { "…": "full session" },
  "search": {
    "depth": 4,
    "score": 120,
    "nodes": 184203,
    "took_ms": 812,
    "from": { "x": 7, "y": 0 },
    "to":   { "x": 6, "y": 2 },
    "capture": false,
    "piece_id": "b-h2"
  }
}
```

`score` is in centipawn-equivalent units from the AI's point of view. Values
beyond ±1,000,000 indicate a forced mate.

### `POST /api/sessions/{id}/resign`

```json
{ "actor": "player" }
```

Ends the game in the other seat's favour. `409` if it is already over.

### `POST /api/sessions/{id}/config`

Per-session settings. Omitted fields are left unchanged.

```json
{ "difficulty": 4, "auto_ai": true }
```

| `difficulty` | Behaviour |
|---|---|
| 0 | Random legal move. Useful for hardware smoke tests — no thinking delay |
| 2 | Easy |
| 4 | Normal (default) |
| 6 | Hard |

Values are clamped to 0–8. Search time is additionally capped by
`COTUONGX_AI_BUDGET`, so a high difficulty degrades gracefully on slow hardware
rather than hanging.

With `auto_ai: true` the server plays the AI's reply automatically after each
player move, and pushes it over SSE.

---

## Live updates

### `GET /api/sessions/{id}/events`

A `text/event-stream`. The first frame is a snapshot; every state change sends
another frame. A comment heartbeat is sent every 20 seconds to keep proxies from
closing the connection.

```
data: {"type":"session.snapshot","session":{…}}

data: {"type":"session.updated","session":{…}}

: heartbeat
```

Every frame carries the **complete** session, not a delta. That is deliberate: a
viewer that falls behind has frames dropped rather than blocking the game, and
the next frame resynchronises it fully.

```js
const events = new EventSource(`/api/sessions/${id}/events`);
events.onmessage = (e) => render(JSON.parse(e.data).session);
```

---

## Hardware

### `POST /api/sessions/{id}/hardware`

The ingest endpoint for the physical board. The body is the same as `/moves`, but
`actor` is always inferred from whose turn it is — the board reports what
physically happened and does not need to know which seat is which.

Requires the `X-Board-Token` header when `COTUONGX_HARDWARE_TOKEN` is set. It
should always be set outside a private LAN.

```bash
curl -X POST http://board.local:8080/api/sessions/table-1/hardware \
  -H "Content-Type: application/json" \
  -H "X-Board-Token: $COTUONGX_HARDWARE_TOKEN" \
  -d '{"from":{"x":4,"y":6},"to":{"x":4,"y":5}}'
```

```json
{
  "session":    { "…": "full session" },
  "next_actor": "ai",
  "path": [ { "x": 4, "y": 6 }, { "x": 4, "y": 5 } ]
}
```

`next_actor` tells the firmware which side's indicator to light. `path` is the
waypoint list for the gantry: sliding pieces walk their file then their rank,
while horses and elephants get a dog-leg so the magnet never crosses an occupied
point.

A rejected move returns 422 with the reason in Vietnamese, which the firmware can
show or speak back to the player.

---

## Operations

### `GET /healthz`

```json
{ "status": "ok", "version": "v0.4.0", "uptime_s": 3812, "sessions": 4 }
```

### `GET /readyz`

Separate from `/healthz` so an orchestrator can drain an instance without
restarting it.

---

## Configuration

Every setting is an environment variable. Invalid values are all reported at
once at startup, so a bad deploy config is fixed in one pass.

| Variable | Default | Purpose |
|---|---|---|
| `COTUONGX_ADDR` | `:8080` | Listen address |
| `COTUONGX_STATIC_DIR` | `web/static` | Directory served under `/static` |
| `COTUONGX_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `COTUONGX_LOG_FORMAT` | `text` | `text` or `json` |
| `COTUONGX_MAX_SESSIONS` | `500` | Concurrent session cap |
| `COTUONGX_SESSION_TTL` | `2h` | Idle timeout before eviction |
| `COTUONGX_SWEEP_INTERVAL` | `5m` | How often idle sessions are reaped |
| `COTUONGX_AI_BUDGET` | `2s` | Maximum engine thinking time per move |
| `COTUONGX_HARDWARE_TOKEN` | *(unset)* | Required in `X-Board-Token` when set |
| `COTUONGX_ALLOWED_ORIGINS` | *(unset)* | Comma-separated CORS allow-list |
| `COTUONGX_RATE_LIMIT` | `20` | Sustained writes per second per IP; 0 disables |
| `COTUONGX_RATE_BURST` | `40` | Burst allowance per IP |
| `COTUONGX_ENABLE_SIMULATOR` | `true` | Serve the board simulator at `/simulator`. Turn it off on a public host — it can inject moves |

## Changes from the prototype API

| Before | Now |
|---|---|
| `POST /api/sessions/{id}/demo-step` | Removed. `POST /ai-move` plays a real move; `auto_ai` self-plays |
| Any actor could move any piece | 409 unless it is your turn and your piece |
| Every rejection was 400 | 404 / 409 / 422 by cause |
| No `side` on a move | `side` is included alongside `actor` |
| Stalemate meant a draw | Stalemate is a loss; `draw` is its own status with `draw_reason` |
| — | Added `DELETE /api/sessions/{id}`, `/resign`, `/config`, `/healthz`, `/readyz` |
