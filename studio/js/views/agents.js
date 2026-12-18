import { apiRequest } from "../api.js";
import { clear, el } from "../dom.js";

export async function renderAgentsView(ctx) {
  let data = await apiRequest("/api/agents");
  let dryRunOut = null;
  let ticketInputVal = "";
  let busy = false;

  const refresh = async () => {
    busy = true;
    renderTopbar();
    try {
      data = await apiRequest("/api/agents");
      ctx.toast("Refreshed bus tree, router & watchdog telemetry");
    } catch (err) {
      ctx.toast(`Refresh error: ${err.message}`);
    } finally {
      busy = false;
      render();
    }
  };

  const runDryRun = async () => {
    const tickets = parseTicketList(ticketInputVal);
    busy = true;
    render();
    try {
      dryRunOut = await apiRequest("/api/merge/dry-run", {
        method: "POST",
        body: { tickets },
      });
      ctx.toast(`Dry-run completed (exit ${dryRunOut.exit_code})`);
    } catch (err) {
      ctx.toast(`Dry-run failed: ${err.message}`);
    } finally {
      busy = false;
      render();
    }
  };

  const openConfirmMerge = () => {
    const tickets = parseTicketList(ticketInputVal);
    if (tickets.length === 0) {
      ctx.toast("Enter at least one done ticket ID before merging");
      return;
    }
    const card = el("div", { class: "modal-card" }, [
      el("h2", { class: "panel-title", text: "Confirm Atomic Merge (tb merge)" }),
      el("p", {
        class: "card-summary",
        text: `This will execute \`tb merge --json ${tickets.join(" ")}\` and atomically advance the target branch if conflict-free.`,
      }),
      el("div", { class: "card-actions" }, [
        el("button", { type: "button", class: "btn", text: "Cancel", onClick: () => ctx.closeModal() }),
        el("button", {
          type: "button",
          class: "btn btn-ok",
          text: "Confirm Atomic Merge",
          onClick: async () => {
            ctx.closeModal();
            try {
              dryRunOut = await apiRequest("/api/merge/execute", {
                method: "POST",
                body: { tickets, confirm: true },
              });
              ctx.toast(`tb merge finished (exit ${dryRunOut.exit_code})`);
              render();
            } catch (err) {
              ctx.toast(`Merge failed: ${err.message}`);
            }
          },
        }),
      ]),
    ]);
    ctx.openModal(card);
  };

  const renderTopbar = () => {
    const alerts = extractAlerts(data.watchdog);
    ctx.setTopbar(
      "Agents & Merge Control",
      "Read-only router, watchdog & bus tree telemetry + human-confirmed atomic merge",
      [
        el("span", {
          class: `pill pill-round ${alerts.length === 0 ? "tone-ok" : "tone-warn"}`,
          text: `Watchdog: ${alerts.length} alerts`,
        }),
        el("button", {
          type: "button",
          class: "btn",
          text: busy ? "Refreshing…" : "Refresh Bus Tree",
          disabled: busy,
          onClick: refresh,
        }),
      ]
    );
  };

  const render = () => {
    const workspaces = (data.workspaces && Array.isArray(data.workspaces.workspaces)) ? data.workspaces.workspaces : [];
    const alerts = extractAlerts(data.watchdog);
    const doneTickets = (data.board && Array.isArray(data.board.done)) ? data.board.done : [];
    if (!ticketInputVal && doneTickets.length > 0) {
      ticketInputVal = doneTickets.map((t) => t.id).filter(Boolean).join(", ");
    }

    ctx.updateCount("agents", workspaces.length > 0 ? `${workspaces.length} wt` : "idle");
    renderTopbar();

    const ws = ctx.workspace;
    clear(ws);

    const leftCol = el("div", { class: "main-col" });
    leftCol.style.gap = "14px";

    const routerStatus = (data.router && data.router.status) || "none";
    const busTrees = extractBusTrees(data.bus_tree);
    const treeChildren = [
      ...workspaces.map((w) => el("div", { class: "tree-node" }, [
        bar("var(--status-ok)"),
        el("div", { class: "nav-title" }, [
          el("div", { class: "card-code", text: w.branch || w.id || w.path }),
          el("div", { class: "repo-meta", text: w.path || w.base_ref || "isolated worktree" }),
        ]),
        el("span", { class: "card-code tone-ok", text: "WORKTREE" }),
      ])),
      ...busTrees.map((t) => el("div", { class: "tree-node" }, [
        bar("var(--brand-magenta)"),
        el("div", { class: "nav-title" }, [
          el("div", { class: "card-code", text: t.thread || t.id || "bus thread" }),
          el("div", { class: "repo-meta", text: `owner: ${t.owner || "unassigned"} · state: ${t.state || "open"}` }),
        ]),
        el("span", { class: "card-code tone-cyan", text: String(t.state || "BUS").toUpperCase() }),
      ])),
    ];
    const treeCard = el("section", { class: "panel" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "Agent Hierarchy & Bus Tree (tb bus tree)" }),
        el("span", { class: "pill", text: "Read-only telemetry" }),
      ]),
      el("div", { class: "tree-node root" }, [
        bar("var(--brand-cyan)"),
        el("div", { class: "nav-title" }, [
          el("div", { class: "card-code", text: `router · status: ${routerStatus}` }),
          el("div", { class: "repo-meta", text: `Active worktrees: ${workspaces.length} · Bus threads: ${busTrees.length} · Done tickets: ${doneTickets.length}` }),
        ]),
        el("span", { class: `card-code ${routerStatus === "running" ? "tone-cyan" : "tone-muted"}`, text: String(routerStatus).toUpperCase() }),
      ]),
      el("div", { class: "tree-children" }, treeChildren.length === 0
        ? [el("div", { class: "empty-state", text: "No active worktrees or running multi-vendor bus agents right now." })]
        : treeChildren),
    ]);

    const feedCard = el("section", { class: "panel panel-muted" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "Watchdog & Bus Events (tb watchdog alerts)" }),
        el("span", { class: `card-code ${alerts.length === 0 ? "tone-ok" : "tone-warn"}`, text: `${alerts.length} alerts` }),
      ]),
      ...(alerts.length === 0
        ? [el("div", { class: "empty-state", text: "Zero watchdog alerts. Lease epochs and sandboxes are clean." })]
        : alerts.slice(0, 8).map((a) => el("div", { class: "kv-row" }, [
            el("span", { class: "tone-warn", text: a.kind || a.type || "ALERT" }),
            el("span", { class: "tone-muted", text: a.message || JSON.stringify(a) }),
          ]))),
    ]);

    leftCol.appendChild(treeCard);
    leftCol.appendChild(feedCard);

    const inputEl = el("input", {
      type: "text",
      placeholder: "e.g. TKT-001, TKT-002",
      value: ticketInputVal,
      onInput: (e) => { ticketInputVal = e.target.value; },
    });

    const mergePanel = el("section", { class: "panel panel-ok" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "Human-Confirmed Merge Gate" }),
        el("span", { class: "pill tone-ok", text: dryRunOut ? `EXIT ${dryRunOut.exit_code}` : "DRY-RUN FIRST" }),
      ]),
      el("div", { class: "field" }, [
        el("label", { text: "Done ticket IDs to merge (comma-separated)" }),
        inputEl,
      ]),
      el("div", { class: "panel panel-muted" }, [
        el("div", { class: "nav-label", text: "PRE-MERGE SAFETY GUARANTEES" }),
        el("div", { class: "inv-item", text: "✓ Dry-run executes in detached temporary worktree" }),
        el("div", { class: "inv-item", text: "✓ Atomic branch fast-forward only on human confirmation" }),
        el("div", { class: "inv-item", text: "✓ Layer-1 tb enforces guard & base_ref invariants" }),
      ]),
      dryRunOut ? el("pre", { class: "term-well", text: JSON.stringify(dryRunOut.result, null, 2) }) : null,
      el("div", { class: "card-actions" }, [
        el("button", { type: "button", class: "btn", text: "Run Dry-Run Preview", disabled: busy, onClick: runDryRun }),
        el("button", { type: "button", class: "btn btn-ok", text: "Confirm Atomic Merge", disabled: busy, onClick: openConfirmMerge }),
      ]),
    ]);

    ws.appendChild(el("div", { class: "agents-grid" }, [leftCol, mergePanel]));
  };

  render();
}

function parseTicketList(str) {
  return String(str || "")
    .split(/[,\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function extractAlerts(wd) {
  if (!wd) return [];
  if (Array.isArray(wd)) return wd;
  if (Array.isArray(wd.alerts)) return wd.alerts;
  return [];
}

function extractBusTrees(bt) {
  if (!bt) return [];
  if (Array.isArray(bt)) return bt;
  if (Array.isArray(bt.trees)) return bt.trees;
  if (Array.isArray(bt.roots)) return bt.roots;
  return [];
}

function bar(color) {
  const d = el("div", { class: "tree-bar" });
  d.style.background = color;
  return d;
}
