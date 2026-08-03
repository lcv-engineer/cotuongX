// Session lobby.
//
// Every value that originates from the server is inserted with textContent or
// as an element property — never via innerHTML. Session IDs are user-supplied,
// so string-building HTML here would be a stored-XSS sink.

const STATUS_LABELS = {
  playing:   ["playing",   "badge-playing"],
  check:     ["chiếu",     "badge-check"],
  checkmate: ["chiếu hết", "badge-checkmate"],
  stalemate: ["hết nước",  "badge-stalemate"],
  draw:      ["hòa",       "badge-draw"],
  waiting:   ["waiting",   "badge-waiting"],
};

const DRAW_REASONS = {
  repetition: "lặp nước 3 lần",
  move_limit: "quá 60 nước không ăn quân",
};

const REFRESH_MS = 10_000;

const els = {
  rows:      document.querySelector("#sessionRows"),
  table:     document.querySelector("#sessionsTable"),
  empty:     document.querySelector("#emptyState"),
  loading:   document.querySelector("#loadingMsg"),
  input:     document.querySelector("#newSessionId"),
  createBtn: document.querySelector("#createBtn"),
  backBtn:   document.querySelector("#backBtn"),
  hint:      document.querySelector("#formHint"),
};

function viewURL(id) {
  return `/view?session_id=${encodeURIComponent(id)}`;
}

function timeAgo(iso) {
  const seconds = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (seconds < 60) return `${seconds}s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  return `${Math.floor(hours / 24)}d ago`;
}

function badgeFor(session) {
  const [label, cls] = STATUS_LABELS[session.status] || [session.status, "badge-waiting"];
  const span = document.createElement("span");
  span.className = `badge ${cls}`;
  span.textContent = label;
  if (session.draw_reason) {
    span.title = DRAW_REASONS[session.draw_reason] || session.draw_reason;
  }
  return span;
}

function cell(node) {
  const td = document.createElement("td");
  td.append(node);
  return td;
}

function textCell(text, className) {
  const td = document.createElement("td");
  td.textContent = text;
  if (className) td.className = className;
  return td;
}

function buildRow(session) {
  const tr = document.createElement("tr");

  const link = document.createElement("a");
  link.href = viewURL(session.id);
  link.textContent = session.id;          // textContent, not innerHTML
  const idCell = cell(link);
  idCell.className = "session-id";

  const watch = document.createElement("button");
  watch.type = "button";
  watch.textContent = "Watch →";
  watch.addEventListener("click", () => { window.location.href = viewURL(session.id); });

  const del = document.createElement("button");
  del.type = "button";
  del.className = "btn-danger";
  del.textContent = "Xoá";
  del.addEventListener("click", () => deleteSession(session.id, del));

  const actions = document.createElement("div");
  actions.className = "row-actions";
  actions.append(watch, del);

  tr.append(
    idCell,
    cell(badgeFor(session)),
    textCell(session.turn),
    textCell(String(session.move_count)),
    textCell(timeAgo(session.updated_at)),
    cell(actions),
  );
  return tr;
}

function showHint(message, isError) {
  els.hint.textContent = message || "";
  els.hint.classList.toggle("error", Boolean(isError));
}

async function loadSessions() {
  try {
    const res = await fetch("/api/sessions");
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const sessions = await res.json();

    els.loading.style.display = "none";

    if (!sessions || sessions.length === 0) {
      els.table.style.display = "none";
      els.empty.style.display = "block";
      return;
    }

    els.empty.style.display = "none";
    els.rows.replaceChildren(...sessions.map(buildRow));
    els.table.style.display = "table";
  } catch (err) {
    els.loading.style.display = "block";
    els.loading.textContent = `Không tải được danh sách phiên (${err.message}).`;
  }
}

async function deleteSession(id, button) {
  button.disabled = true;
  try {
    const res = await fetch(`/api/sessions/${encodeURIComponent(id)}`, { method: "DELETE" });
    if (!res.ok && res.status !== 404) throw new Error(`HTTP ${res.status}`);
    await loadSessions();
  } catch (err) {
    showHint(`Xoá phiên thất bại: ${err.message}`, true);
    button.disabled = false;
  }
}

async function createSession() {
  const id = els.input.value.trim();
  els.createBtn.disabled = true;
  showHint("");

  try {
    const url = id
      ? `/api/sessions?session_id=${encodeURIComponent(id)}`
      : "/api/sessions";
    const res = await fetch(url, { method: "POST" });
    const body = await res.json();
    if (!res.ok) {
      showHint(body.error || `HTTP ${res.status}`, true);
      return;
    }
    window.location.href = viewURL(body.id);
  } catch (err) {
    showHint(`Không tạo được phiên: ${err.message}`, true);
  } finally {
    els.createBtn.disabled = false;
  }
}

els.backBtn.addEventListener("click", () => { window.location.href = viewURL("demo"); });
els.createBtn.addEventListener("click", createSession);
els.input.addEventListener("keydown", (e) => {
  if (e.key === "Enter") createSession();
});

loadSessions();
setInterval(loadSessions, REFRESH_MS);
