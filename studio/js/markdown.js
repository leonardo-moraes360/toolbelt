import { el } from "./dom.js";

const WIKILINK_RE = /\[\[([^\]|#]+)(?:#[^\]|]+)?(?:\|([^\]]+))?\]\]/g;

// Renders clean, safe Markdown preview nodes with clickable [[wikilinks]].
export function renderMarkdownPreview(body, onWikilinkClick) {
  const container = el("div", { class: "md-preview" });
  const lines = String(body || "").split(/\r?\n/);
  let ul = null;

  const flushList = () => {
    if (ul) {
      container.appendChild(ul);
      ul = null;
    }
  };

  for (const rawLine of lines) {
    const line = rawLine.trimEnd();
    const trim = line.trim();
    if (!trim) {
      flushList();
      continue;
    }
    if (trim.startsWith("### ")) {
      flushList();
      container.appendChild(el("h3", { text: trim.slice(4) }));
      continue;
    }
    if (trim.startsWith("## ")) {
      flushList();
      container.appendChild(el("h2", { text: trim.slice(3) }));
      continue;
    }
    if (trim.startsWith("# ")) {
      flushList();
      container.appendChild(el("h1", { text: trim.slice(2) }));
      continue;
    }
    if (trim.startsWith("- ") || trim.startsWith("* ")) {
      if (!ul) ul = el("ul");
      const li = el("li");
      appendInlineWithWikilinks(li, trim.slice(2), onWikilinkClick);
      ul.appendChild(li);
      continue;
    }
    flushList();
    const p = el("p");
    appendInlineWithWikilinks(p, trim, onWikilinkClick);
    container.appendChild(p);
  }
  flushList();
  return container;
}

function appendInlineWithWikilinks(parent, text, onWikilinkClick) {
  let lastIndex = 0;
  WIKILINK_RE.lastIndex = 0;
  let match;
  while ((match = WIKILINK_RE.exec(text)) !== null) {
    if (match.index > lastIndex) {
      parent.appendChild(document.createTextNode(text.slice(lastIndex, match.index)));
    }
    const target = match[1].trim();
    const label = match[2] ? match[2].trim() : `[[${target}]]`;
    const btn = el("button", {
      type: "button",
      class: "wikilink-chip",
      text: label,
      onClick: () => onWikilinkClick && onWikilinkClick(target),
    });
    parent.appendChild(btn);
    lastIndex = match.index + match[0].length;
  }
  if (lastIndex < text.length) {
    parent.appendChild(document.createTextNode(text.slice(lastIndex)));
  }
}
