# Roadmap

## The end goal

> A physical Xiangqi board that plays back. You sit down, move a piece with your
> hand, and the machine moves its own — while anyone you send the link to watches
> the game live from a browser, on any device, anywhere.

Everything below is judged against that sentence. A phase earns its place by
moving the product closer to it, not by being interesting to build.

Three properties have to hold at every phase, because they are the ones that are
expensive to retrofit:

1. **The server is the only authority on the rules.** The board reports physical
   events; it never decides what is legal.
2. **Every state change reaches every viewer.** One transport, one payload shape,
   no divergence between what the board sees and what the browser sees.
3. **A green pipeline means it is shippable.** Tests, lint, vulnerability scan,
   image build and a signed artifact — on every commit, not before a demo.

---

## Status

| Phase | Scope | State |
|---|---|---|
| 1 | Rule engine | ✅ Done |
| 2 | Viewer UX | ✅ Done |
| 3 | AI opponent + hardware ingest | ✅ Done |
| 4 | **Hardening, real engine, SDLC** | ✅ **This phase** |
| 5 | Persistence and replay | ⬜ Next |
| 6 | Accounts and human-vs-human | ⬜ Planned |
| 7 | Firmware contract and reliability | ⬜ Planned |
| 8 | Engine strength and full rules | ⬜ Planned |
| 9 | Observability and scale | ⬜ Planned |
| 10 | Product polish | ⬜ Planned |

---

## Phase 4 — Hardening, real engine, SDLC ✅

The prototype worked but could not be trusted, and had no process around it. This
phase fixes both.

**Defects found and fixed**

| Defect | Impact | Fix |
|---|---|---|
| No turn or ownership check | Any client could move the opponent's pieces and move twice in a row — verified against the running server | `ApplyMove` validates actor-on-turn and piece-side ownership |
| Stored XSS via session ID | `session_id=<img src=x onerror=…>` was accepted and rendered into the lobby with `innerHTML` | ID allow-list at the store boundary, DOM-building lobby, strict CSP with no inline script |
| Unbounded session growth | Anyone could exhaust memory by creating sessions in a loop | `MaxSessions` cap plus idle-TTL eviction |
| `GetOrCreate` race | Two viewers opening a new session ID simultaneously could wipe each other's game | Lookup and insert under one lock |
| Alpha-beta root bug | Fail-low moves returned the current best score as a *bound*; comparing bounds for equality let the engine randomly pick a losing move over a mate | Only a strict improvement replaces the best move; variety comes from shuffling the move list instead |
| Stalemate scored as a draw | Wrong under Xiangqi rules | A side with no legal move loses; `checkmate` and `stalemate` are reported separately for wording only |
| Panic killed the process | One bad request ended every live game | Recovery middleware |
| Data race in `LegalMoves` | It ran under a *read* lock but mutates the board while testing candidates, racing every concurrent reader. Caught by `-race` in CI, not reproducible on the dev machine | Compute on a clone |
| Search budget never enforced | The deadline check was `nodes % 2048 == 0`, but `quiesce` also increments `nodes`, so the counter stepped straight over the multiple. A 150ms budget ran 5.5s | A countdown counter, checked in both `negamax` and `quiesce`; overshoot is now ~4ms |

**Delivered**

- Rule engine verified by perft against published node counts to depth 4
- Alpha-beta search with quiescence, iterative deepening and a time budget,
  replacing the random mover — four difficulty levels, level 0 keeps random play
  for hardware smoke tests
- Draw detection: threefold repetition (Zobrist) and the 120-ply no-capture rule
- Package split into `xiangqi` / `store` / `httpapi` / `config`
- Environment-driven configuration, structured logging, `/healthz`, `/readyz`,
  graceful shutdown
- Rate limiting, body-size limits, security headers, optional `/hardware` token
- Test suite at ~80% overall, ~93% on the engine
- CI on three operating systems under `-race`, CodeQL, `govulncheck`, Dependabot
- Multi-arch container image (amd64 + arm64), tagged releases with checksummed
  binaries including `linux/arm` for the Raspberry Pi

**Known gaps carried forward**: no persistence, no authentication, no
perpetual-check adjudication.

---

## Phase 5 — Persistence and replay ⬜

*Goal: a game survives a restart, and a finished game can be watched again.*

The current store is a map. That is fine for a demo and wrong for a board sitting
in a café.

| Deliverable | Notes |
|---|---|
| `Repository` interface behind the store | In-memory implementation stays the default so tests keep running without a database |
| SQLite backend | One file, no server to operate — the right fit for a Raspberry Pi next to the board |
| Move-log persistence | Append-only; the position is rebuilt by replaying moves, so the log is the source of truth |
| Crash recovery on boot | Unfinished sessions reload; the board resyncs from the reported piece positions |
| Replay endpoint and viewer scrubber | `GET /api/sessions/{id}/replay`, step through move by move |
| Import/export | Standard Xiangqi notation, so games leave the system in a format other tools read |

**Done when**: killing the server mid-game and restarting it leaves the board and
every connected viewer on the same position, with the full move list intact.

**Risks**: the move log must capture everything needed to rebuild state,
including draw-rule counters. Persisting a position snapshot alongside every Nth
move keeps recovery cheap.

---

## Phase 6 — Accounts and human-vs-human ⬜

*Goal: two people, two boards, one game.*

Today anyone holding a session ID can move for either side. That is the single
largest gap between this and something usable in public.

| Deliverable | Notes |
|---|---|
| Session ownership tokens | Issued on creation; required to move. Spectators still need nothing |
| Seat claiming | `POST /api/sessions/{id}/seats` — take red or black; the AI fills any unclaimed seat |
| Remote opponents | Two servers, or two boards on one server, playing the same match |
| Optional accounts | OAuth or magic-link; anonymous play stays possible |
| Clocks | Per-side time control, enforced server-side |
| Spectator/participant split | Read-only viewers cannot mutate anything |

**Done when**: two people on separate physical boards play a full game, and a
third person watching the link cannot influence it.

**Depends on**: Phase 5 (an account with no game history is not worth much).

---

## Phase 7 — Firmware contract and reliability ⬜

*Goal: the physical board is trustworthy, including when it is wrong.*

The current `/hardware` endpoint accepts a move and returns a path. Real hardware
needs considerably more than that.

| Deliverable | Notes |
|---|---|
| ~~Board simulator~~ | ✅ Done early, at `/simulator`. Stands in for the physical board — sensors, gantry, LEDs, buzzer, fault injection and a wire log — so the whole hardware loop is developable and demonstrable before any hardware exists |
| ~~Firmware contract~~ | ✅ Drafted in [FIRMWARE.md](FIRMWARE.md), including a suggested build order. Protocol versioning still open |
| Versioned firmware protocol | Explicit protocol version in every message |
| Full-board state reporting | The board sends occupancy, not just a move — the server diffs it. Removes a whole class of desync |
| Desync detection and recovery | When the physical board disagrees with the server, halt and ask a human rather than guessing |
| Illegal-move feedback | Buzzer and LED when a human plays something illegal, with the reason |
| Gantry path validation | Confirm the planned route is collision-free before moving; today `PlanPath` assumes it is |
| Piece lift/hover handling | Debounce a lifted piece so hesitation is not read as a move |
| Calibration and homing endpoints | Plus a rest position for the gantry |
| Idempotent ingest | A retried move after a network blip must not be applied twice |

**Done when**: the board completes a full game with a deliberately induced sensor
fault and a network drop, and recovers from both without human intervention
beyond acknowledging a prompt.

**Risks**: this phase is where most schedule slip will happen. Sensor noise and
mechanical tolerance are not solvable in software alone.

---

## Phase 8 — Engine strength and complete rules ⬜

*Goal: the machine plays well enough to be worth playing, and follows every rule.*

| Deliverable | Notes |
|---|---|
| Transposition table | Zobrist hashing already exists; this is the single largest strength gain available |
| Killer and history heuristics | Better move ordering means deeper search in the same budget |
| Opening book | Even a small one removes the weakest, most repetitive part of current play |
| Tuned evaluation | Piece-square tables per phase, king safety, cannon-behind-screen, connected chariots |
| Perpetual-check adjudication | The repeating side loses; today the game is drawn. This is the last real rule gap |
| Perpetual-chase rules | Long chase (長捉) — the most intricate part of the Asian rule sets |
| Endgame tablebases | Common endings solved exactly |
| Strength benchmark | Fixed suite of positions with expected best moves, tracked in CI so strength never silently regresses |

**Done when**: the engine beats the current depth-6 build in a 100-game match at
equal time control, and perft-equivalent rule tests cover perpetual check.

---

## Phase 9 — Observability and scale ⬜

*Goal: run more than one board, and know when something is wrong before a user says so.*

| Deliverable | Notes |
|---|---|
| Prometheus metrics | Sessions, moves, search depth and duration, SSE subscribers, dropped frames |
| OpenTelemetry tracing | Move → validation → search → broadcast, end to end |
| Structured audit log | Every move, with the actor and origin |
| Horizontal scale | Session affinity or a shared pub/sub so SSE works behind more than one instance |
| Dashboards and alerts | Shipped as code, not clicked together |
| Load test in CI | Guards the latency budget as features land |

**Done when**: a synthetic 100-concurrent-board load runs for an hour inside the
latency budget, with a dashboard that would have caught any failure.

---

## Phase 10 — Product polish ⬜

*Goal: something people choose to use.*

| Deliverable | Notes |
|---|---|
| PWA / mobile viewer | Installable, works on a phone at the table |
| Internationalisation | Vietnamese and English at minimum; the UI is currently Vietnamese-only in places and English in others |
| Accessibility pass | Keyboard-only play, screen-reader board description, WCAG AA contrast |
| Move annotation and analysis | Show what the engine thought, and where a human went wrong |
| Tournaments and ratings | Elo, ladders, scheduled matches |
| Board themes and piece sets | Including traditional and high-contrast |

---

## Sequencing

```
Phase 4 ──► Phase 5 ──► Phase 6 ──► Phase 9 ──► Phase 10
  (done)   persistence   accounts   observability   polish
              │
              └──► Phase 7 (firmware)   ─┐
              └──► Phase 8 (engine)     ─┴─► independent, parallelisable
```

Phases 7 and 8 do not depend on 5 or 6 and can run in parallel with them — they
touch different parts of the system and different skills. Phase 9 is deliberately
placed after 6, because instrumenting a system whose shape is still changing
means instrumenting it twice.

## How a phase is run

1. An issue per deliverable, labelled with its phase.
2. A branch per deliverable off `main`: `feature/<phase>-<slug>`.
3. A PR that fills in the template, including how it was verified.
4. CI green — including perft for anything touching the rules.
5. Squash-merge; the phase closes when every issue in it is closed.
6. Tag `vN.M.0`, which builds the release and publishes the image.

See [CONTRIBUTING.md](../CONTRIBUTING.md) for the mechanics.
