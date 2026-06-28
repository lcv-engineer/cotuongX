# cotuongX

Prototype backend and online viewer for a smart physical Xiangqi board.

## Run

```powershell
go run ./cmd/server
```

Open:

```text
http://localhost:8080/view?session_id=demo
```

## What is included

- Go backend using only the standard library.
- In-memory game sessions keyed by `session_id`.
- REST endpoints for session state, reset, demo moves, and move ingestion.
- Server-Sent Events stream for live online viewing.
- Static web viewer with player/AI perspective switch, board visualization, captured slots, move timeline, and animated motion path.

## API

```text
GET  /api/sessions/{session_id}
GET  /api/sessions/{session_id}/events
POST /api/sessions/{session_id}/reset
POST /api/sessions/{session_id}/demo-step
POST /api/sessions/{session_id}/moves
```

Example move:

```json
{
  "actor": "player",
  "from": { "x": 4, "y": 6 },
  "to": { "x": 4, "y": 5 },
  "note": "sensor-confirmed human move"
}
```
# cotuongX
