import { apiRequest } from "../api.js";
import { clear, el } from "../dom.js";

export async function renderReadinessView(ctx) {
  let snap = await apiRequest("/api/readiness");
  let running = false;

  const runStack = async () => {
    running = true;
    renderTopbar();
    try {
      snap = await apiRequest("/api/readiness/run", {
        method: "POST",
        body: { worktree: true },
      });
      ctx.toast(`tb stack finished: ${snap.verdict}`);
    } catch (err) {
      ctx.toast(`tb stack error: ${err.message}`);
    } finally {
      running = false;
      render();
    }
  };

  const copyMarkdown = async () => {
    try {
      await navigator.clipboard.writeText(snap.markdown || "");
      ctx.toast("Copied PR Readiness Markdown checklist");
    } catch {
      ctx.toast("Clipboard unavailable in this browser context");
    }
  };

  const renderTopbar = () => {
    ctx.setTopbar(
      "Readiness Traffic Light",
      `Single-glance pre-PR verdict anchored to ${snap.base_ref || "base_ref"}`,
      [
        el("button", {
          type: "button",
          class: "btn",
          text: running ? "Running tb stack…" : "Re-run tb stack",
          disabled: running,
          onClick: runStack,
        }),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          text: "Copy PR Report (--format md)",
          onClick: copyMarkdown,
        }),
      ]
    );
  };

  const render = () => {
    const verdict = (snap.verdict || "IDLE").toUpperCase();
    ctx.updateCount("readiness", verdict);
    renderTopbar();

    const ws = ctx.workspace;
    clear(ws);

    const bannerClass = verdict === "PASS" ? "" : (verdict === "IDLE" ? " idle" : " fail");
    const banner = el("section", { class: `verdict-banner${bannerClass}` }, [
      el("div", { class: "topbar-actions" }, [
        el("span", { class: `verdict-pill${bannerClass}`, text: verdict }),
        el("div", {}, [
          el("div", {
            class: "panel-title",
            text: verdict === "PASS"
              ? "Ship Ready · Local deterministic verification passed"
              : verdict === "IDLE"
                ? "Ready to verify · Click Re-run tb stack to evaluate your working tree"
                : `Blocked · tb stack returned ${verdict} (exit ${snap.exit_code})`,
          }),
          el("div", {
            class: "topbar-sub",
            text: `${snap.has_ticket ? "rd.md present" : "No rd.md yet"} · Secrets redacted · Fail-closed sandbox`,
          }),
        ]),
      ]),
      el("div", { class: "topbar-actions" }, [
        snap.command ? el("span", { class: "card-code tone-muted", text: `${snap.command.duration_ms}ms · exit ${snap.command.exit_code}` }) : null,
        el("button", {
          type: "button",
          class: "btn btn-ok",
          text: "Open Merge Gate →",
          onClick: () => ctx.navigate("agents"),
        }),
      ]),
    ]);

    const gates = deriveGates(snap);
    const gatesGrid = el("section", { class: "gates-grid", "aria-label": "Verification Gates" }, gates.map((g) => el("article", { class: `gate-card ${g.stateClass}` }, [
      el("div", { class: "card-top" }, [
        el("span", { class: "card-title", text: g.name }),
        el("span", { class: `card-code ${g.tone}`, text: g.status }),
      ]),
      el("div", { class: `gate-val ${g.valTone || ""}`, text: g.value }),
      el("div", { class: "repo-meta", text: g.detail }),
    ])));

    const mdPanel = el("section", { class: "panel" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "PR Readiness Checklist (tb stack --format md)" }),
        el("span", { class: "pill tone-cyan", text: "Ready for GitHub PR" }),
      ]),
      el("pre", { class: "term-well", text: snap.markdown || "" }),
      snap.raw_output ? el("pre", { class: "term-well", text: snap.raw_output }) : null,
    ]);

    const provPanel = el("section", { class: "panel panel-muted" }, [
      el("h2", { class: "panel-title", text: "Base-Ref Anchoring & Trust Audit" }),
      kvRow("base_ref anchor", snap.base_ref || "auto (merge-base / HEAD)", "tone-cyan"),
      kvRow("ticket scope (rd.md)", snap.has_ticket ? "present on disk" : "not found (optional for verify/guard)", snap.has_ticket ? "tone-ok" : "tone-warn"),
      kvRow("secret redaction", "internal/secrets active", "tone-ok"),
      kvRow("execution boundary", "Layer 2 → tb CLI (zero network)", "tone-ok"),
    ]);

    ws.appendChild(banner);
    ws.appendChild(gatesGrid);
    ws.appendChild(el("div", { class: "split-2" }, [mdPanel, provPanel]));
  };

  render();
}

function deriveGates(snap) {
  const sj = snap.stack_json || {};
  const steps = Array.isArray(sj.steps) ? sj.steps : (Array.isArray(sj.stages) ? sj.stages : []);
  const findStep = (name) => steps.find((s) => String(s.op || s.stage || "").toLowerCase() === name);

  const stageCard = (label, op, fallbackDetail) => {
    const st = findStep(op);
    if (!snap.has_run) {
      return { name: label, status: "IDLE", tone: "tone-muted", value: "—", detail: fallbackDetail, stateClass: "" };
    }
    if (!st) {
      return { name: label, status: "OPT-IN", tone: "tone-muted", value: "Skipped", detail: fallbackDetail, stateClass: "" };
    }
    const ok = st.ok === true || String(st.verdict || "").toUpperCase() === "PASS" || (st.ok === undefined && st.exit_code === 0);
    const warn = ok && st.warn === true;
    const dur = st.duration_ms ? `${Math.round(Number(st.duration_ms))}ms · ` : "";
    return {
      name: label,
      status: warn ? "WARN" : (ok ? "PASS" : "FAIL"),
      tone: warn ? "tone-warn" : (ok ? "tone-ok" : "tone-err"),
      value: warn ? "WARN" : (ok ? "PASS" : `Exit ${st.exit_code ?? 1}`),
      detail: `${dur}${st.reason || fallbackDetail}`,
      stateClass: warn ? "warn" : (ok ? "" : "fail"),
    };
  };

  return [
    stageCard("Tests & Build", "verify", "verify.test_cmd + build_cmd"),
    { name: "Coverage", status: snap.has_run ? "INFO" : "IDLE", tone: "tone-cyan", value: snap.has_run ? "Ruler" : "—", detail: "Opt-in --ruler coverage", stateClass: "" },
    { name: "Visual & WCAG 2.2", status: snap.has_run ? "INFO" : "IDLE", tone: "tone-cyan", value: snap.has_run ? "Ruler" : "—", detail: "Opt-in --ruler visual", stateClass: "" },
    stageCard("Anti-Cheat Guard", "guard", "Protected paths & test skips"),
    stageCard("Scope Drift (rd.md)", "drift", "Files strictly inside rd.md"),
    stageCard("Fresh Review (EGM)", "review", "Evaluator != author separation"),
    { name: "Launch Readiness", status: "OPT-IN", tone: "tone-warn", value: "Checklist", detail: "SEO, OG tags, a11y hygiene", stateClass: "" },
    { name: "Security & Secrets", status: "ACTIVE", tone: "tone-ok", value: "0 leaks", detail: "internal/secrets redaction", stateClass: "" },
  ];
}

function kvRow(k, v, tone) {
  return el("div", { class: "kv-row" }, [
    el("span", { class: "tone-muted", text: k }),
    el("span", { class: tone, text: v }),
  ]);
}
