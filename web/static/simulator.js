// ---------------------------------------------------------------------------
// cotuongX board simulator
//
// This page pretends to BE the physical board. It deliberately restricts itself
// to what real hardware can know:
//
//   - Reed switches report occupancy, not piece identity. The simulator only
//     ever sends coordinates, never a piece_id.
//   - The board does not know which seat is which, so it never sends `actor`.
//   - Legality is decided entirely by the server; the board only reacts to the
//     answer (light an LED, sound the buzzer, drive the gantry).
//
// Piece glyphs are drawn from the server's state purely so a human can read the
// screen. Firmware would not have them.
// ---------------------------------------------------------------------------

const BOARD_W = 9;
const BOARD_H = 10;
const STORAGE_KEY = "cotuongx.simulator";

const state = {
  session: null,
  sessionID: "demo",
  token: "",
  lifted: null,      // { x, y, label, side } — the piece currently in the air
  busy: false,       // gantry running, or a request in flight
  offlineUntil: 0,   // fault injection: pretend the network is down
  events: null,      // EventSource
};

const els = {
  board:        document.querySelector("#board"),
  gantry:       document.querySelector("#gantry"),
  boardHint:    document.querySelector("#boardHint"),
  sessionId:    document.querySelector("#sessionId"),
  boardToken:   document.querySelector("#boardToken"),
  autoGantry:   document.querySelector("#autoGantry"),
  reconnectBtn: document.querySelector("#reconnectBtn"),
  viewerLink:   document.querySelector("#viewerLink"),
  ledRed:       document.querySelector("#ledRed"),
  ledBlack:     document.querySelector("#ledBlack"),
  ledBusy:      document.querySelector("#ledBusy"),
  ledError:     document.querySelector("#ledError"),
  indicatorMsg: document.querySelector("#indicatorMsg"),
  wireLog:      document.querySelector("#wireLog"),
  clearLog:     document.querySelector("#clearLog"),
  copyLog:      document.querySelector("#copyLog"),
  faultDuplicate: document.querySelector("#faultDuplicate"),
  faultIllegal:   document.querySelector("#faultIllegal"),
  faultGhost:     document.querySelector("#faultGhost"),
  faultOffline:   document.querySelector("#faultOffline"),
};

const cellName = (c) => `${String.fromCharCode(65 + c.x)}${c.y + 1}`;
const wait = (ms) => new Promise((r) => setTimeout(r, ms));

// ---------------------------------------------------------------------------
// Wire log — the point of the whole page
// ---------------------------------------------------------------------------
function logEntry(kind, title, payload) {
  const entry = document.createElement("div");
  entry.className = `wire-entry ${kind}`;

  const head = document.createElement("div");
  head.className = "wire-head";
  const when = new Date().toLocaleTimeString("vi-VN", { hour12: false });
  head.textContent = `${when}  ${title}`;
  entry.appendChild(head);

  if (payload !== undefined) {
    const body = document.createElement("pre");
    body.className = "wire-body";
    body.textContent = typeof payload === "string" ? payload : JSON.stringify(payload, null, 2);
    entry.appendChild(body);
  }

  els.wireLog.prepend(entry);
  while (els.wireLog.childElementCount > 60) {
    els.wireLog.lastElementChild.remove();
  }
}

// ---------------------------------------------------------------------------
// Indicators — the board's LEDs and buzzer
// ---------------------------------------------------------------------------
function setIndicators({ turn, busy, error, message }) {
  const playerSide = state.session?.player_side ?? "red";
  const over = ["checkmate", "stalemate", "draw"].includes(state.session?.status);

  els.ledRed.classList.toggle("on", !over && turn === "player" && playerSide === "red");
  els.ledBlack.classList.toggle("on", !over && turn === "ai");
  els.ledBusy.classList.toggle("on", Boolean(busy));
  els.ledError.classList.toggle("on", Boolean(error));

  if (message) els.indicatorMsg.textContent = message;
}

function buzz(reason) {
  setIndicators({ turn: state.session?.turn, error: true, message: `⚠ ${reason}` });
  els.ledError.classList.add("buzzing");
  setTimeout(() => {
    els.ledError.classList.remove("buzzing", "on");
  }, 1600);
}

// ---------------------------------------------------------------------------
// Board rendering — occupancy plus a glyph so a human can follow along
// ---------------------------------------------------------------------------
function pieceAt(x, y) {
  return state.session?.pieces.find((p) => p.alive && p.x === x && p.y === y);
}

function renderBoard() {
  const frag = document.createDocumentFragment();
  const last = state.session?.last_move;

  for (let y = 0; y < BOARD_H; y++) {
    for (let x = 0; x < BOARD_W; x++) {
      const cell = document.createElement("div");
      cell.className = "cell";
      cell.dataset.x = String(x);
      cell.dataset.y = String(y);
      cell.title = cellName({ x, y });

      if (last) {
        if (last.from.x === x && last.from.y === y) cell.classList.add("last-from");
        if (last.to.x === x && last.to.y === y) cell.classList.add("last-to");
      }

      const piece = pieceAt(x, y);
      const isLifted = state.lifted && state.lifted.x === x && state.lifted.y === y;

      if (piece && !isLifted) {
        const node = document.createElement("div");
        node.className = `piece ${piece.side}`;
        node.textContent = piece.label;
        cell.appendChild(node);
        cell.classList.add("occupied");
      } else if (isLifted) {
        // Sensor sees the square go empty the moment the piece is lifted.
        cell.classList.add("lifted-from");
      }

      if (state.lifted && !isLifted) cell.classList.add("droppable");

      cell.addEventListener("click", () => onCellClick(x, y));
      frag.appendChild(cell);
    }
  }
  els.board.replaceChildren(frag);
}

// ---------------------------------------------------------------------------
// Lift and place — how a human actually moves on a sensor board
// ---------------------------------------------------------------------------
function onCellClick(x, y) {
  if (state.busy) {
    buzz("Tay máy đang chạy, chờ một chút");
    return;
  }

  const piece = pieceAt(x, y);

  if (!state.lifted) {
    if (!piece) return; // nothing to lift
    state.lifted = { x, y, label: piece.label, side: piece.side };
    els.boardHint.innerHTML =
      `Đã nhấc <strong>${piece.label}</strong> khỏi <strong>${cellName({ x, y })}</strong>. ` +
      `Bấm ô đích để đặt xuống, hoặc bấm lại ô cũ để huỷ.`;
    logEntry("sensor", `SENSOR  ${cellName({ x, y })} → trống (nhấc quân)`);
    renderBoard();
    return;
  }

  // Putting it back where it came from: no move happened.
  if (state.lifted.x === x && state.lifted.y === y) {
    logEntry("sensor", `SENSOR  ${cellName({ x, y })} → có quân (đặt lại chỗ cũ, không tính nước đi)`);
    state.lifted = null;
    resetHint();
    renderBoard();
    return;
  }

  const from = { x: state.lifted.x, y: state.lifted.y };
  const to = { x, y };
  logEntry("sensor", `SENSOR  ${cellName(to)} → có quân (đặt xuống)`);
  state.lifted = null;
  renderBoard();
  reportMove(from, to);
}

function resetHint() {
  els.boardHint.innerHTML =
    "Bấm vào quân của bạn để <strong>nhấc lên</strong>, rồi bấm ô đích để <strong>đặt xuống</strong>.";
}

// ---------------------------------------------------------------------------
// The wire protocol
// ---------------------------------------------------------------------------
function hardwareURL() {
  return `/api/sessions/${encodeURIComponent(state.sessionID)}/hardware`;
}

async function reportMove(from, to, opts = {}) {
  if (Date.now() < state.offlineUntil) {
    logEntry("error", "NETWORK  không gửi được — đang giả lập mất mạng");
    buzz("Mất kết nối tới server");
    return null;
  }

  // Exactly the body real firmware sends: coordinates only. No actor, because
  // the board does not know which seat is which. No piece_id, because reed
  // switches cannot tell pieces apart.
  const body = { from, to, note: opts.note ?? "sensor-confirmed move" };
  const headers = { "Content-Type": "application/json" };
  if (state.token) headers["X-Board-Token"] = state.token;

  logEntry("request", `→ POST ${hardwareURL()}`, {
    headers: state.token ? { "X-Board-Token": "***" } : {},
    body,
  });

  state.busy = true;
  setIndicators({ turn: state.session?.turn, busy: true, message: "Đang gửi nước đi lên server…" });

  let res, text;
  try {
    res = await fetch(hardwareURL(), { method: "POST", headers, body: JSON.stringify(body) });
    text = await res.text();
  } catch (err) {
    state.busy = false;
    logEntry("error", "← lỗi mạng", String(err));
    buzz("Không gọi được server");
    return null;
  }

  let parsed;
  try {
    parsed = text ? JSON.parse(text) : {};
  } catch {
    parsed = text;
  }

  logEntry(res.ok ? "response" : "error", `← ${res.status} ${res.statusText}`, parsed);

  if (!res.ok) {
    state.busy = false;
    // This is the branch firmware must handle: refuse the move physically,
    // sound the buzzer, and show the human why.
    buzz(parsed?.error ?? `HTTP ${res.status}`);
    els.boardHint.innerHTML =
      `<span class="rejected">Nước đi bị từ chối:</span> ${escapeText(parsed?.error ?? res.statusText)}. ` +
      `Hãy trả quân về chỗ cũ.`;
    return null;
  }

  applySession(parsed.session);
  logEntry("actuator", `LED  đến lượt: ${parsed.next_actor}`);

  // The gantry executes the machine's reply, if one is due.
  if (els.autoGantry.checked && parsed.session.turn === "ai" && !isOver(parsed.session)) {
    await runMachineTurn();
  } else {
    state.busy = false;
    setIndicators({ turn: parsed.session.turn, message: turnMessage(parsed.session) });
  }
  return parsed;
}

// runMachineTurn asks the server for the engine's move, then drives the gantry
// along the waypoint list the server returned.
async function runMachineTurn() {
  state.busy = true;
  setIndicators({ turn: "ai", busy: true, message: "Máy đang tính nước…" });
  logEntry("request", `→ POST /api/sessions/${state.sessionID}/ai-move`);

  let res, parsed;
  try {
    res = await fetch(`/api/sessions/${encodeURIComponent(state.sessionID)}/ai-move`, { method: "POST" });
    parsed = await res.json();
  } catch (err) {
    state.busy = false;
    logEntry("error", "← lỗi mạng khi hỏi nước máy", String(err));
    return;
  }

  if (!res.ok) {
    state.busy = false;
    logEntry("error", `← ${res.status}`, parsed);
    setIndicators({ turn: state.session?.turn, message: parsed?.error ?? "" });
    return;
  }

  logEntry("response", `← 200 nước của máy (depth ${parsed.search.depth}, ${parsed.search.nodes} nodes, ${parsed.search.took_ms} ms)`, {
    from: parsed.search.from,
    to: parsed.search.to,
    capture: parsed.search.capture,
  });

  applySession(parsed.session);

  const move = parsed.session.last_move;
  if (move) {
    logEntry("actuator", `GANTRY  chạy ${move.path.map(cellName).join(" → ")}`);
    await driveGantry(move);
  }

  state.busy = false;
  setIndicators({ turn: parsed.session.turn, message: turnMessage(parsed.session) });
}

// driveGantry animates the electromagnet head along the server's waypoints. On
// real hardware this is where stepper motion would happen; the waypoint list is
// identical.
async function driveGantry(move) {
  const captured = move.captured;
  if (captured) {
    logEntry("actuator", `GANTRY  gạt quân bị ăn (${captured}) ra khay trước`);
  }

  els.gantry.classList.remove("hidden");
  els.gantry.textContent = "⌖";
  setIndicators({ turn: "ai", busy: true, message: "Tay máy đang di chuyển quân…" });

  for (const point of move.path) {
    positionGantry(point);
    await wait(320);
  }

  await wait(180);
  els.gantry.classList.add("hidden");
  logEntry("actuator", `GANTRY  hoàn tất, về vị trí nghỉ`);
}

function positionGantry(cell) {
  const rect = els.board.getBoundingClientRect();
  const frame = els.board.parentElement.getBoundingClientRect();
  els.gantry.style.left = `${rect.left - frame.left + (cell.x + 0.5) * (rect.width / BOARD_W)}px`;
  els.gantry.style.top = `${rect.top - frame.top + (cell.y + 0.5) * (rect.height / BOARD_H)}px`;
}

// ---------------------------------------------------------------------------
// Session state
// ---------------------------------------------------------------------------
function isOver(session) {
  return ["checkmate", "stalemate", "draw"].includes(session.status);
}

function turnMessage(session) {
  if (isOver(session)) {
    const who = session.winner === "player" ? "người chơi" : "máy";
    return session.status === "draw"
      ? `Ván cờ hoà (${session.draw_reason}).`
      : `Ván cờ kết thúc — ${who} thắng.`;
  }
  if (session.status === "check") return "CHIẾU TƯỚNG — đến lượt " + session.turn;
  return session.turn === "player" ? "Đến lượt người chơi." : "Đến lượt máy.";
}

function applySession(session) {
  state.session = session;
  state.lifted = null;
  renderBoard();
  resetHint();
  setIndicators({ turn: session.turn, message: turnMessage(session) });
}

async function loadSession() {
  try {
    const res = await fetch(`/api/sessions/${encodeURIComponent(state.sessionID)}`);
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const session = await res.json();
    applySession(session);
    logEntry("response", `← nạp trạng thái phiên "${session.id}" (${session.moves.length} nước)`);
  } catch (err) {
    logEntry("error", "không nạp được phiên", String(err));
    setIndicators({ message: `Không nạp được phiên: ${err.message}` });
  }
}

// The simulator subscribes to the same event stream the viewer uses, so a move
// made in the browser viewer shows up on the "physical" board too.
function connectEvents() {
  if (state.events) state.events.close();
  state.events = new EventSource(`/api/sessions/${encodeURIComponent(state.sessionID)}/events`);
  state.events.onmessage = (e) => {
    if (state.busy) return; // do not fight the gantry animation
    const msg = JSON.parse(e.data);
    if (msg.session) applySession(msg.session);
  };
  state.events.onerror = () => setIndicators({ message: "Mất kết nối event stream, đang thử lại…" });
}

// ---------------------------------------------------------------------------
// Fault injection — the failure modes Phase 7 has to survive
// ---------------------------------------------------------------------------
els.faultDuplicate.addEventListener("click", async () => {
  const last = state.session?.last_move;
  if (!last) {
    buzz("Chưa có nước nào để gửi lại");
    return;
  }
  logEntry("fault", "TIÊM LỖI  gửi lại đúng nước vừa rồi (kiểm tra idempotency)");
  await reportMove(last.from, last.to, { note: "duplicate report (fault injection)" });
});

els.faultIllegal.addEventListener("click", async () => {
  // A chariot teleporting diagonally: well-formed, definitely illegal.
  logEntry("fault", "TIÊM LỖI  báo một nước sai luật");
  await reportMove({ x: 0, y: 9 }, { x: 4, y: 4 }, { note: "illegal move (fault injection)" });
});

els.faultGhost.addEventListener("click", async () => {
  logEntry("fault", "TIÊM LỖI  báo nước đi từ một ô trống");
  await reportMove({ x: 4, y: 4 }, { x: 4, y: 3 }, { note: "ghost move (fault injection)" });
});

els.faultOffline.addEventListener("click", () => {
  state.offlineUntil = Date.now() + 5000;
  logEntry("fault", "TIÊM LỖI  giả lập mất mạng 5 giây");
  setIndicators({ turn: state.session?.turn, error: true, message: "Mất mạng (giả lập) — 5 giây" });
  setTimeout(() => {
    logEntry("fault", "TIÊM LỖI  mạng đã trở lại — nạp lại trạng thái để đồng bộ");
    setIndicators({ turn: state.session?.turn, error: false });
    loadSession();
  }, 5000);
});

// ---------------------------------------------------------------------------
// Controls
// ---------------------------------------------------------------------------
function escapeText(s) {
  const d = document.createElement("div");
  d.textContent = String(s);
  return d.innerHTML;
}

function persist() {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify({
      sessionID: state.sessionID,
      token: state.token,
    }));
  } catch { /* private mode: not worth failing over */ }
}

function restore() {
  try {
    const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) ?? "{}");
    if (saved.sessionID) state.sessionID = saved.sessionID;
    if (saved.token) state.token = saved.token;
  } catch { /* ignore */ }

  const params = new URLSearchParams(window.location.search);
  if (params.get("session_id")) state.sessionID = params.get("session_id");

  els.sessionId.value = state.sessionID;
  els.boardToken.value = state.token;
}

function reconnect() {
  state.sessionID = els.sessionId.value.trim() || "demo";
  state.token = els.boardToken.value;
  persist();
  els.viewerLink.href = `/view?session_id=${encodeURIComponent(state.sessionID)}`;
  logEntry("sensor", `BOOT  gắn vào phiên "${state.sessionID}"`);
  loadSession();
  connectEvents();
}

els.reconnectBtn.addEventListener("click", reconnect);
els.sessionId.addEventListener("keydown", (e) => { if (e.key === "Enter") reconnect(); });
els.boardToken.addEventListener("change", () => { state.token = els.boardToken.value; persist(); });

els.clearLog.addEventListener("click", () => els.wireLog.replaceChildren());
els.copyLog.addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText(els.wireLog.innerText);
    logEntry("sensor", "đã sao chép wire log");
  } catch {
    logEntry("error", "trình duyệt chặn clipboard");
  }
});

window.addEventListener("resize", () => {
  if (!els.gantry.classList.contains("hidden")) els.gantry.classList.add("hidden");
});

// ---------------------------------------------------------------------------
// Boot
// ---------------------------------------------------------------------------
restore();
reconnect();
