const BOARD_W = 9;
const BOARD_H = 10;

const state = {
  session: null,
  perspective: "player",
  lastAnimatedMoveId: 0,
};

const els = {
  board: document.querySelector("#board"),
  ghost: document.querySelector("#ghostPiece"),
  sessionTitle: document.querySelector("#sessionTitle"),
  liveStatus: document.querySelector("#liveStatus"),
  turnStatus: document.querySelector("#turnStatus"),
  lastMotion: document.querySelector("#lastMotion"),
  timeline: document.querySelector("#timeline"),
  miniMap: document.querySelector("#miniMap"),
  motionPathText: document.querySelector("#motionPathText"),
  demoBtn: document.querySelector("#demoBtn"),
  resetBtn: document.querySelector("#resetBtn"),
  copyLinkBtn: document.querySelector("#copyLinkBtn"),
};

const params = new URLSearchParams(window.location.search);
const sessionID = params.get("session_id") || "demo";
els.sessionTitle.textContent = sessionID;

function cellToView(cell) {
  if (state.perspective === "ai") {
    return { x: BOARD_W - 1 - cell.x, y: BOARD_H - 1 - cell.y };
  }
  return cell;
}

function cellName(cell) {
  return `${String.fromCharCode(65 + cell.x)}${cell.y + 1}`;
}

function pieceAt(x, y) {
  return state.session?.pieces.find((piece) => piece.alive && piece.x === x && piece.y === y);
}

function renderBoard() {
  els.board.innerHTML = "";
  for (let vy = 0; vy < BOARD_H; vy += 1) {
    for (let vx = 0; vx < BOARD_W; vx += 1) {
      const real = state.perspective === "ai"
        ? { x: BOARD_W - 1 - vx, y: BOARD_H - 1 - vy }
        : { x: vx, y: vy };
      const cell = document.createElement("div");
      cell.className = "cell";
      cell.dataset.x = String(real.x);
      cell.dataset.y = String(real.y);

      const piece = pieceAt(real.x, real.y);
      if (piece) {
        const node = document.createElement("div");
        node.className = `piece ${piece.side}`;
        node.dataset.pieceId = piece.id;
        node.textContent = piece.label;
        node.title = `${piece.side} ${piece.kind} at ${cellName(real)}`;
        cell.appendChild(node);
      }
      els.board.appendChild(cell);
    }
  }
}

function renderSession(session) {
  state.session = session;
  els.liveStatus.textContent = "connected";
  els.turnStatus.textContent = session.turn === "ai" ? "AI thinking" : "player moving";

  if (session.last_move) {
    els.lastMotion.textContent = `${session.last_move.actor}: ${cellName(session.last_move.from)} → ${cellName(session.last_move.to)}`;
    els.motionPathText.textContent = session.last_move.path.map(cellName).join(" → ");
  } else {
    els.lastMotion.textContent = "none";
    els.motionPathText.textContent = "Waiting for movement data.";
  }

  renderBoard();
  renderCaptured();
  renderTimeline();

  if (session.last_move && session.last_move.id > state.lastAnimatedMoveId) {
    animateMove(session.last_move);
    state.lastAnimatedMoveId = session.last_move.id;
  }
}

function renderCaptured() {
  const dead = state.session.pieces.filter((piece) => !piece.alive);
  els.miniMap.innerHTML = "";
  const slots = Math.max(8, dead.length);
  for (let i = 0; i < slots; i += 1) {
    const slot = document.createElement("div");
    slot.className = "captured";
    if (dead[i]) {
      slot.textContent = dead[i].label;
      slot.classList.add(dead[i].side);
      slot.title = `${dead[i].side} ${dead[i].kind}`;
    } else {
      slot.textContent = "slot";
    }
    els.miniMap.appendChild(slot);
  }
}

function renderTimeline() {
  const moves = [...state.session.moves].reverse();
  els.timeline.innerHTML = "";
  if (moves.length === 0) {
    const empty = document.createElement("li");
    empty.innerHTML = "<strong>No moves yet</strong><span>Press demo move or connect real board events.</span>";
    els.timeline.appendChild(empty);
    return;
  }

  for (const move of moves) {
    const item = document.createElement("li");
    item.className = move.actor;
    const capture = move.captured ? `, captured ${move.captured}` : "";
    item.innerHTML = `
      <strong>#${move.id} ${move.actor.toUpperCase()} · ${cellName(move.from)} → ${cellName(move.to)}</strong>
      <span>${move.note || "Motion command accepted"}${capture}</span>
    `;
    els.timeline.appendChild(item);
  }
}

function cellCenter(cell) {
  const view = cellToView(cell);
  const frame = document.querySelector(".board-frame");
  const boardRect = els.board.getBoundingClientRect();
  const frameRect = frame.getBoundingClientRect();
  const cellW = boardRect.width / BOARD_W;
  const cellH = boardRect.height / BOARD_H;
  return {
    left: boardRect.left - frameRect.left + (view.x + 0.5) * cellW,
    top: boardRect.top - frameRect.top + (view.y + 0.5) * cellH,
  };
}

async function animateMove(move) {
  const piece = state.session.pieces.find((candidate) => candidate.id === move.piece_id);
  if (!piece) return;

  const pieceNode = document.querySelector(`[data-piece-id="${move.piece_id}"]`);
  if (pieceNode) pieceNode.classList.add("moving");

  els.ghost.className = `ghost-piece ${piece.side}`;
  els.ghost.textContent = piece.label;
  const start = cellCenter(move.from);
  els.ghost.style.left = `${start.left}px`;
  els.ghost.style.top = `${start.top}px`;
  els.ghost.classList.remove("hidden");

  await wait(40);
  for (const cell of move.path.slice(1)) {
    const point = cellCenter(cell);
    els.ghost.style.left = `${point.left}px`;
    els.ghost.style.top = `${point.top}px`;
    await wait(470);
  }
  await wait(100);
  els.ghost.classList.add("hidden");
  if (pieceNode) pieceNode.classList.remove("moving");
}

function wait(ms) {
  return new Promise((resolve) => window.setTimeout(resolve, ms));
}

async function fetchSession() {
  const res = await fetch(`/api/sessions/${encodeURIComponent(sessionID)}`);
  if (!res.ok) throw new Error("cannot fetch session");
  renderSession(await res.json());
}

function connectEvents() {
  const events = new EventSource(`/api/sessions/${encodeURIComponent(sessionID)}/events`);
  events.onopen = () => {
    els.liveStatus.textContent = "connected";
  };
  events.onerror = () => {
    els.liveStatus.textContent = "reconnecting";
  };
  events.onmessage = (event) => {
    const message = JSON.parse(event.data);
    if (message.session) renderSession(message.session);
  };
}

document.querySelectorAll("[data-perspective]").forEach((button) => {
  button.addEventListener("click", () => {
    document.querySelectorAll("[data-perspective]").forEach((node) => node.classList.remove("active"));
    button.classList.add("active");
    state.perspective = button.dataset.perspective;
    renderBoard();
  });
});

els.demoBtn.addEventListener("click", async () => {
  await fetch(`/api/sessions/${encodeURIComponent(sessionID)}/demo-step`, { method: "POST" });
});

els.resetBtn.addEventListener("click", async () => {
  state.lastAnimatedMoveId = 0;
  await fetch(`/api/sessions/${encodeURIComponent(sessionID)}/reset`, { method: "POST" });
});

els.copyLinkBtn.addEventListener("click", async () => {
  await navigator.clipboard.writeText(window.location.href);
  els.copyLinkBtn.textContent = "✓";
  window.setTimeout(() => {
    els.copyLinkBtn.innerHTML = '<span aria-hidden="true">↗</span>';
  }, 900);
});

fetchSession().catch(() => {
  els.liveStatus.textContent = "offline";
});
connectEvents();
