import { apiRequest, setCommandHook } from "./api.js";
import { clear, el } from "./dom.js";
import { renderAgentsView } from "./views/agents.js";
import { renderPipelineView } from "./views/pipeline.js";
import { renderReadinessView } from "./views/readiness.js";
import { renderVaultView } from "./views/vault.js";
import { renderVisualView } from "./views/visual.js";

const VIEWS = {
  pipeline: renderPipelineView,
  visual: renderVisualView,
  readiness: renderReadinessView,
  agents: renderAgentsView,
  vault: renderVaultView,
};

let activeView = "pipeline";
let navSeq = 0;
let toastTimer = null;

const workspaceEl = document.getElementById("workspace");
const topbarTitleEl = document.getElementById("topbar-title");
const topbarSubEl = document.getElementById("topbar-sub");
const topbarActionsEl = document.getElementById("topbar-actions");
const cliCmdEl = document.getElementById("cli-cmd");
const cliMetaEl = document.getElementById("cli-meta");
const modalRoot = document.getElementById("modal-root");
const toastEl = document.getElementById("toast");

function applyTheme(theme) {
  const next = theme === "light" ? "light" : "dark";
  if (next === "light") {
    document.documentElement.setAttribute("data-theme", "light");
  } else {
    document.documentElement.removeAttribute("data-theme");
  }
  try {
    localStorage.setItem("tb-studio-theme", next);
  } catch {
    // ignore storage errors
  }
  document.querySelectorAll("[data-theme-set]").forEach((btn) => {
    btn.classList.toggle("active", btn.getAttribute("data-theme-set") === next);
  });
}

function showToast(msg) {
  toastEl.textContent = msg;
  toastEl.classList.remove("hidden");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => toastEl.classList.add("hidden"), 3400);
}

function openModal(contentNode) {
  clear(modalRoot);
  modalRoot.appendChild(contentNode);
  modalRoot.classList.remove("hidden");
}

function closeModal() {
  modalRoot.classList.add("hidden");
  clear(modalRoot);
}

modalRoot.addEventListener("click", (e) => {
  if (e.target === modalRoot) closeModal();
});

document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && !modalRoot.classList.contains("hidden")) {
    closeModal();
  }
});

function updateCommandBar(entry) {
  if (!entry) return;
  cliCmdEl.textContent = entry.command || "$ tb --json";
  const parts = [`${entry.duration_ms}ms`, `exit ${entry.exit_code}`];
  if (entry.redacted) parts.push("secrets redacted");
  parts.push("0 network");
  cliMetaEl.textContent = parts.join(" · ");
}

setCommandHook(updateCommandBar);

const viewCtx = {
  workspace: workspaceEl,
  setTopbar(title, sub, actions = []) {
    topbarTitleEl.textContent = title;
    topbarSubEl.textContent = sub;
    clear(topbarActionsEl);
    for (const a of actions) {
      if (a) topbarActionsEl.appendChild(a);
    }
  },
  updateCount(viewName, text) {
    const node = document.getElementById(`cnt-${viewName}`);
    if (node) node.textContent = text;
  },
  toast: showToast,
  openModal,
  closeModal,
  navigate: (viewName, opts) => switchView(viewName, opts),
};

async function switchView(name, opts = {}) {
  if (!VIEWS[name]) return;
  const seq = ++navSeq;
  activeView = name;
  document.querySelectorAll(".nav-btn").forEach((b) => {
    b.classList.toggle("active", b.getAttribute("data-view") === name);
  });
  clear(workspaceEl);
  workspaceEl.appendChild(el("div", { class: "empty-state", text: "Loading from local tb engine…" }));
  const scopedCtx = {
    ...viewCtx,
    setTopbar(title, sub, actions) {
      if (seq !== navSeq) return;
      viewCtx.setTopbar(title, sub, actions);
    },
  };
  try {
    await VIEWS[name](scopedCtx, opts);
  } catch (err) {
    if (seq !== navSeq) return;
    clear(workspaceEl);
    workspaceEl.appendChild(el("div", { class: "panel" }, [
      el("h2", { class: "panel-title tone-err", text: "Unable to load view" }),
      el("p", { class: "card-summary", text: err.message }),
    ]));
  }
}

async function openAuditLog() {
  try {
    const res = await apiRequest("/api/commands");
    const list = res.commands || [];
    const card = el("div", { class: "modal-card" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "Layer-1 CLI Audit Log (Redacted)" }),
        el("button", { type: "button", class: "btn btn-sm", text: "Close", onClick: closeModal }),
      ]),
      el("pre", {
        class: "term-well",
        text: list.length === 0
          ? "No commands recorded yet."
          : list.map((c) => `[${c.exit_code}] ${c.duration_ms}ms  ${c.command}`).join("\n"),
      }),
    ]);
    openModal(card);
  } catch (err) {
    showToast(`Audit log error: ${err.message}`);
  }
}

async function boot() {
  const savedTheme = (() => {
    try {
      return localStorage.getItem("tb-studio-theme") || "dark";
    } catch {
      return "dark";
    }
  })();
  applyTheme(savedTheme);

  document.querySelectorAll("[data-theme-set]").forEach((btn) => {
    btn.addEventListener("click", () => applyTheme(btn.getAttribute("data-theme-set")));
  });
  document.querySelectorAll(".nav-btn").forEach((btn) => {
    btn.addEventListener("click", () => switchView(btn.getAttribute("data-view")));
  });
  document.getElementById("btn-audit-log").addEventListener("click", openAuditLog);

  try {
    const meta = await apiRequest("/api/meta");
    document.getElementById("repo-name").textContent = meta.repo_name || "repository";
    document.getElementById("repo-meta").textContent = `${meta.git_branch || "main"} · ${meta.has_rd_md ? "rd.md ready" : "local"}`;
    document.getElementById("trust-version").textContent = `${meta.tb_version} · core offline`;
    if (meta.mem_check && typeof meta.mem_check.count === "number") {
      viewCtx.updateCount("vault", `${meta.mem_check.count}/${meta.mem_check.count}`);
    }
    if (Array.isArray(meta.commands) && meta.commands.length > 0) {
      updateCommandBar(meta.commands[0]);
    }
  } catch (err) {
    showToast(`Session error: ${err.message}`);
  }

  await switchView(activeView);
}

boot().catch((err) => {
  showToast(`Studio failed to start: ${err && err.message ? err.message : String(err)}`);
});
