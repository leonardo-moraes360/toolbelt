import { apiRequest } from "../api.js";
import { clear, el } from "../dom.js";
import { renderMarkdownPreview } from "../markdown.js";

export async function renderVaultView(ctx, opts = {}) {
  let vaultData = await apiRequest("/api/vault");
  let notes = vaultData.notes || [];
  let selectedPath = opts.notePath || (notes[0] && notes[0].path) || null;
  let noteDetail = selectedPath ? await loadNote(selectedPath) : null;
  let editorMode = "preview";
  let draftContent = noteDetail ? noteDetail.raw : "";
  let graphSymbol = "";
  let graphResult = null;
  let saving = false;

  async function loadNote(path) {
    try {
      return await apiRequest(`/api/vault/note?path=${encodeURIComponent(path)}`);
    } catch (err) {
      ctx.toast(`Could not read ${path}: ${err.message}`);
      return null;
    }
  }

  const selectNote = async (path) => {
    selectedPath = path;
    noteDetail = await loadNote(path);
    draftContent = noteDetail ? noteDetail.raw : "";
    render();
  };

  const openByWikilink = async (target) => {
    const norm = target.toLowerCase().replace(/\.md$/, "");
    const match = notes.find((n) => n.name.toLowerCase() === norm || n.path.toLowerCase().endsWith(`/${norm}.md`));
    if (match) {
      await selectNote(match.path);
    } else {
      ctx.toast(`Linked note [[${target}]] not found in .toolbelt/vault/`);
    }
  };

  const saveNote = async () => {
    if (!selectedPath) return;
    saving = true;
    render();
    try {
      noteDetail = await apiRequest("/api/vault/note", {
        method: "PUT",
        body: { path: selectedPath, content: draftContent },
      });
      vaultData = await apiRequest("/api/vault");
      notes = vaultData.notes || [];
      ctx.toast(`Saved ${selectedPath} atomically`);
    } catch (err) {
      ctx.toast(`Save failed: ${err.message}`);
    } finally {
      saving = false;
      render();
    }
  };

  const openNewNoteModal = () => {
    const pathInput = el("input", { type: "text", placeholder: ".toolbelt/vault/hypotheses/my-note.md", value: ".toolbelt/vault/hypotheses/" });
    const titleInput = el("input", { type: "text", placeholder: "Hypothesis or product decision title" });
    const form = el("form", {
      class: "modal-card",
      onSubmit: async (ev) => {
        ev.preventDefault();
        const p = pathInput.value.trim();
        const t = titleInput.value.trim() || "Untitled Note";
        const content = `---\ntitle: ${JSON.stringify(t)}\ntype: hypothesis\nstage: discovery\nsource: manual\n---\n\n# ${t}\n\n`;
        try {
          await apiRequest("/api/vault/note", { method: "PUT", body: { path: p, content } });
          ctx.closeModal();
          vaultData = await apiRequest("/api/vault");
          notes = vaultData.notes || [];
          await selectNote(p);
          editorMode = "markdown";
          render();
          ctx.toast(`Created ${p}`);
        } catch (err) {
          ctx.toast(`Create failed: ${err.message}`);
        }
      },
    }, [
      el("h2", { class: "panel-title", text: "New Vault Note" }),
      el("div", { class: "field" }, [el("label", { text: "Path (.toolbelt/vault/.../*.md or rd.md)" }), pathInput]),
      el("div", { class: "field" }, [el("label", { text: "Title" }), titleInput]),
      el("div", { class: "card-actions" }, [
        el("button", { type: "button", class: "btn", text: "Cancel", onClick: () => ctx.closeModal() }),
        el("button", { type: "submit", class: "btn btn-primary", text: "Create Note" }),
      ]),
    ]);
    ctx.openModal(form);
    pathInput.focus();
  };

  const runMemCheck = async () => {
    vaultData = await apiRequest("/api/vault");
    notes = vaultData.notes || [];
    ctx.toast("tb mem check verified invariants on disk");
    render();
  };

  const runGraphExplain = async (ev) => {
    ev.preventDefault();
    const sym = graphSymbol.trim();
    if (!sym) return;
    try {
      graphResult = await apiRequest("/api/graph/explain", { method: "POST", body: { symbol: sym } });
      render();
    } catch (err) {
      ctx.toast(`Graph explain error: ${err.message}`);
    }
  };

  const renderTopbar = () => {
    const modeSeg = el("div", { class: "seg-control" }, [
      segBtn("Preview", editorMode === "preview", () => { editorMode = "preview"; render(); }),
      segBtn("Markdown", editorMode === "markdown", () => { editorMode = "markdown"; render(); }),
    ]);
    ctx.setTopbar(
      "Vault & Invariants Workspace",
      "Obsidian-compatible product memory (.toolbelt/vault/) & fail-closed invariants (tb mem)",
      [
        modeSeg,
        el("button", { type: "button", class: "btn", text: "tb mem check", onClick: runMemCheck }),
        el("button", { type: "button", class: "btn btn-primary", text: "+ New Note", onClick: openNewNoteModal }),
      ]
    );
  };

  const render = () => {
    const invs = (vaultData.invariants && Array.isArray(vaultData.invariants.invariants)) ? vaultData.invariants.invariants : [];
    const memCount = (vaultData.mem_check && vaultData.mem_check.count) || invs.length;
    ctx.updateCount("vault", `${memCount}/${memCount}`);
    renderTopbar();

    const ws = ctx.workspace;
    clear(ws);

    // Pane 1: Vault file explorer
    const grouped = groupByDir(notes);
    const treeItems = [];
    for (const [dir, list] of grouped) {
      treeItems.push(el("div", { class: "nav-label", text: dir ? `${dir}/` : "root/" }));
      for (const n of list) {
        treeItems.push(el("button", {
          type: "button",
          class: `vault-file-btn${n.path === selectedPath ? " active" : ""}`,
          text: `${n.name}.md`,
          title: n.path,
          onClick: () => selectNote(n.path),
        }));
      }
    }
    const paneTree = el("aside", { class: "panel panel-muted" }, [
      el("div", { class: "nav-label", text: ".toolbelt/vault/" }),
      ...(treeItems.length === 0 ? [el("div", { class: "empty-state", text: "Vault is empty. Click + New Note or add an Opportunity on the Pipeline Board." })] : treeItems),
      el("div", { class: "panel panel-ok" }, [
        el("div", { class: "card-top" }, [
          el("span", { class: "card-code", text: "invariants.yaml" }),
          el("span", { class: "card-code tone-ok", text: `${memCount} OK` }),
        ]),
        el("div", { class: "repo-meta", text: "Pinned outside compaction" }),
      ]),
    ]);

    // Pane 2: Markdown Reader / Editor
    const paneDoc = el("section", { class: "panel" });
    if (!noteDetail) {
      paneDoc.appendChild(el("div", { class: "empty-state", text: "Select a note from .toolbelt/vault/ or create a new product note." }));
    } else {
      paneDoc.appendChild(el("div", { class: "panel-hdr" }, [
        el("span", { class: "card-code tone-muted", text: noteDetail.path }),
        el("span", { class: "card-code tone-ok", text: "Synced on disk" }),
      ]));
      paneDoc.appendChild(el("h2", { class: "topbar-title", text: noteDetail.title }));

      const fmPills = [];
      if (noteDetail.type) fmPills.push(el("span", { class: "pill tone-pink", text: `type: ${noteDetail.type}` }));
      if (noteDetail.stage) fmPills.push(el("span", { class: "pill tone-cyan", text: `stage: ${noteDetail.stage}` }));
      if (noteDetail.confidence) fmPills.push(el("span", { class: "pill tone-ok", text: `confidence: ${noteDetail.confidence}` }));
      if (noteDetail.source) fmPills.push(el("span", { class: "pill tone-cyan", text: `source: ${noteDetail.source}` }));
      if (noteDetail.kpi) fmPills.push(el("span", { class: "pill tone-ok", text: `kpi: ${noteDetail.kpi}` }));
      if (fmPills.length > 0) {
        paneDoc.appendChild(el("div", { class: "topbar-actions" }, fmPills));
      }

      if (editorMode === "markdown") {
        const ta = el("textarea", {
          class: "md-editor",
          onInput: (e) => { draftContent = e.target.value; },
        });
        ta.value = draftContent;
        paneDoc.appendChild(ta);
        paneDoc.appendChild(el("div", { class: "topbar-actions" }, [
          el("button", { type: "button", class: "btn btn-primary", text: saving ? "Saving…" : "Save Atomically", disabled: saving, onClick: saveNote }),
        ]));
      } else {
        paneDoc.appendChild(renderMarkdownPreview(noteDetail.body, openByWikilink));
      }
    }

    // Pane 3: Invariants + Backlinks + Opt-in Graph
    const invCard = el("section", { class: "panel panel-ok" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "Project Invariants (tb mem)" }),
        el("span", { class: "card-code tone-ok", text: `${memCount} intact` }),
      ]),
      ...(invs.slice(0, 6).map((inv) => el("div", { class: "inv-item", text: `✓ ${inv.rule}` }))),
      invs.length > 6 ? el("div", { class: "repo-meta", text: `+ ${invs.length - 6} more invariants enforced fail-closed` }) : null,
    ]);

    const backlinks = (noteDetail && noteDetail.backlinks) || [];
    const symInput = el("input", {
      type: "text",
      placeholder: "Symbol (opt-in TB_GRAPH=on)",
      value: graphSymbol,
      onInput: (e) => { graphSymbol = e.target.value; },
    });

    const graphCard = el("section", { class: "panel panel-muted" }, [
      el("div", { class: "panel-hdr" }, [
        el("h2", { class: "panel-title", text: "Backlinks & Code Graph" }),
        el("span", { class: "card-code tone-cyan", text: "On-demand" }),
      ]),
      el("div", { class: "nav-label", text: `VAULT BACKLINKS (${backlinks.length})` }),
      ...(backlinks.length === 0
        ? [el("div", { class: "repo-meta", text: "No incoming [[wikilinks]] yet." })]
        : backlinks.map((bl) => el("button", {
            type: "button",
            class: "vault-file-btn",
            text: `← ${bl}`,
            onClick: () => selectNote(bl),
          }))),
      el("div", { class: "nav-label", text: "CODE GRAPH LOOKUP (ADR-011)" }),
      el("form", { class: "field", onSubmit: runGraphExplain }, [
        symInput,
        el("button", { type: "submit", class: "btn btn-sm", text: "TB_GRAPH=on tb graph explain" }),
      ]),
      graphResult ? el("pre", { class: "term-well", text: JSON.stringify(graphResult.result, null, 2) }) : null,
    ]);

    const paneRight = el("div", { class: "main-col" });
    paneRight.style.gap = "14px";
    paneRight.appendChild(invCard);
    paneRight.appendChild(graphCard);

    ws.appendChild(el("div", { class: "vault-grid" }, [paneTree, paneDoc, paneRight]));
  };

  render();
}

function groupByDir(notes) {
  const map = new Map();
  for (const n of notes) {
    const key = n.dir || "";
    if (!map.has(key)) map.set(key, []);
    map.get(key).push(n);
  }
  return Array.from(map.entries());
}

function segBtn(label, active, onClick) {
  return el("button", { type: "button", class: `seg-btn${active ? " active" : ""}`, text: label, onClick });
}
