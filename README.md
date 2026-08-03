# cotuongX

A smart physical Xiangqi (cờ tướng) board that plays back — and a live web viewer
so anyone with the link can watch the game as it happens.

The server holds the rules, the game state and the AI opponent. The board reports
what a human physically played and moves its own pieces where the server tells it
to. Sensors and motors decide nothing.

```
Physical board  ──POST /hardware──►  cotuongX  ──SSE──►  Any browser
  sensors + gantry                rules · AI · state      live viewer
```

## Quick start

Needs only the Go toolchain — there are no third-party dependencies.

```bash
go run ./cmd/server
```

Then open:

| Page | What it is |
|---|---|
| <http://localhost:8080/view?session_id=demo> | The live viewer — play here |
| <http://localhost:8080/sessions> | Lobby: every active game |
| <http://localhost:8080/simulator> | **Board simulator** — stands in for the physical board |

The simulator lets you develop and demo the entire hardware loop with no
hardware at all: sensors, gantry, LEDs, buzzer, fault injection, and a wire log
showing the exact protocol a board controller has to speak. See
[docs/FIRMWARE.md](docs/FIRMWARE.md).

To share a public link for free, without renting anything, see
[docs/DEPLOYMENT.md](docs/DEPLOYMENT.md).

Or with Docker:

```bash
docker compose up --build
```

```bash
make help   # every developer task
make ci     # everything the pipeline checks
```

## What it does

- **The complete rule set** — palace, river, chân mã, mắt tượng, cannon screens,
  the flying general, check, mate, and the Xiangqi convention that a side with no
  legal move *loses*. Verified against published perft counts to depth 4
  (3,290,240 nodes).
- **A real opponent** — alpha-beta search with quiescence, iterative deepening
  and a time budget, at four difficulty levels. Level 0 plays randomly, which is
  useful for testing hardware without waiting on a search.
- **Live viewing** — Server-Sent Events push every change to every watcher.
  Share the session URL and they see the board move in real time.
- **A hardware ingest endpoint** — the board posts the move it detected; the
  server replies with the legality verdict, whose turn it is next, and the
  waypoint path for the gantry.
- **Sessions** — many concurrent games, each with its own link, listed in a lobby.

## Playing

Click one of your pieces and the legal destinations light up. Click one to move.
`AI Move` makes the machine reply; tick **AI tự động đi** and it replies on its
own after every move you make.

Difficulty, resignation and the board perspective flip are all in the left panel.

## API

Full reference in [docs/API.md](docs/API.md).

```text
GET    /api/sessions                        list sessions
POST   /api/sessions?session_id=<id>        create or reset
GET    /api/sessions/{id}                   full state (creates on demand)
DELETE /api/sessions/{id}                   remove
POST   /api/sessions/{id}/reset             back to the opening position
POST   /api/sessions/{id}/moves             play a move
GET    /api/sessions/{id}/legal-moves       legal squares for one piece
POST   /api/sessions/{id}/ai-move           let the engine reply
POST   /api/sessions/{id}/resign            concede
POST   /api/sessions/{id}/config            difficulty, auto-AI
GET    /api/sessions/{id}/events            live stream (SSE)
POST   /api/sessions/{id}/hardware          ingest from the physical board
GET    /healthz  /readyz                    operations
```

```bash
# Play red's centre soldier forward one point
curl -X POST http://localhost:8080/api/sessions/demo/moves \
  -H 'Content-Type: application/json' \
  -d '{"from":{"x":4,"y":6},"to":{"x":4,"y":5}}'
```

Coordinates: `x` is the file 0–8 left to right, `y` is the rank 0–9 from black's
home rank down to red's.

## Configuration

Everything is an environment variable; the defaults are fine for local use. The
full table is in [docs/API.md](docs/API.md#configuration).

```bash
COTUONGX_ADDR=:9000 \
COTUONGX_AI_BUDGET=5s \
COTUONGX_LOG_FORMAT=json \
COTUONGX_HARDWARE_TOKEN=$(openssl rand -hex 32) \
  go run ./cmd/server
```

Set `COTUONGX_HARDWARE_TOKEN` whenever the server is reachable from anywhere
other than a private LAN — without it the `/hardware` endpoint is unauthenticated,
and the server says so loudly at startup.

## Project layout

```
cmd/server            wiring, config, graceful shutdown
internal/xiangqi      board, rules, game state, search   — pure, no I/O
internal/store        sessions, locking, event fan-out   — the only place with locks
internal/httpapi      routing, middleware, JSON, SSE
internal/config       environment parsing
web/static            the viewer, the lobby and the board simulator
docs/                 architecture, API, roadmap, firmware, deployment
```

[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) explains why it is split this way and
how concurrency is handled.

## Status and direction

Phases 1–4 are done: the rule engine, the viewer, the AI opponent and the
hardware endpoint, then a hardening pass that added the real search engine, the
test suite and the delivery pipeline.

Next is persistence, then human-vs-human play, then the firmware contract.
[docs/ROADMAP.md](docs/ROADMAP.md) has the full plan, including the defects Phase 4
found and what each future phase must deliver to be considered done.

**Not there yet**: state is in memory and does not survive a restart, and there is
no authentication — anyone with a session ID can move for either side. Both are
scheduled, in Phases 5 and 6.

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md). The short version: branch off `main`, keep
`make ci` green, and never break perft.
