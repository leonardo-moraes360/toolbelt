import { apiRequest } from "../api.js";
import { clear, el } from "../dom.js";

export async function renderVisualView(ctx) {
  let snap = await apiRequest("/api/visual");
  let compareMode = "side-by-side";
  let selectedIdx = 0;
  let sliderPct = 50;
  let overlayOpacity = 0.5;
  let capturing = false;

  const getScreens = () => {
    if (snap.report && Array.isArray(snap.report.screens) && snap.report.screens.length > 0) {
      return snap.report.screens;
    }
    if (snap.manifest && Array.isArray(snap.manifest.screens)) {
      return snap.manifest.screens.map((s) => ({
        screen: s.name,
        mode: (s.modes && s.modes[0]) || "dark",
        similarity: 1,
        passed: true,
        skipped: true,
        skip_reason: "Not captured yet — click Re-capture",
        reference: s.references ? Object.values(s.references)[0] : "",
        capture: "",
        wcag_violations: [],
      }));
    }
    return [];
  };

  const runCapture = async () => {
    capturing = true;
    renderTopbar();
    try {
      snap = await apiRequest("/api/visual/capture", { method: "POST" });
      ctx.toast("Visual capture completed via tb verify run --ruler visual");
    } catch (err) {
      ctx.toast(`Visual capture failed: ${err.message}`);
    } finally {
      capturing = false;
      render();
    }
  };

  const copyDiffSummary = async () => {
    const screens = getScreens();
    const lines = [
      "## Visual & WCAG 2.2 Diff (`tb verify run --ruler visual`)",
      ...screens.map((s) => `- **${s.screen}** (${s.mode || "default"}): SSIM ${(Number(s.similarity || 0) * 100).toFixed(1)}% · ${s.passed ? "PASS" : "FAIL"} · WCAG violations: ${(s.wcag_violations || []).length}`),
    ];
    try {
      await navigator.clipboard.writeText(lines.join("\n"));
      ctx.toast("Copied Visual Diff summary to clipboard");
    } catch {
      ctx.toast("Clipboard unavailable in this browser context");
    }
  };

  const renderTopbar = () => {
    const modeSeg = el("div", { class: "seg-control" }, [
      segBtn("Side-by-Side", compareMode === "side-by-side", () => { compareMode = "side-by-side"; render(); }),
      segBtn("Slider", compareMode === "slider", () => { compareMode = "slider"; render(); }),
      segBtn("Overlay", compareMode === "overlay", () => { compareMode = "overlay"; render(); }),
    ]);

    ctx.setTopbar(
      "Visual Diff Gallery",
      "Baseline vs. current screenshots & deterministic WCAG 2.2 contrast audit",
      [
        modeSeg,
        el("button", { type: "button", class: "btn", text: "Copy Diff to PR", onClick: copyDiffSummary }),
        el("button", {
          type: "button",
          class: "btn btn-primary",
          text: capturing ? "Capturing…" : "Re-capture",
          disabled: capturing,
          onClick: runCapture,
        }),
      ]
    );
  };

  const render = () => {
    const screens = getScreens();
    ctx.updateCount("visual", String(screens.length));
    renderTopbar();

    const ws = ctx.workspace;
    clear(ws);

    if (selectedIdx >= screens.length) selectedIdx = 0;
    const current = screens[selectedIdx] || null;

    const rail = el("aside", { class: "panel panel-muted" }, [
      el("div", { class: "panel-hdr" }, [
        el("span", { class: "nav-label", text: `SCREENS (${screens.length})` }),
        el("span", { class: "pill tone-cyan", text: snap.has_manifest ? "screens.yaml" : "no manifest" }),
      ]),
      ...(screens.length === 0
        ? [el("div", { class: "empty-state", text: "No .toolbelt/screens.yaml detected yet. Add screens.yaml or click Re-capture to run tb verify run --ruler visual." })]
        : screens.map((sc, idx) => {
            const pct = sc.skipped ? "IDLE" : `${(Number(sc.similarity || 0) * 100).toFixed(1)}%`;
            const tone = sc.skipped ? "tone-muted" : (sc.passed ? "tone-ok" : "tone-warn");
            return el("button", {
              type: "button",
              class: `screen-item${idx === selectedIdx ? " active" : ""}`,
              onClick: () => { selectedIdx = idx; render(); },
            }, [
              el("div", { class: "card-top" }, [
                el("span", { class: "card-title", text: sc.screen || `Screen ${idx + 1}` }),
                el("span", { class: `card-code ${tone}`, text: pct }),
              ]),
              el("div", { class: "repo-meta", text: `${sc.mode || "default"} · ${(sc.wcag_violations || []).length} WCAG findings` }),
            ]);
          })),
      el("div", { class: "trust-box" }, [
        el("div", { class: "card-code tone-muted", text: ".toolbelt/screens.yaml" }),
        el("div", { class: "card-summary", text: "Deterministic local Playwright capture & WCAG 2.2 AA contrast audit." }),
      ]),
    ]);

    const stageCol = el("div", { class: "main-col" });
    stageCol.style.gap = "14px";

    const diffStage = el("section", { class: "panel panel-muted" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: current ? `${current.screen} · ${compareMode}` : "Visual Comparison Stage" }),
        current ? el("div", { class: "topbar-actions" }, [
          el("span", { class: `pill ${current.passed ? "tone-ok" : "tone-warn"}`, text: current.skipped ? "NOT CAPTURED" : `SSIM ${Number(current.similarity || 0).toFixed(3)}` }),
          el("span", { class: "pill tone-cyan", text: current.size_match === false ? "SIZE MISMATCH" : "SIZE MATCH" }),
        ]) : null,
      ]),
      renderCompareStage(current, compareMode, sliderPct, overlayOpacity, (v) => { sliderPct = v; }, (v) => { overlayOpacity = v; }),
    ]);

    const violations = (current && current.wcag_violations) || (snap.report && snap.report.wcag_violations) || [];
    const wcagPanel = el("section", { class: "panel" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "WCAG 2.2 Contrast Audit" }),
        el("span", {
          class: `pill ${violations.length === 0 ? "tone-ok" : "tone-err"}`,
          text: violations.length === 0 ? "0 CONTRAST FAILURES" : `${violations.length} FIX NEEDED`,
        }),
      ]),
      ...(violations.length === 0
        ? [el("div", { class: "empty-state", text: snap.report ? "All measured text and control pairs pass WCAG 2.2 AA contrast thresholds." : "Run Re-capture to execute tb verify run --ruler visual and inspect WCAG 2.2 contrast ratios." })]
        : violations.map((v) => el("div", { class: "wcag-row fail" }, [
            el("span", { class: "card-title", text: v.selector || v.element || "Element" }),
            el("span", { class: "card-code tone-pink", text: `${v.fg || "?"} on ${v.bg || "?"} (${v.message || "below threshold"})` }),
            el("span", { class: "card-code tone-err", text: v.ratio ? `${Number(v.ratio).toFixed(2)} : 1` : "FAIL" }),
            el("span", { class: "card-code tone-err", text: "AA FAIL" }),
          ]))),
      snap.raw_output ? el("pre", { class: "term-well", text: snap.raw_output }) : null,
    ]);

    stageCol.appendChild(diffStage);
    stageCol.appendChild(wcagPanel);

    ws.appendChild(el("div", { class: "visual-layout" }, [rail, stageCol]));
  };

  render();
}

function renderCompareStage(sc, mode, sliderPct, overlayOpacity, onSlider, onOverlay) {
  if (!sc) {
    return el("div", { class: "empty-state", text: "Select a screen or click Re-capture to run tb verify --ruler visual." });
  }
  const refSrc = sc.reference ? `/api/visual/image?path=${encodeURIComponent(sc.reference)}` : "";
  const curSrc = sc.capture ? `/api/visual/image?path=${encodeURIComponent(sc.capture)}` : "";

  if (!refSrc && !curSrc) {
    return el("div", { class: "empty-state", text: sc.skip_reason || "No baseline or capture PNG available for this screen yet. Click Re-capture." });
  }

  if (mode === "side-by-side") {
    return el("div", { class: "compare-grid" }, [
      el("div", { class: "compare-box" }, [
        el("div", { class: "card-code tone-muted", text: `BASELINE · ${sc.reference || "none"}` }),
        el("div", { class: "compare-img-wrap" }, refSrc ? [el("img", { src: refSrc, alt: `${sc.screen} baseline` })] : [el("span", { class: "tone-muted", text: "No baseline image" })]),
      ]),
      el("div", { class: "compare-box" }, [
        el("div", { class: "card-code tone-cyan", text: `CURRENT · ${sc.capture || "none"}` }),
        el("div", { class: "compare-img-wrap" }, curSrc ? [el("img", { src: curSrc, alt: `${sc.screen} current` })] : [el("span", { class: "tone-muted", text: "No current capture" })]),
      ]),
    ]);
  }

  const stage = el("div", { class: "slider-stage" }, [
    refSrc ? el("img", { src: refSrc, alt: `${sc.screen} baseline` }) : el("span", { class: "tone-muted", text: "No baseline" }),
  ]);
  let over = null;
  if (curSrc) {
    over = el("div", { class: "slider-overlay" }, [el("img", { src: curSrc, alt: `${sc.screen} current` })]);
    if (mode === "slider") {
      over.style.clipPath = `inset(0 ${100 - sliderPct}% 0 0)`;
    } else {
      over.style.opacity = String(overlayOpacity);
    }
    stage.appendChild(over);
  }

  const labelEl = el("span", {
    text: mode === "slider" ? `Split position: ${sliderPct}%` : `Overlay opacity: ${Math.round(overlayOpacity * 100)}%`,
  });
  const range = el("input", {
    type: "range",
    min: "0",
    max: "100",
    value: String(mode === "slider" ? sliderPct : Math.round(overlayOpacity * 100)),
    onInput: (e) => {
      const val = Number(e.target.value);
      if (mode === "slider") {
        onSlider(val);
        labelEl.textContent = `Split position: ${val}%`;
        if (over) over.style.clipPath = `inset(0 ${100 - val}% 0 0)`;
      } else {
        const op = val / 100;
        onOverlay(op);
        labelEl.textContent = `Overlay opacity: ${val}%`;
        if (over) over.style.opacity = String(op);
      }
    },
  });

  return el("div", {}, [
    stage,
    el("div", { class: "kv-row" }, [labelEl, range]),
  ]);
}

function segBtn(label, active, onClick) {
  return el("button", { type: "button", class: `seg-btn${active ? " active" : ""}`, text: label, onClick });
}
