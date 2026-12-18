import { apiRequest } from "../api.js";
import { clear, el } from "../dom.js";

const COLUMNS = [
  { id: "discovery", title: "01 · DISCOVERY", sub: "Problem, interviews & KPIs", accent: "var(--brand-magenta)", tone: "tone-pink" },
  { id: "framing", title: "02 · FRAMING", sub: "Prototypes & Go/No-Go gate", accent: "var(--brand-pink)", tone: "tone-pink" },
  { id: "backlog", title: "03 · BACKLOG", sub: "PRD, stories, criteria & DoD", accent: "var(--brand-purple)", tone: "tone-cyan" },
  { id: "build_qa", title: "04-05 · BUILD/QA", sub: "Prod code, QA & tb stack", accent: "var(--brand-cyan)", tone: "tone-cyan" },
  { id: "rollout_learn", title: "06-07 · ROLLOUT", sub: "Deploy, metrics & iterate", accent: "var(--status-ok)", tone: "tone-ok" },
];

export async function renderPipelineView(ctx) {
  let trackFilter = "all";
  let stageFilter = null;
  let data = await apiRequest("/api/pipeline");

  ctx.updateCount("pipeline", String(data.total || 0));

  const renderTopbar = () => {
    const seg = el("div", { class: "seg-control" }, [
      segBtn(`All (${data.total})`, trackFilter === "all" && !stageFilter, () => {
        trackFilter = "all";
        stageFilter = null;
        renderBody();
      }),
      segBtn("Discovery 1–3", trackFilter === "discovery", () => {
        trackFilter = "discovery";
        stageFilter = null;
        renderBody();
      }),
      segBtn("Delivery 4–7", trackFilter === "delivery", () => {
        trackFilter = "delivery";
        stageFilter = null;
        renderBody();
      }),
    ]);

    ctx.setTopbar(
      "Product Pipeline",
      "Dual-Track product flow: Discovery (1–3) → Delivery & Learn (4–7)",
      [
        seg,
        el("button", {
          type: "button",
          class: "btn",
          text: "+ Opportunity",
          onClick: () => openCreateModal("discovery"),
        }),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          text: "+ New Prototype",
          onClick: () => openCreateModal("framing"),
        }),
      ]
    );
  };

  const openCreateModal = (defaultStage) => {
    const titleInput = el("input", { type: "text", placeholder: "e.g. Annual Billing Toggle & Proration", required: true });
    const stageSelect = el("select", {}, [
      el("option", { value: "discovery", text: "01 · Discovery (Opportunity / Hypothesis)", selected: defaultStage === "discovery" }),
      el("option", { value: "framing", text: "02 · Framing (Disposable Prototype / Spike)", selected: defaultStage === "framing" }),
      el("option", { value: "backlog", text: "03 · Backlog (PRD / Stories / DoD)", selected: defaultStage === "backlog" }),
      el("option", { value: "rollout", text: "06 · Rollout (Canary / Launch)", selected: defaultStage === "rollout" }),
      el("option", { value: "learn", text: "07 · Learn (Post-Deploy Outcome)", selected: defaultStage === "learn" }),
    ]);
    const ownerInput = el("input", { type: "text", placeholder: "PM / PO / Builder", value: defaultStage === "framing" ? "Builder" : "PM" });
    const kpiInput = el("input", { type: "text", placeholder: "e.g. +12% annual conversion" });
    const summaryArea = el("textarea", { rows: 3, placeholder: "Problem statement, interviews, hypothesis, or Go/No-Go goal…" });

    const form = el("form", {
      class: "modal-card",
      onSubmit: async (ev) => {
        ev.preventDefault();
        try {
          await apiRequest("/api/pipeline/items", {
            method: "POST",
            body: {
              title: titleInput.value,
              stage: stageSelect.value,
              owner: ownerInput.value,
              kpi: kpiInput.value,
              summary: summaryArea.value,
            },
          });
          ctx.closeModal();
          ctx.toast("Saved product note atomically in .toolbelt/vault/");
          data = await apiRequest("/api/pipeline");
          ctx.updateCount("pipeline", String(data.total || 0));
          renderTopbar();
          renderBody();
        } catch (err) {
          ctx.toast(`Error: ${err.message}`);
        }
      },
    }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: defaultStage === "framing" ? "New Prototype / Framing Spike" : "New Product Opportunity" }),
        el("button", { type: "button", class: "btn btn-sm", text: "Close", onClick: () => ctx.closeModal() }),
      ]),
      el("div", { class: "field" }, [el("label", { text: "Title" }), titleInput]),
      el("div", { class: "field" }, [el("label", { text: "Lifecycle Stage" }), stageSelect]),
      el("div", { class: "field" }, [el("label", { text: "Owner Role" }), ownerInput]),
      el("div", { class: "field" }, [el("label", { text: "Target KPI / Metric (optional)" }), kpiInput]),
      el("div", { class: "field" }, [el("label", { text: "Notes" }), summaryArea]),
      el("div", { class: "card-actions" }, [
        el("button", { type: "button", class: "btn", text: "Cancel", onClick: () => ctx.closeModal() }),
        el("button", { type: "submit", class: "btn btn-primary", text: "Save to .toolbelt/vault/" }),
      ]),
    ]);
    ctx.openModal(form);
    titleInput.focus();
  };

  const moveStage = async (item, nextStage, label) => {
    try {
      await apiRequest("/api/pipeline/items", {
        method: "PATCH",
        body: { path: item.path, stage: nextStage },
      });
      ctx.toast(`${item.code}: moved to ${label}`);
      data = await apiRequest("/api/pipeline");
      ctx.updateCount("pipeline", String(data.total || 0));
      renderTopbar();
      renderBody();
    } catch (err) {
      ctx.toast(`Move failed: ${err.message}`);
    }
  };

  const renderBody = () => {
    const ws = ctx.workspace;
    clear(ws);

    const stages = data.stages || [];
    const track1 = stages.filter((s) => s.track === "discovery");
    const track2 = stages.filter((s) => s.track === "delivery");

    const strip = el("section", { class: "lifecycle-strip", "aria-label": "Dual-Track 7-Stage Product Lifecycle" }, [
      el("div", { class: "track-box discovery" }, [
        el("div", { class: "track-hdr" }, [
          el("span", { class: "track-lbl pink", text: "TRACK 1 · PRODUCT DISCOVERY" }),
          el("span", { class: "track-who", text: "PM · PO · Design · Builder" }),
        ]),
        el("div", { class: "stage-grid-3" }, track1.map((st) => stageChip(st, "tone-pink"))),
      ]),
      el("div", { class: "track-box delivery" }, [
        el("div", { class: "track-hdr" }, [
          el("span", { class: "track-lbl cyan", text: "TRACK 2 · DELIVERY, QA & OUTCOMES" }),
          el("span", { class: "track-who", text: "Eng · QA · DevOps · PM" }),
        ]),
        el("div", { class: "stage-grid-4" }, track2.map((st) => stageChip(st, st.number >= "06" ? "tone-ok" : "tone-cyan"))),
      ]),
    ]);

    const filteredItems = (data.items || []).filter((item) => {
      if (stageFilter && item.stage !== stageFilter) return false;
      if (trackFilter !== "all" && item.track !== trackFilter) return false;
      return true;
    });

    const board = el("section", { class: "board-grid", "aria-label": "Product Pipeline Columns" }, COLUMNS.map((col) => {
      const colItems = filteredItems.filter((it) => it.column === col.id);
      const accentBar = el("div", { class: "col-accent" });
      accentBar.style.background = col.accent;

      return el("div", { class: "board-col" }, [
        accentBar,
        el("div", { class: "col-hdr" }, [
          el("span", { class: "col-title", text: col.title }),
          el("span", { class: `pill pill-round ${col.tone}`, text: String(colItems.length) }),
        ]),
        el("div", { class: "col-sub", text: col.sub }),
        ...(colItems.length === 0
          ? [el("div", { class: "empty-state", text: "No items in this stage yet." })]
          : colItems.map((item) => renderCard(item))),
      ]);
    }));

    ws.appendChild(strip);
    ws.appendChild(board);
    renderTopbar();
  };

  const stageChip = (st, toneClass) => el("button", {
    type: "button",
    class: `stage-chip${stageFilter === st.id ? " active" : ""}`,
    onClick: () => {
      stageFilter = stageFilter === st.id ? null : st.id;
      trackFilter = "all";
      renderBody();
    },
  }, [
    el("div", { class: "stage-chip-top" }, [
      el("span", { class: toneClass, text: `${st.number} ${st.label}` }),
      el("span", { class: "tone-muted", text: String(st.count) }),
    ]),
    el("div", { class: "stage-chip-sub", text: st.subtitle }),
  ]);

  const renderCard = (item) => {
    const actions = [];
    if (item.editable) {
      if (item.stage === "discovery") {
        actions.push(el("button", { type: "button", class: "btn btn-sm", text: "→ Framing", onClick: () => moveStage(item, "framing", "02 Framing") }));
      } else if (item.stage === "framing") {
        actions.push(el("button", { type: "button", class: "btn btn-sm btn-primary", text: "→ PRD", onClick: () => moveStage(item, "backlog", "03 Backlog") }));
        actions.push(el("button", { type: "button", class: "btn btn-sm btn-danger", text: "Kill", onClick: () => moveStage(item, "killed", "Killed") }));
      } else if (item.stage === "backlog") {
        actions.push(el("button", { type: "button", class: "btn btn-sm", text: "Hand off →", onClick: () => moveStage(item, "build", "04 Build") }));
      } else if (item.stage === "rollout") {
        actions.push(el("button", { type: "button", class: "btn btn-sm btn-ok", text: "Log Learn", onClick: () => moveStage(item, "learn", "07 Learn") }));
      }
      actions.push(el("button", {
        type: "button",
        class: "btn btn-sm",
        text: "Vault",
        onClick: () => ctx.navigate("vault", { notePath: item.path }),
      }));
    }

    const highlight = item.badge_tone === "ok" && item.column === "build_qa" ? " highlight-ok" : "";
    return el("article", { class: `pipe-card${highlight}` }, [
      el("div", { class: "card-top" }, [
        el("span", { class: `card-code tone-${item.badge_tone || "cyan"}`, text: item.code }),
        el("span", { class: `pill tone-${item.badge_tone || "muted"}`, text: item.badge || item.stage }),
      ]),
      el("div", { class: "card-title", text: item.title }),
      el("div", { class: "card-summary", text: item.summary }),
      item.kpi ? el("div", { class: "card-kpi", text: `KPI: ${item.kpi}` }) : null,
      actions.length > 0 ? el("div", { class: "card-actions" }, actions) : null,
    ]);
  };

  renderTopbar();
  renderBody();
}

function segBtn(label, active, onClick) {
  return el("button", {
    type: "button",
    class: `seg-btn${active ? " active" : ""}`,
    text: label,
    onClick,
  });
}
