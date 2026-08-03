// ---------------------------------------------------------------------------
// cotuongX live viewer
// ---------------------------------------------------------------------------
const BOARD_W = 9;
const BOARD_H = 10;

const state = {
  session: null,
  perspective: "player",
  lastAnimatedMoveId: 0,
  selectedPiece: null,   // the piece object currently selected
  legalMoves: [],        // Cell[] returned by /legal-moves
  gameOver: false,
  busy: false,           // a mutating request is in flight
};

const els = {
  board:          document.querySelector("#board"),
  ghost:          document.querySelector("#ghostPiece"),
  sessionTitle:   document.querySelector("#sessionTitle"),
  liveStatus:     document.querySelector("#liveStatus"),
  turnStatus:     document.querySelector("#turnStatus"),
  lastMotion:     document.querySelector("#lastMotion"),
  gameStatus:     document.querySelector("#gameStatus"),
  timeline:       document.querySelector("#timeline"),
  miniMap:        document.querySelector("#miniMap"),
  motionPathText: document.querySelector("#motionPathText"),
  engineInfo:     document.querySelector("#engineInfo"),
  aiMoveBtn:      document.querySelector("#aiMoveBtn"),
  resetBtn:       document.querySelector("#resetBtn"),
  resignBtn:      document.querySelector("#resignBtn"),
  copyLinkBtn:    document.querySelector("#copyLinkBtn"),
  sessionsBtn:    document.querySelector("#sessionsBtn"),
  alertBanner:    document.querySelector("#alertBanner"),
  toast:          document.querySelector("#toast"),
  difficulty:     document.querySelector("#difficulty"),
  autoAI:         document.querySelector("#autoAI"),
  gameOverModal:  document.querySelector("#gameOverModal"),
  modalIcon:      document.querySelector("#modalIcon"),
  modalTitle:     document.querySelector("#modalTitle"),
  modalBody:      document.querySelector("#modalBody"),
  modalResetBtn:  document.querySelector("#modalResetBtn"),
  modalCloseBtn:  document.querySelector("#modalCloseBtn"),
};

const params = new URLSearchParams(window.location.search);
const sessionID = params.get("session_id") || "demo";
els.sessionTitle.textContent = sessionID;

const api = (path) => `/api/sessions/${encodeURIComponent(sessionID)}${path}`;

const DRAW_REASONS = {
  repetition: "lặp lại thế cờ 3 lần",
  move_limit: "60 nước liên tiếp không ăn quân",
};

// ---------------------------------------------------------------------------
// Networking
// ---------------------------------------------------------------------------

// request wraps fetch so every failure surfaces as a toast instead of a silent
// console warning — a rejected move must be visible on the board, not in devtools.
async function request(path, options = {}) {
  if (state.busy) return null;
  state.busy = true;
  try {
    const res = await fetch(api(path), options);
    const text = await res.text();
    const body = text ? JSON.parse(text) : {};
    if (!res.ok) {
      showToast(body.error || `Lỗi ${res.status}`, "error");
      return null;
    }
    return body;
  } catch (err) {
    showToast(`Mất kết nối tới máy chủ: ${err.message}`, "error");
    return null;
  } finally {
    state.busy = false;
  }
}

const jsonPost = (body) => ({
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(body),
});

// ---------------------------------------------------------------------------
// Toasts
// ---------------------------------------------------------------------------
let toastTimer = 0;
function showToast(message, kind = "info") {
  els.toast.textContent = message;
  els.toast.className = `toast visible ${kind}`;
  window.clearTimeout(toastTimer);
  toastTimer = window.setTimeout(() => {
    els.toast.className = "toast";
  }, 4000);
}

// ---------------------------------------------------------------------------
// Coordinates
// ---------------------------------------------------------------------------
function cellToView(cell) {
  if (state.perspective === "ai") {
    return { x: BOARD_W - 1 - cell.x, y: BOARD_H - 1 - cell.y };
  }
  return cell;
}

function viewToReal(vx, vy) {
  if (state.perspective === "ai") {
    return { x: BOARD_W - 1 - vx, y: BOARD_H - 1 - vy };
  }
  return { x: vx, y: vy };
}

function cellName(cell) {
  return `${String.fromCharCode(65 + cell.x)}${cell.y + 1}`;
}

function pieceAt(x, y) {
  return state.session?.pieces.find((p) => p.alive && p.x === x && p.y === y);
}

// sideToMove is the colour whose turn it is, resolved through the seat mapping
// so it stays correct even if the player is set up on black.
function sideToMove() {
  if (!state.session) return null;
  return state.session.turn === "player"
    ? state.session.player_side
    : state.session.ai_side;
}

function canSelect(piece) {
  if (!state.session || state.gameOver) return false;
  return piece.side === sideToMove();
}

// ---------------------------------------------------------------------------
// Board rendering
// ---------------------------------------------------------------------------
function renderBoard() {
  const frag = document.createDocumentFragment();
  const lastMove = state.session?.last_move;
  const legalSet = new Set(state.legalMoves.map((c) => `${c.x},${c.y}`));

  for (let vy = 0; vy < BOARD_H; vy++) {
    for (let vx = 0; vx < BOARD_W; vx++) {
      const real = viewToReal(vx, vy);
      const cell = document.createElement("div");
      cell.className = "cell";
      cell.dataset.x = String(real.x);
      cell.dataset.y = String(real.y);

      if (lastMove) {
        if (real.x === lastMove.from.x && real.y === lastMove.from.y) cell.classList.add("last-from");
        if (real.x === lastMove.to.x && real.y === lastMove.to.y) cell.classList.add("last-to");
      }

      if (legalSet.has(`${real.x},${real.y}`)) {
        cell.classList.add("legal-target");
        const target = pieceAt(real.x, real.y);
        if (target && target.side !== state.selectedPiece?.side) {
          cell.classList.add("capture-target");
        }
        cell.addEventListener("click", (e) => {
          e.stopPropagation();
          onLegalCellClick(real);
        });
      }

      const piece = pieceAt(real.x, real.y);
      if (piece) {
        const node = document.createElement("div");
        node.className = `piece ${piece.side}`;
        node.dataset.pieceId = piece.id;
        node.textContent = piece.label;
        node.title = `${piece.side} ${piece.kind} @ ${cellName(real)}`;
        if (state.selectedPiece?.id === piece.id) node.classList.add("selected");
        if (canSelect(piece)) node.classList.add("movable");
        node.addEventListener("click", (e) => {
          e.stopPropagation();
          onPieceClick(piece);
        });
        cell.appendChild(node);
      }

      frag.appendChild(cell);
    }
  }
  els.board.replaceChildren(frag);
}

// ---------------------------------------------------------------------------
// Selection
// ---------------------------------------------------------------------------
async function onPieceClick(piece) {
  // Clicking an enemy piece on a legal target square means "capture it".
  if (state.selectedPiece && state.legalMoves.some((c) => c.x === piece.x && c.y === piece.y)) {
    onLegalCellClick({ x: piece.x, y: piece.y });
    return;
  }
  if (state.selectedPiece?.id === piece.id) {
    clearSelection();
    return;
  }
  if (!canSelect(piece)) {
    showToast(`Đang là lượt của ${sideToMove() === "red" ? "đỏ" : "đen"}.`, "warn");
    return;
  }

  state.selectedPiece = piece;
  state.legalMoves = [];
  renderBoard();

  const data = await request(`/legal-moves?piece_id=${encodeURIComponent(piece.id)}`);
  if (data && state.selectedPiece?.id === piece.id) {
    state.legalMoves = data.legal_moves || [];
    if (state.legalMoves.length === 0) showToast("Quân này không có nước đi hợp lệ.", "warn");
  }
  renderBoard();
}

async function onLegalCellClick(to) {
  const piece = state.selectedPiece;
  if (!piece) return;
  clearSelection();
  await request("/moves", jsonPost({
    actor: state.session.turn,
    piece_id: piece.id,
    from: { x: piece.x, y: piece.y },
    to,
  }));
  // The SSE stream delivers the new state; nothing to render here.
}

function clearSelection() {
  state.selectedPiece = null;
  state.legalMoves = [];
  renderBoard();
}

els.board.addEventListener("click", clearSelection);

// ---------------------------------------------------------------------------
// Session rendering
// ---------------------------------------------------------------------------
function renderSession(session) {
  const previous = state.session;
  state.session = session;

  els.turnStatus.textContent = session.turn === "ai" ? "AI thinking" : "player moving";
  els.gameStatus.textContent = session.status;
  els.gameStatus.dataset.status = session.status;

  if (session.last_move) {
    els.lastMotion.textContent =
      `${session.last_move.actor}: ${cellName(session.last_move.from)} → ${cellName(session.last_move.to)}`;
    els.motionPathText.textContent = session.last_move.path.map(cellName).join(" → ");
  } else {
    els.lastMotion.textContent = "none";
    els.motionPathText.textContent = "Waiting for movement data.";
  }

  // Reflect server-side settings without clobbering an in-progress edit.
  if (document.activeElement !== els.difficulty) els.difficulty.value = String(session.difficulty);
  els.autoAI.checked = Boolean(session.auto_ai);
  els.aiMoveBtn.disabled = session.turn !== "ai" || isOver(session);
  els.resignBtn.disabled = isOver(session);

  updateAlertBanner(session);

  if (isOver(session) && !state.gameOver) {
    state.gameOver = true;
    clearSelection();
    showGameOverModal(session);
  }
  if (!isOver(session)) {
    state.gameOver = false;
    els.gameOverModal.classList.remove("visible");
  }
  // A reset rewinds the move counter; re-arm the animation guard.
  if (previous && session.moves.length < previous.moves.length) {
    state.lastAnimatedMoveId = 0;
  }

  renderBoard();
  renderCaptured();
  renderTimeline();

  if (session.last_move && session.last_move.id > state.lastAnimatedMoveId) {
    state.lastAnimatedMoveId = session.last_move.id;
    animateMove(session.last_move);
  }
}

function isOver(session) {
  return ["checkmate", "stalemate", "draw"].includes(session.status);
}

function winnerLabel(winner) {
  return winner === "player" ? "Người chơi" : "AI";
}

function updateAlertBanner(session) {
  const b = els.alertBanner;
  b.className = "alert-banner";
  b.textContent = "";

  switch (session.status) {
    case "check":
      b.classList.add("visible", "check");
      b.textContent = "⚠️  CHIẾU TƯỚNG — Tướng đang bị chiếu!";
      break;
    case "checkmate":
      b.classList.add("visible", "checkmate");
      b.textContent = `🏆  CHIẾU HẾT — ${winnerLabel(session.winner)} chiến thắng!`;
      break;
    case "stalemate":
      // In Xiangqi, unlike Western chess, a side with no legal move loses.
      b.classList.add("visible", "checkmate");
      b.textContent = `🏆  HẾT NƯỚC ĐI — ${winnerLabel(session.winner)} chiến thắng!`;
      break;
    case "draw":
      b.classList.add("visible", "stalemate");
      b.textContent = `🤝  HÒA — ${DRAW_REASONS[session.draw_reason] || session.draw_reason}.`;
      break;
  }
}

function showGameOverModal(session) {
  if (session.status === "draw") {
    els.modalIcon.textContent = "🤝";
    els.modalTitle.textContent = "Hòa cờ!";
    els.modalBody.textContent =
      `Ván cờ kết thúc hòa do ${DRAW_REASONS[session.draw_reason] || session.draw_reason}.`;
  } else {
    const playerWon = session.winner === "player";
    els.modalIcon.textContent = playerWon ? "🏆" : "🤖";
    els.modalTitle.textContent = session.status === "checkmate" ? "Chiếu hết!" : "Hết nước đi!";
    els.modalBody.textContent = playerWon
      ? "Chúc mừng! Người chơi đã chiến thắng ván cờ."
      : "AI đã thắng ván cờ này. Thử lại nhé!";
  }
  els.gameOverModal.classList.add("visible");
}

// ---------------------------------------------------------------------------
// Panels
// ---------------------------------------------------------------------------
function renderCaptured() {
  const dead = state.session.pieces.filter((p) => !p.alive);
  const frag = document.createDocumentFragment();
  const slots = Math.max(8, dead.length);
  for (let i = 0; i < slots; i++) {
    const slot = document.createElement("div");
    slot.className = "captured";
    if (dead[i]) {
      slot.textContent = dead[i].label;
      slot.classList.add(dead[i].side);
      slot.title = `${dead[i].side} ${dead[i].kind}`;
    }
    frag.appendChild(slot);
  }
  els.miniMap.replaceChildren(frag);
}

function renderTimeline() {
  const moves = [...state.session.moves].reverse();
  if (moves.length === 0) {
    const empty = document.createElement("li");
    const title = document.createElement("strong");
    title.textContent = "Chưa có nước đi";
    const hint = document.createElement("span");
    hint.textContent = "Nhấn Demo hoặc kết nối bàn cờ thật.";
    empty.append(title, hint);
    els.timeline.replaceChildren(empty);
    return;
  }

  const frag = document.createDocumentFragment();
  for (const move of moves) {
    const item = document.createElement("li");
    item.className = move.actor;

    const title = document.createElement("strong");
    title.textContent =
      `#${move.id} ${move.actor.toUpperCase()} · ${cellName(move.from)} → ${cellName(move.to)}`;

    const detail = document.createElement("span");
    detail.textContent = move.note || "Nước đi hợp lệ";
    if (move.captured) detail.textContent += ` · ăn ${move.captured}`;

    item.append(title, detail);
    frag.appendChild(item);
  }
  els.timeline.replaceChildren(frag);
}

// ---------------------------------------------------------------------------
// Animation
// ---------------------------------------------------------------------------
const prefersReducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;

function cellCenter(cell) {
  const view = cellToView(cell);
  const frame = document.querySelector(".board-frame");
  const boardRect = els.board.getBoundingClientRect();
  const frameRect = frame.getBoundingClientRect();
  return {
    left: boardRect.left - frameRect.left + (view.x + 0.5) * (boardRect.width / BOARD_W),
    top:  boardRect.top - frameRect.top + (view.y + 0.5) * (boardRect.height / BOARD_H),
  };
}

async function animateMove(move) {
  if (prefersReducedMotion) return;
  const piece = state.session.pieces.find((p) => p.id === move.piece_id);
  if (!piece) return;

  const pieceNode = document.querySelector(`[data-piece-id="${CSS.escape(move.piece_id)}"]`);
  if (pieceNode) pieceNode.classList.add("moving");

  els.ghost.className = `ghost-piece ${piece.side}`;
  els.ghost.textContent = piece.label;
  const start = cellCenter(move.from);
  els.ghost.style.left = `${start.left}px`;
  els.ghost.style.top = `${start.top}px`;
  els.ghost.classList.remove("hidden");

  // Spread the gantry's travel time evenly across the waypoints so the
  // animation length matches the move regardless of how many legs it has.
  const legs = Math.max(1, move.path.length - 1);
  const perLeg = Math.min(470, 1200 / legs);

  await wait(40);
  for (const cell of move.path.slice(1)) {
    const pt = cellCenter(cell);
    els.ghost.style.left = `${pt.left}px`;
    els.ghost.style.top = `${pt.top}px`;
    await wait(perLeg);
  }
  await wait(100);
  els.ghost.classList.add("hidden");
  if (pieceNode) pieceNode.classList.remove("moving");
}

const wait = (ms) => new Promise((resolve) => window.setTimeout(resolve, ms));

// ---------------------------------------------------------------------------
// Live connection
// ---------------------------------------------------------------------------
function setLive(text) {
  els.liveStatus.textContent = text;
  els.liveStatus.dataset.v = text;
}

async function fetchSession() {
  const res = await fetch(api(""));
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  renderSession(await res.json());
}

function connectEvents() {
  const events = new EventSource(api("/events"));
  events.onopen = () => setLive("connected");
  events.onerror = () => setLive("reconnecting");
  events.onmessage = (event) => {
    setLive("connected");
    const msg = JSON.parse(event.data);
    if (msg.session) renderSession(msg.session);
  };
}

// ---------------------------------------------------------------------------
// Controls
// ---------------------------------------------------------------------------
document.querySelectorAll("[data-perspective]").forEach((btn) => {
  btn.addEventListener("click", () => {
    document.querySelectorAll("[data-perspective]").forEach((b) => {
      b.classList.remove("active");
      b.setAttribute("aria-selected", "false");
    });
    btn.classList.add("active");
    btn.setAttribute("aria-selected", "true");
    state.perspective = btn.dataset.perspective;
    clearSelection();
  });
});

async function withBusy(button, label, fn) {
  const original = button.innerHTML;
  button.disabled = true;
  button.textContent = label;
  try {
    await fn();
  } finally {
    button.innerHTML = original;
    button.disabled = false;
  }
}

async function playAI() {
  const body = await request("/ai-move", { method: "POST" });
  if (body?.search) {
    els.engineInfo.textContent =
      `depth ${body.search.depth} · ${body.search.nodes.toLocaleString()} nodes · ${body.search.took_ms} ms · eval ${body.search.score}`;
  }
}

els.aiMoveBtn.addEventListener("click", () => {
  withBusy(els.aiMoveBtn, "⟳ Thinking…", playAI);
});

async function resetGame() {
  state.lastAnimatedMoveId = 0;
  state.gameOver = false;
  clearSelection();
  els.alertBanner.className = "alert-banner";
  els.gameOverModal.classList.remove("visible");
  els.engineInfo.textContent = "—";
  await request("/reset", { method: "POST" });
}

els.resetBtn.addEventListener("click", resetGame);
els.modalResetBtn.addEventListener("click", resetGame);
els.modalCloseBtn.addEventListener("click", () => els.gameOverModal.classList.remove("visible"));

els.resignBtn.addEventListener("click", async () => {
  await request("/resign", jsonPost({ actor: "player" }));
});

els.difficulty.addEventListener("change", async () => {
  const difficulty = Number(els.difficulty.value);
  if (await request("/config", jsonPost({ difficulty }))) {
    showToast(`Độ khó: ${els.difficulty.selectedOptions[0].textContent}`, "info");
  }
});

els.autoAI.addEventListener("change", async () => {
  const auto_ai = els.autoAI.checked;
  if (await request("/config", jsonPost({ auto_ai }))) {
    showToast(auto_ai ? "AI sẽ tự động đi." : "AI chờ bạn bấm nút.", "info");
  }
});

els.copyLinkBtn.addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText(window.location.href);
    showToast("Đã sao chép liên kết phiên.", "info");
  } catch {
    showToast("Trình duyệt chặn clipboard — hãy sao chép từ thanh địa chỉ.", "warn");
  }
});

els.sessionsBtn.addEventListener("click", () => { window.location.href = "/sessions"; });

// ---------------------------------------------------------------------------
// Boot
// ---------------------------------------------------------------------------
fetchSession().catch((err) => {
  setLive("offline");
  showToast(`Không tải được phiên: ${err.message}`, "error");
});
connectEvents();
