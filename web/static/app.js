// ---------------------------------------------------------------------------
// Constants & state
// ---------------------------------------------------------------------------
const BOARD_W = 9;
const BOARD_H = 10;

const state = {
  session: null,
  perspective: "player",
  lastAnimatedMoveId: 0,
  selectedPiece: null,   // { id, side, kind, label } of clicked piece
  legalMoves: [],        // Cell[] from /legal-moves
  gameOver: false,
  aiThinking: false,     // true while waiting for /ai-move response
};

// ---------------------------------------------------------------------------
// DOM references
// ---------------------------------------------------------------------------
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
  demoBtn:        document.querySelector("#demoBtn"),
  aiMoveBtn:      document.querySelector("#aiMoveBtn"),
  resetBtn:       document.querySelector("#resetBtn"),
  copyLinkBtn:    document.querySelector("#copyLinkBtn"),
  sessionsBtn:    document.querySelector("#sessionsBtn"),
  alertBanner:    document.querySelector("#alertBanner"),
  // Modal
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

// ---------------------------------------------------------------------------
// Coordinate helpers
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
  return state.session?.pieces.find(p => p.alive && p.x === x && p.y === y);
}

// ---------------------------------------------------------------------------
// Board rendering
// ---------------------------------------------------------------------------
function renderBoard() {
  els.board.innerHTML = "";
  const lastMove = state.session?.last_move;
  const legalSet = new Set(state.legalMoves.map(c => `${c.x},${c.y}`));

  for (let vy = 0; vy < BOARD_H; vy++) {
    for (let vx = 0; vx < BOARD_W; vx++) {
      const real = viewToReal(vx, vy);
      const cell = document.createElement("div");
      cell.className = "cell";
      cell.dataset.x = String(real.x);
      cell.dataset.y = String(real.y);

      // Last-move highlights
      if (lastMove) {
        if (real.x === lastMove.from.x && real.y === lastMove.from.y) {
          cell.classList.add("last-from");
        }
        if (real.x === lastMove.to.x && real.y === lastMove.to.y) {
          cell.classList.add("last-to");
        }
      }

      // Legal-move hints
      const key = `${real.x},${real.y}`;
      if (legalSet.has(key)) {
        cell.classList.add("legal-target");
        const target = pieceAt(real.x, real.y);
        if (target && target.side !== state.selectedPiece?.side) {
          cell.classList.add("capture-target");
        }
        cell.addEventListener("click", () => onLegalCellClick(real));
      }

      // Place piece
      const piece = pieceAt(real.x, real.y);
      if (piece) {
        const node = document.createElement("div");
        node.className = `piece ${piece.side}`;
        node.dataset.pieceId = piece.id;
        node.textContent = piece.label;
        node.title = `${piece.side} ${piece.kind} at ${cellName(real)}`;
        if (state.selectedPiece?.id === piece.id) {
          node.classList.add("selected");
        }
        node.addEventListener("click", (e) => {
          e.stopPropagation();
          onPieceClick(piece);
        });
        cell.appendChild(node);
      }

      els.board.appendChild(cell);
    }
  }
}

// ---------------------------------------------------------------------------
// Piece selection & legal moves
// ---------------------------------------------------------------------------
async function onPieceClick(piece) {
  // Deselect if same piece clicked again
  if (state.selectedPiece?.id === piece.id) {
    clearSelection();
    return;
  }
  state.selectedPiece = piece;
  state.legalMoves = [];
  renderBoard(); // show selected ring immediately

  try {
    const res = await fetch(
      `/api/sessions/${encodeURIComponent(sessionID)}/legal-moves?piece_id=${encodeURIComponent(piece.id)}`
    );
    if (res.ok) {
      const data = await res.json();
      state.legalMoves = data.legal_moves || [];
    }
  } catch (_) {
    /* ignore */
  }
  renderBoard();
}

async function onLegalCellClick(to) {
  if (!state.selectedPiece) return;
  const req = {
    actor: state.session.turn,
    piece_id: state.selectedPiece.id,
    from: { x: state.selectedPiece.x, y: state.selectedPiece.y },
    to,
  };
  clearSelection();
  try {
    const res = await fetch(
      `/api/sessions/${encodeURIComponent(sessionID)}/moves`,
      { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(req) }
    );
    if (!res.ok) {
      const err = await res.json();
      console.warn("Move rejected:", err.error);
    }
    // The SSE stream will update the board; no need to re-render here.
  } catch (_) { /* ignore */ }
}

function clearSelection() {
  state.selectedPiece = null;
  state.legalMoves = [];
  renderBoard();
}

// Click board background to deselect
els.board.addEventListener("click", () => clearSelection());

// ---------------------------------------------------------------------------
// Session rendering
// ---------------------------------------------------------------------------
function renderSession(session) {
  state.session = session;

  // Status pill
  const sv = session.status;
  els.liveStatus.textContent = "connected";
  els.liveStatus.dataset.v = "connected";
  els.turnStatus.textContent = session.turn === "ai" ? "AI thinking" : "player moving";
  els.gameStatus.textContent = sv;

  // Last move info
  if (session.last_move) {
    els.lastMotion.textContent =
      `${session.last_move.actor}: ${cellName(session.last_move.from)} → ${cellName(session.last_move.to)}`;
    els.motionPathText.textContent = session.last_move.path.map(cellName).join(" → ");
  } else {
    els.lastMotion.textContent = "none";
    els.motionPathText.textContent = "Waiting for movement data.";
  }

  // Alert banner
  updateAlertBanner(sv, session.winner);

  // Game-over modal
  if ((sv === "checkmate" || sv === "stalemate") && !state.gameOver) {
    state.gameOver = true;
    showGameOverModal(sv, session.winner);
  }
  if (sv === "waiting" || sv === "playing") {
    state.gameOver = false;
    els.gameOverModal.classList.remove("visible");
  }

  renderBoard();
  renderCaptured();
  renderTimeline();

  if (session.last_move && session.last_move.id > state.lastAnimatedMoveId) {
    animateMove(session.last_move);
    state.lastAnimatedMoveId = session.last_move.id;
  }
}

function updateAlertBanner(status, winner) {
  const b = els.alertBanner;
  b.className = "alert-banner";
  b.textContent = "";

  if (status === "check") {
    b.classList.add("visible", "check");
    b.textContent = "⚠️  CHIẾU TƯỚNG — Tướng đang bị chiếu!";
  } else if (status === "checkmate") {
    b.classList.add("visible", "checkmate");
    b.textContent = `🏆  CHIẾU HẾT — ${winner === "player" ? "Người chơi" : "AI"} chiến thắng!`;
  } else if (status === "stalemate") {
    b.classList.add("visible", "stalemate");
    b.textContent = "🤝  HÒA — Không còn nước hợp lệ (stalemate)!";
  }
}

function showGameOverModal(status, winner) {
  if (status === "checkmate") {
    els.modalIcon.textContent = winner === "player" ? "🏆" : "🤖";
    els.modalTitle.textContent = "Chiếu hết!";
    els.modalBody.textContent =
      winner === "player"
        ? "Chúc mừng! Người chơi đã chiến thắng ván cờ."
        : "AI đã thắng ván cờ này. Thử lại nhé!";
  } else {
    els.modalIcon.textContent = "🤝";
    els.modalTitle.textContent = "Hòa cờ!";
    els.modalBody.textContent = "Không còn nước hợp lệ nào. Ván cờ kết thúc hòa.";
  }
  els.gameOverModal.classList.add("visible");
}

// ---------------------------------------------------------------------------
// Captured pieces
// ---------------------------------------------------------------------------
function renderCaptured() {
  const dead = state.session.pieces.filter(p => !p.alive);
  els.miniMap.innerHTML = "";
  const slots = Math.max(8, dead.length);
  for (let i = 0; i < slots; i++) {
    const slot = document.createElement("div");
    slot.className = "captured";
    if (dead[i]) {
      slot.textContent = dead[i].label;
      slot.classList.add(dead[i].side);
      slot.title = `${dead[i].side} ${dead[i].kind}`;
    }
    els.miniMap.appendChild(slot);
  }
}

// ---------------------------------------------------------------------------
// Move timeline
// ---------------------------------------------------------------------------
function renderTimeline() {
  const moves = [...state.session.moves].reverse();
  els.timeline.innerHTML = "";
  if (moves.length === 0) {
    const empty = document.createElement("li");
    empty.innerHTML = "<strong>Chưa có nước đi</strong><span>Nhấn Demo hoặc kết nối bàn cờ thật.</span>";
    els.timeline.appendChild(empty);
    return;
  }
  for (const move of moves) {
    const item = document.createElement("li");
    item.className = move.actor;
    const capture = move.captured ? ` · ăn ${move.captured}` : "";
    item.innerHTML = `
      <strong>#${move.id} ${move.actor.toUpperCase()} · ${cellName(move.from)} → ${cellName(move.to)}</strong>
      <span>${move.note || "Nước đi hợp lệ"}${capture}</span>
    `;
    els.timeline.appendChild(item);
  }
}

// ---------------------------------------------------------------------------
// Ghost-piece animation
// ---------------------------------------------------------------------------
function cellCenter(cell) {
  const view = cellToView(cell);
  const frame = document.querySelector(".board-frame");
  const boardRect = els.board.getBoundingClientRect();
  const frameRect = frame.getBoundingClientRect();
  const cellW = boardRect.width / BOARD_W;
  const cellH = boardRect.height / BOARD_H;
  return {
    left: boardRect.left - frameRect.left + (view.x + 0.5) * cellW,
    top:  boardRect.top  - frameRect.top  + (view.y + 0.5) * cellH,
  };
}

async function animateMove(move) {
  const piece = state.session.pieces.find(p => p.id === move.piece_id);
  if (!piece) return;

  const pieceNode = document.querySelector(`[data-piece-id="${move.piece_id}"]`);
  if (pieceNode) pieceNode.classList.add("moving");

  els.ghost.className = `ghost-piece ${piece.side}`;
  els.ghost.textContent = piece.label;
  const start = cellCenter(move.from);
  els.ghost.style.left = `${start.left}px`;
  els.ghost.style.top  = `${start.top}px`;
  els.ghost.classList.remove("hidden");

  await wait(40);
  for (const cell of move.path.slice(1)) {
    const pt = cellCenter(cell);
    els.ghost.style.left = `${pt.left}px`;
    els.ghost.style.top  = `${pt.top}px`;
    await wait(470);
  }
  await wait(100);
  els.ghost.classList.add("hidden");
  if (pieceNode) pieceNode.classList.remove("moving");
}

function wait(ms) {
  return new Promise(resolve => window.setTimeout(resolve, ms));
}

// ---------------------------------------------------------------------------
// API calls
// ---------------------------------------------------------------------------
async function fetchSession() {
  const res = await fetch(`/api/sessions/${encodeURIComponent(sessionID)}`);
  if (!res.ok) throw new Error("cannot fetch session");
  renderSession(await res.json());
}

function connectEvents() {
  const events = new EventSource(`/api/sessions/${encodeURIComponent(sessionID)}/events`);
  events.onopen = () => {
    els.liveStatus.textContent = "connected";
    els.liveStatus.dataset.v = "connected";
  };
  events.onerror = () => {
    els.liveStatus.textContent = "reconnecting";
    els.liveStatus.dataset.v = "reconnecting";
  };
  events.onmessage = event => {
    const msg = JSON.parse(event.data);
    if (msg.session) renderSession(msg.session);
  };
}

// ---------------------------------------------------------------------------
// Button handlers
// ---------------------------------------------------------------------------
document.querySelectorAll("[data-perspective]").forEach(btn => {
  btn.addEventListener("click", () => {
    document.querySelectorAll("[data-perspective]").forEach(b => {
      b.classList.remove("active");
      b.setAttribute("aria-selected", "false");
    });
    btn.classList.add("active");
    btn.setAttribute("aria-selected", "true");
    state.perspective = btn.dataset.perspective;
    clearSelection();
  });
});

els.demoBtn.addEventListener("click", async () => {
  await fetch(`/api/sessions/${encodeURIComponent(sessionID)}/demo-step`, { method: "POST" });
});

els.resetBtn.addEventListener("click", async () => {
  state.lastAnimatedMoveId = 0;
  state.gameOver = false;
  clearSelection();
  els.alertBanner.className = "alert-banner";
  els.gameOverModal.classList.remove("visible");
  await fetch(`/api/sessions/${encodeURIComponent(sessionID)}/reset`, { method: "POST" });
});

els.copyLinkBtn.addEventListener("click", async () => {
  await navigator.clipboard.writeText(window.location.href);
  els.copyLinkBtn.textContent = "✓";
  window.setTimeout(() => {
    els.copyLinkBtn.innerHTML = '<span aria-hidden="true">↗</span>';
  }, 900);
});

els.sessionsBtn.addEventListener("click", () => {
  window.location.href = "/sessions";
});

els.modalResetBtn.addEventListener("click", async () => {
  state.lastAnimatedMoveId = 0;
  state.gameOver = false;
  clearSelection();
  els.alertBanner.className = "alert-banner";
  els.gameOverModal.classList.remove("visible");
  await fetch(`/api/sessions/${encodeURIComponent(sessionID)}/reset`, { method: "POST" });
});

els.modalCloseBtn.addEventListener("click", () => {
  els.gameOverModal.classList.remove("visible");
});

els.aiMoveBtn.addEventListener("click", async () => {
  if (state.aiThinking) return;
  state.aiThinking = true;
  els.aiMoveBtn.disabled = true;
  els.aiMoveBtn.innerHTML = '<span aria-hidden="true" style="animation:spin 0.8s linear infinite;display:inline-block">⟳</span> Thinking…';
  try {
    const res = await fetch(
      `/api/sessions/${encodeURIComponent(sessionID)}/ai-move`,
      { method: "POST" }
    );
    if (!res.ok) {
      const err = await res.json();
      console.warn("AI move failed:", err.error);
    }
    // SSE stream will update the board automatically.
  } catch (_) { /* ignore */ } finally {
    state.aiThinking = false;
    els.aiMoveBtn.disabled = false;
    els.aiMoveBtn.innerHTML = '<span aria-hidden="true">🤖</span> AI Move';
  }
});

// ---------------------------------------------------------------------------
// Boot
// ---------------------------------------------------------------------------
fetchSession().catch(() => {
  els.liveStatus.textContent = "offline";
  els.liveStatus.dataset.v = "offline";
});
connectEvents();
