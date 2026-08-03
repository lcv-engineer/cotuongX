# Firmware contract

What the physical board must do to work with the cotuongX server.

**You can develop and verify all of this without any hardware.** Run the server
and open <http://localhost:8080/simulator>. That page stands in for the board:
it reads occupancy, reports moves over the real protocol, drives a simulated
gantry along the real waypoint list, and shows every request and response in a
wire log. Build against the simulator first; the physical board should then be a
drop-in replacement.

## The division of labour

The board is a **sensor and an actuator**. It holds no rules and no game state.

| The board does | The server does |
|---|---|
| Detect which points are occupied | Decide whether a move is legal |
| Report a detected move | Track whose turn it is |
| Light the turn LED | Choose the machine's reply |
| Sound the buzzer on rejection | Plan the gantry's route |
| Drive the gantry along a given route | Detect check, mate and draws |

This split is deliberate. Rules change, the engine improves, draw conditions get
added — none of that should require reflashing a board that is glued into a
table.

## The one endpoint that matters

```
POST /api/sessions/{session_id}/hardware
Content-Type: application/json
X-Board-Token: <shared secret, when the server has one configured>
```

```json
{
  "from": { "x": 4, "y": 6 },
  "to":   { "x": 4, "y": 5 },
  "note": "sensor-confirmed move"
}
```

Three things the board deliberately does **not** send:

- **No `actor`.** The board does not know which seat is human. The server infers
  it from whose turn it is.
- **No `piece_id`.** Reed switches report occupancy, not identity. The server
  knows what is standing on each point.
- **No legality claim.** Report what physically happened, even when it looks
  wrong. Letting the server reject it is what produces a useful error message.

### Success

```json
{
  "session":    { "...": "the complete game state" },
  "next_actor": "ai",
  "path": [ {"x":1,"y":9}, {"x":1,"y":8}, {"x":2,"y":8}, {"x":2,"y":7} ]
}
```

- `next_actor` — which side's LED to light: `player` or `ai`.
- `path` — the waypoint list for the gantry, described below.
- `session.status` — `playing`, `check`, `checkmate`, `stalemate` or `draw`. Use
  it to drive the end-of-game indicator.

### Rejection

| Status | Meaning | What the board should do |
|---|---|---|
| 401 | Bad or missing `X-Board-Token` | Stop and flag a configuration fault. Do not retry in a loop |
| 404 | No piece on the reported origin square | Sensor fault or desync — resynchronise (below) |
| 409 | Not this side's turn, or the game is over | Buzz; the human moved out of turn |
| 422 | The move breaks the rules | Buzz and show `error`; ask for the piece back |
| 429 | Rate limited | Back off for the `Retry-After` interval |

```json
{ "error": "nước đi không hợp lệ: chân mã bị chặn tại C8" }
```

`error` is written for a human, in Vietnamese. Show it on a display or speak it —
it is far more useful than a generic beep, and it is why the board should not
try to pre-judge legality itself.

## Driving the gantry

`path` is a list of points to traverse in order, always starting on the origin
square and ending on the destination.

Sliding pieces walk their file and then their rank. Horses and elephants get a
dog-leg so the magnet never passes under an occupied point:

```
Horse b1 → c3 returns:  B1 → B2 → C2 → C3
```

Move only along ranks and files between consecutive waypoints — never diagonally
between two of them, because that is exactly where the route was planned to
avoid a collision.

**Captures first.** When `session.last_move.captured` is non-empty, sweep the
captured piece off to the tray *before* moving the capturing piece in, or the
two will collide on the destination point.

The server assumes a move takes about 1.2 seconds (`started_at` to `ended_at`)
purely so the web viewer's animation looks right. The board is not held to that;
take the time the mechanism needs.

## Reading the board

Detecting a move from occupancy changes:

1. A point that was occupied becomes empty → a piece has been **lifted**. Note it
   and start a debounce window.
2. An empty point becomes occupied → the piece has been **placed**. Report
   `from` = the lifted point, `to` = the placed point.
3. The lifted point becomes occupied again → the human changed their mind.
   Report nothing.

For a **capture**, the human lifts the captured piece first, then their own, then
places. Two lifts followed by one place means the point that received the piece
was the captured one; report `from` = the attacker's origin, `to` = that point.

**Debounce.** People hover, hesitate and adjust. A lift that resolves in under
roughly 150 ms is noise, not a move. Getting this wrong is the most likely source
of phantom moves, and it is the single hardest part of the firmware — which is
why the simulator has a fault-injection button for it.

## Staying in sync

The server is authoritative, but the *physical* board is the real world. When
they disagree — a piece knocked over, a missed step, a power blip mid-move — do
not guess.

1. On boot and after any error, `GET /api/sessions/{id}` and compare
   `session.pieces` (where `alive` is true) against sensed occupancy.
2. If they match, carry on.
3. If they do not, **stop, light the fault indicator, and ask a human to restore
   the position shown**. Never move pieces to force agreement: a wrong guess
   silently corrupts a game that a person is in the middle of playing.

Keep an SSE subscription to `GET /api/sessions/{id}/events` so moves made in the
web viewer reach the board too. Every frame carries the entire session, so a
dropped frame is self-healing — the next one resynchronises everything.

## Security

Set `COTUONGX_HARDWARE_TOKEN` on the server and send the matching
`X-Board-Token`. Without it, anyone who can reach the server can inject moves.

Store the token in flash, not in source. Prefer HTTPS if the board and server are
not on the same trusted LAN.

## Not yet specified

These are Phase 7 items in the [roadmap](ROADMAP.md), deliberately left open
until there is hardware to test against:

- **Full-board state reporting.** Sending sensed occupancy and letting the server
  diff it would remove a whole class of desync, and is likely to replace
  move-diffing on the board entirely. Design the firmware so this is an easy
  change.
- **Idempotency.** A retried report after a network blip can currently be applied
  twice. A client-supplied move token will fix this server-side; until then, do
  not retry a request whose response you did not see — resynchronise instead.
- **Calibration and homing** endpoints for the gantry.
- **Protocol versioning.** There is no version field yet; assume one is coming.

## Suggested build order

1. Wire the sensor matrix. Print occupancy over serial and confirm it matches the
   pieces by hand. No networking yet.
2. Point the board at the server and report moves. Watch them appear in the web
   viewer. Compare your traffic against the simulator's wire log.
3. Handle rejections: buzzer and message. Play a deliberately illegal move.
4. Add the gantry and follow `path`. Test a capture, a horse move and an elephant
   move — those are the routes with dog-legs.
5. Add the resync check on boot, then pull the power mid-move and confirm it
   recovers.

Steps 2 and 3 can be finished entirely against the simulator, before any
mechanism exists.
