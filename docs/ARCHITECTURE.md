# Architecture

## What cotuongX is

A physical Xiangqi (cờ tướng) board with sensors under the points and a gantry
that moves the pieces. The board reports what a human played; the server decides
whether it was legal, works out the machine's reply, and tells the gantry where
to move. Anyone with the session link watches the game live in a browser.

The server is the single source of truth. The board is a sensor and an actuator;
it holds no rules and no game state.

```
   ┌────────────────┐   POST /hardware      ┌──────────────────────────┐
   │ Physical board │ ────────────────────► │                          │
   │  reed switches │                       │       cotuongX server    │
   │  gantry + LEDs │ ◄──────────────────── │                          │
   └────────────────┘   move + gantry path  │  ┌────────────────────┐  │
                                            │  │ internal/xiangqi   │  │
   ┌────────────────┐   REST + SSE          │  │ rules · AI · state │  │
   │  Web viewer    │ ◄───────────────────► │  └────────────────────┘  │
   │  any browser   │                       │  ┌────────────────────┐  │
   └────────────────┘                       │  │ internal/store     │  │
                                            │  │ sessions · fan-out │  │
                                            │  └────────────────────┘  │
                                            └──────────────────────────┘
```

## Package layout

The dependency graph is a straight line. Nothing points back up it.

```
cmd/server              wiring, config, signals, graceful shutdown
  └── internal/httpapi  routing, middleware, JSON, SSE
        └── internal/store    session lifecycle, locking, event fan-out
              └── internal/xiangqi   board, rules, game state, search
        └── internal/config   environment parsing
```

### `internal/xiangqi` — the domain

Pure logic: no I/O, no HTTP, no goroutines, no clock beyond `time.Now` for move
timestamps. Every function takes a `*Game` the caller exclusively owns.

| File | Holds |
|---|---|
| `types.go` | `Cell`, `Piece`, `Move`, `Game`, and the constants that form the JSON contract |
| `board.go` | Opening array, occupancy index, `Clone`, make/unmake, Zobrist hashing, gantry path planning |
| `rules.go` | Per-kind movement, check detection, legal-move generation |
| `game.go` | `ApplyMove` — validation, commit, status and draw-rule transitions |
| `ai.go` | Evaluation and the alpha-beta search |

Two design choices carry most of the weight:

**An occupancy index.** `Game.grid[y][x]` holds `1 + index into Pieces`, or 0.
This turns "what is on this square" from a linear scan over 32 pieces into an
array read. It is unexported, so it never appears in JSON, and `Rebuild()`
restores it after any external mutation.

**Make/unmake instead of clone.** The search visits millions of positions. Each
`MakeMove` returns an `Undo` that `UnmakeMove` reverses exactly, including the
grid. `TestMakeUnmakeRestoresPosition` and `TestSearchRestoresThePosition` guard
this: a single leaked move would corrupt every later request on that session.

Together these give roughly 4 million legal-move-tree nodes per second, which is
what makes a depth-4 search feasible inside a two-second budget.

### `internal/store` — the only place with locks

Owns `map[string]*entry` behind one `sync.RWMutex`, plus the set of SSE
subscribers per session.

Three rules keep it honest:

1. **Reads hand out clones.** `Get` returns `game.Clone()`, so a caller can never
   mutate live state by accident. This applies to `LegalMoves` too, which looks
   like a pure read but is not: enumerating legal moves has to make and unmake
   every candidate to test whether it exposes the general. Running that on live
   state under a read lock is a data race, and was one until `-race` in CI caught
   it.
2. **The AI thinks without the lock.** `AIMove` clones, searches on the clone,
   then submits the chosen move through the normal `ApplyMove` path. A two-second
   think never blocks another session. Because `ApplyMove` re-validates, a
   concurrent move that invalidates the engine's choice fails cleanly instead of
   corrupting the board.
3. **Broadcast never blocks.** Sends to subscriber channels are non-blocking. A
   viewer that stops reading drops frames rather than stalling the mover's
   request — safe, because every frame carries the entire session state, so the
   next one resynchronises whatever was missed.

Sessions are capped (`MaxSessions`) and evicted after an idle TTL by a janitor
goroutine. Sessions with a connected viewer are never evicted.

### `internal/httpapi` — transport

Routing uses Go's method-and-wildcard `ServeMux` patterns, so a wrong method
returns 405 without any hand-written dispatch.

Middleware order, outermost first:

```
Recover → AccessLog → SecurityHeaders → CORS → RateLimit → mux
```

`Recover` is outermost so a panic anywhere still produces a response and does not
take down every other in-flight game. The `recorder` that `AccessLog` wraps the
`ResponseWriter` in forwards `Flush()` — without that, SSE would buffer forever.

Rate limiting is a per-IP token bucket applied to mutating methods only. Reads
and the event stream are exempt: a spectator refreshing the board should never be
throttled, and a stream is one request for the life of a match.

## Concurrency model

| Actor | Runs where | Touches |
|---|---|---|
| HTTP handler | per-request goroutine | store (locked), never a live `*Game` |
| AI search | request goroutine, or a detached one when `auto_ai` is set | a private clone only |
| SSE writer | per-connection goroutine | its own channel |
| Janitor | one goroutine for process lifetime | store (locked) |

Deadlock avoidance: `broadcast` takes the read lock, so every writer releases the
write lock *before* broadcasting. Channel closes happen under the write lock while
sends happen under the read lock, which is what makes send-on-closed-channel
impossible.

## Data model

State is in memory and does not survive a restart. That is a deliberate
limitation of the current phase, not an oversight — see Phase 5 in
[ROADMAP.md](ROADMAP.md).

A `Game` carries the full piece list including captured pieces (`alive: false`),
so the viewer can render the captured tray and piece IDs stay stable for the
whole match. Every SSE frame carries the complete `Game` rather than a delta,
which is what makes dropped frames self-healing.

## Rules worth knowing

The engine implements the full rule set, verified against published perft counts
(44 / 1,920 / 79,666 / 3,290,240 for depths 1–4 from the opening array).

Two points where Xiangqi differs from Western chess, and where the code differs
from what a chess-trained reader expects:

- **No legal move means you lose**, whether or not you are in check. The status
  distinguishes `checkmate` from `stalemate` so the UI can word the result, but
  both award the win to the opponent.
- **The flying general.** Two generals may not face each other down an otherwise
  empty file. This is checked inside `InCheck`, so it constrains ordinary moves
  as well as general moves.

Draws are declared on threefold repetition (Zobrist-hashed positions) and on 120
plies without a capture. Perpetual-check adjudication — where the repeating side
loses rather than the game being drawn — is not implemented; see Phase 8.

## Security posture

| Surface | Control |
|---|---|
| Session IDs | `^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`, rejected at the store boundary |
| Viewer XSS | Lobby builds DOM nodes with `textContent`; CSP forbids inline script |
| `/hardware` | Optional `X-Board-Token`; the server warns loudly at startup when unset |
| Request floods | Per-IP token bucket on writes; session cap; 64 KiB body limit |
| Unknown JSON fields | Rejected (`DisallowUnknownFields`) |
| Memory growth | Session cap plus idle eviction; bounded subscriber buffers |
| Directory listing | `/static/` returns 404 for directories |

The threat model assumes the server may be exposed on a LAN with untrusted
clients. It does **not** yet assume a hostile public internet: there is no
authentication, no per-session authorisation, and any client that knows a session
ID can move for either side. That is Phase 6 work.

## Testing strategy

| Layer | Approach |
|---|---|
| Rules | Perft against published node counts — one wrong number means one wrong rule |
| Rules | Table-driven per-piece cases, each with the reason it should be rejected |
| Search | Mate-in-one, free capture, avoid hanging, position restored after search |
| Store | Fake clock for eviction, concurrency test asserting an exact accepted-move count |
| API | Real store behind a real router via `httptest`; asserts distinct status codes |

CI runs everything under `-race` on Linux, Windows and macOS, plus `-shuffle=on`
so tests cannot silently depend on each other's order.
