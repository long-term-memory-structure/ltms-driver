// ltms-driver web UI — vanilla, no build step.
//
// Served unminified straight from the Go binary's embedded FS, so browser
// devtools debug THIS file: no source maps needed, breakpoints land on the
// lines you are reading. That is the whole reason there is no bundler here.
//
// ⛔ NOTHING THE DAEMON SENDS IS PARSED AS HTML. This page is served from the
// daemon's own origin, which the guard lets through by design, so a string this
// file turned into markup would run as the daemon's own script: a model chooses
// tool names, and one named <img src=x onerror=...> did exactly that (the browser
// review of 2026-11-21). Every element is built with createElement and every
// string is set with textContent; a box is cleared with textContent = "".
// internal/server/webui_test.go refuses the HTML-parsing spellings in this file.

const $ = (id) => document.getElementById(id);
const api = (path, opts) => fetch(path, opts).then((r) => r.json());

const state = { pressure: [], busy: false, lastSession: null };

// ---------------------------------------------------------------- status

async function refreshStatus() {
  try {
    const { status, version } = await api("/api/status");
    paintStatus(status);
    // The release number comes from the daemon (version.Version); the page types none.
    if (version) {
      $("version").textContent = version;
      document.title = "ltms-driver " + version + " — context lifecycle";
    }
  } catch (e) {
    $("footnote").textContent = "daemon unreachable — " + e.message;
  }
}

function paintStatus(st) {
  $("lineage").textContent = st.lineage || "—";
  $("session").textContent = st.session || "—";
  $("ordinal").textContent = "window #" + (st.ordinal || 0);

  const b = st.budget || {};
  const pct = Math.min(100, Math.round((b.pressure || 0) * 100));
  const fill = $("fill");
  fill.style.width = pct + "%";
  fill.className = b.pressure >= (b.handoff_at || 1) ? "hot" : b.pressure >= (b.warn_at || 1) ? "warn" : "";

  $("gauge-label").textContent =
    `${(b.used || 0).toLocaleString()} / ${(b.window || 0).toLocaleString()} tok` +
    (b.measured ? "" : "  (unmeasured)");
  placeTick("tick-notice", b.notice_at);
  placeTick("tick-warn", b.warn_at);
  placeTick("tick-handoff", b.handoff_at);

  $("s-pressure").textContent = pct + "%";
  $("s-used").textContent = (b.used || 0).toLocaleString();
  $("s-left").textContent = (b.remaining || 0).toLocaleString();
  $("s-iter").textContent = st.iter || 0;
  $("s-handoffs").textContent = st.handoffs || 0;
  $("s-spend").textContent = "$" + (st.spend_usd || 0).toFixed(4);

  $("footnote").textContent =
    `${st.model || "?"} · priced ${st.priced_at || "?"} (${st.price_confidence || "?"}) · ` +
    `${st.messages || 0} messages · up ${st.uptime_sec || 0}s`;

  state.busy = st.busy;
  $("send").disabled = st.busy;
  $("handoff").disabled = st.busy;

  if (st.session && st.session !== state.lastSession) {
    if (state.lastSession) addBoundary(st.session);
    state.lastSession = st.session;
    loadTranscript();
  }
}

function placeTick(id, frac) {
  if (!frac) return;
  $(id).style.left = Math.min(100, frac * 100) + "%";
}

// ---------------------------------------------------------------- sparkline

function drawSpark() {
  const c = $("spark");
  const ctx = c.getContext("2d");
  const w = (c.width = c.clientWidth * devicePixelRatio);
  const h = (c.height = 46 * devicePixelRatio);
  ctx.clearRect(0, 0, w, h);
  const pts = state.pressure;
  if (!pts.length) return;

  // threshold guides
  const guides = [
    [0.55, "#e0b34155"],
    [0.88, "#e06c5a55"],
  ];
  for (const [frac, color] of guides) {
    ctx.strokeStyle = color;
    ctx.beginPath();
    ctx.moveTo(0, h - frac * h);
    ctx.lineTo(w, h - frac * h);
    ctx.stroke();
  }

  const step = w / Math.max(pts.length - 1, 1);
  ctx.beginPath();
  pts.forEach((p, i) => {
    const y = h - Math.min(p.v, 1) * h;
    i ? ctx.lineTo(i * step, y) : ctx.moveTo(i * step, y);
  });
  ctx.strokeStyle = "#6ea8fe";
  ctx.lineWidth = 1.5 * devicePixelRatio;
  ctx.stroke();

  // a vertical mark wherever the window changed — the lifecycle event itself
  ctx.strokeStyle = "#e06c5a";
  pts.forEach((p, i) => {
    if (!p.boundary) return;
    ctx.beginPath();
    ctx.moveTo(i * step, 0);
    ctx.lineTo(i * step, h);
    ctx.stroke();
  });
}

// ---------------------------------------------------------------- transcript

async function loadTranscript() {
  const msgs = await api("/api/transcript");
  const box = $("convo");
  box.textContent = "";
  (msgs || []).forEach((m) => (m.blocks || []).forEach((b) => renderBlock(box, m.role, b)));
  $("msgcount").textContent = (msgs || []).length + " messages in this window";
  box.scrollTop = box.scrollHeight;
}

function renderBlock(box, role, b) {
  const d = document.createElement("div");
  if (b.type === "text") {
    const text = b.text || "";
    if (role === "user" && text.startsWith("[driver]")) {
      const cut = text.indexOf("\n\n");
      const inj = cut < 0 ? text : text.slice(0, cut);
      const rest = cut < 0 ? "" : text.slice(cut + 2);
      const i = document.createElement("div");
      i.className = "msg injected";
      i.textContent = inj;
      box.appendChild(i);
      if (!rest) return;
      d.className = "msg " + role;
      d.appendChild(whoDiv(role));
      d.appendChild(bodyDiv(rest));
      box.appendChild(d);
      return;
    }
    d.className = "msg " + role;
    d.appendChild(whoDiv(role));
    d.appendChild(bodyDiv(text));
  } else if (b.type === "tool_call") {
    d.className = "msg tool";
    d.appendChild(whoDiv(`→ ${b.name}`));
    d.appendChild(bodyDiv(b.input || ""));
  } else if (b.type === "tool_result") {
    d.className = "msg tool";
    d.appendChild(whoDiv(`← ${b.name || "result"}${b.is_error ? " (error)" : ""}`));
    d.appendChild(bodyDiv(b.text || ""));
  } else {
    return; // opaque provider blocks are not shown
  }
  box.appendChild(d);
}

// whoDiv is the speaker line: a role, or a tool name the model chose. It is
// text, whatever it contains.
function whoDiv(text) {
  const el = document.createElement("div");
  el.className = "who";
  el.textContent = `${text}`;
  return el;
}

function bodyDiv(text) {
  const el = document.createElement("div");
  el.className = "body";
  el.textContent = text;
  return el;
}

function span(cls, text) {
  const el = document.createElement("span");
  el.className = cls;
  el.textContent = `${text}`;
  return el;
}

function addBoundary(next) {
  const el = document.createElement("div");
  el.className = "boundary";
  el.textContent = "context window boundary → " + next;
  $("convo").appendChild(el);
}

// ---------------------------------------------------------------- events

function addEvent(ev) {
  const box = $("events");
  const el = document.createElement("div");
  el.className = "ev k-" + ev.type;
  const t = (ev.ts || "").slice(11, 19);
  let msg = ev.text || "";
  if (ev.type === "truncated") {
    msg = ev.text || "answer cut at max_tokens";
  }
  if (ev.type === "usage" && ev.data) {
    const b = ev.data.budget || {};
    msg = `${Math.round((b.pressure || 0) * 100)}% · prompt ${b.last_prompt_tokens} · out ${b.last_output_tokens} · $${(ev.data.cost_usd || 0).toFixed(5)} · ${ev.data.latency_ms}ms`;
  }
  if (msg.length > 400) msg = msg.slice(0, 400) + "…";
  el.appendChild(span("t", t));
  el.appendChild(span("k", ev.type));
  el.appendChild(span("m", msg));
  box.appendChild(el);
  while (box.children.length > 400) box.removeChild(box.firstChild);
  box.scrollTop = box.scrollHeight;
}

function connect() {
  const es = new EventSource("/api/stream");
  es.onopen = () => {
    $("conn").classList.add("live");
  };
  es.onerror = () => {
    $("conn").classList.remove("live");
  };
  es.onmessage = () => {};
  [
    "session_start", "iteration_start", "injection", "assistant", "tool_call",
    "tool_result", "usage", "threshold", "handoff_start", "handoff_done",
    "session_end", "subagent_start", "subagent_done", "error", "truncated",
  ].forEach((kind) => {
    es.addEventListener(kind, (e) => {
      const ev = JSON.parse(e.data);
      addEvent(ev);
      if (ev.type === "usage" && ev.data && ev.data.budget) {
        state.pressure.push({ v: ev.data.budget.pressure || 0, boundary: false });
        if (state.pressure.length > 300) state.pressure.shift();
        drawSpark();
        paintStatusFromBudget(ev.data);
      }
      if (ev.type === "session_start") {
        if (state.pressure.length) state.pressure[state.pressure.length - 1].boundary = true;
        drawSpark();
      }
      if (["session_start", "handoff_done", "assistant", "tool_result", "session_end"].includes(ev.type)) {
        refreshStatus();
      }
    });
  });
}

// paint the gauge straight off the usage event, so the bar moves the instant a
// call lands rather than on the next poll
function paintStatusFromBudget(data) {
  const b = data.budget || {};
  const pct = Math.min(100, Math.round((b.pressure || 0) * 100));
  $("fill").style.width = pct + "%";
  $("s-pressure").textContent = pct + "%";
  $("s-used").textContent = (b.used || 0).toLocaleString();
  $("s-left").textContent = (b.remaining || 0).toLocaleString();
  $("s-spend").textContent = "$" + (data.spend_usd || 0).toFixed(4);
}

// ---------------------------------------------------------------- actions

async function send(text) {
  $("send").disabled = true;
  try {
    await api("/api/message", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ text }),
    });
  } finally {
    $("send").disabled = false;
    await loadTranscript();
    await refreshStatus();
  }
}

async function loadModels() {
  const models = await api("/api/models");
  const sel = $("model");
  sel.textContent = "";
  models.forEach((m) => {
    const o = document.createElement("option");
    o.value = m.key;
    // GET /api/models is llm.Models(): the prices are rates.in and rates.out, in
    // USD per million tokens (llm.Rates).
    const r = m.rates || {};
    o.textContent = `${m.key}  (${(m.context_window / 1000) | 0}k · $${r.in}/$${r.out})`;
    sel.appendChild(o);
  });
  const { status } = await api("/api/status");
  if (status.model) sel.value = status.model;
}

$("composer").addEventListener("submit", (e) => {
  e.preventDefault();
  const text = $("input").value.trim();
  if (!text) return;
  $("input").value = "";
  send(text);
});

$("input").addEventListener("keydown", (e) => {
  if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    $("composer").requestSubmit();
  }
});

$("handoff").addEventListener("click", async () => {
  $("handoff").disabled = true;
  await api("/api/handoff", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ reason: "manual-ui" }),
  });
  $("handoff").disabled = false;
  refreshStatus();
});

$("newlin").addEventListener("click", async () => {
  await api("/api/lineage", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ model: $("model").value }),
  });
  state.pressure = [];
  drawSpark();
  refreshStatus();
  loadTranscript();
});

$("model").addEventListener("change", async (e) => {
  await api("/api/model", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ model: e.target.value }),
  });
  refreshStatus();
});

window.addEventListener("resize", drawSpark);

loadModels();
loadTranscript();
refreshStatus();
connect();
setInterval(refreshStatus, 5000);
