import { initCopyButtons, initThemeToggle } from "./common";

const root = document.body.dataset.root ?? "./";

initThemeToggle();
initCopyButtons("figure.code .copy", "figure");

const menu = document.querySelector<HTMLButtonElement>(".menu-btn");
const sidebar = document.getElementById("sidebar");
menu?.addEventListener("click", () => {
  const open = sidebar?.classList.toggle("open") ?? false;
  menu.setAttribute("aria-expanded", String(open));
});

const tocLinks = [...document.querySelectorAll<HTMLAnchorElement>(".toc ul a")];
if (tocLinks.length && "IntersectionObserver" in window) {
  const byId = new Map(tocLinks.map((a) => [a.hash.slice(1), a]));
  const observer = new IntersectionObserver(
    (entries) => {
      for (const e of entries) {
        if (!e.isIntersecting) continue;
        tocLinks.forEach((a) => a.removeAttribute("aria-current"));
        byId.get(e.target.id)?.setAttribute("aria-current", "true");
      }
    },
    { rootMargin: "-76px 0px -70% 0px" },
  );
  byId.forEach((_, id) => {
    const el = document.getElementById(id);
    if (el) observer.observe(el);
  });
}

function stripTags(input: string): string {
  let out = "";
  let inTag = false;
  for (let i = 0; i < input.length; i++) {
    const ch = input[i];
    if (ch === "<") {
      inTag = true;
    } else if (ch === ">") {
      inTag = false;
    } else if (!inTag) {
      out += ch;
    }
  }
  return out;
}

function appendExcerpt(container: HTMLElement, excerpt: string): void {
  const open = "<mark>";
  const close = "</mark>";
  let pos = 0;
  while (pos < excerpt.length) {
    const start = excerpt.indexOf(open, pos);
    if (start === -1) {
      const rest = stripTags(excerpt.slice(pos));
      if (rest) container.append(document.createTextNode(rest));
      break;
    }
    if (start > pos) {
      const before = stripTags(excerpt.slice(pos, start));
      if (before) container.append(document.createTextNode(before));
    }
    const end = excerpt.indexOf(close, start + open.length);
    if (end === -1) {
      const rest = stripTags(excerpt.slice(start + open.length));
      if (rest) container.append(document.createTextNode(rest));
      break;
    }
    const mark = document.createElement("mark");
    mark.textContent = stripTags(excerpt.slice(start + open.length, end));
    container.append(mark);
    pos = end + close.length;
  }
}

type PagefindResult = { data: () => Promise<{ url: string; excerpt: string; meta: { title?: string } }> };
type Pagefind = { search: (q: string) => Promise<{ results: PagefindResult[] }>; options?: (o: object) => Promise<void> };

const input = document.getElementById("search") as HTMLInputElement | null;
const list = document.getElementById("search-results") as HTMLUListElement | null;
let pagefind: Promise<Pagefind | null> | null = null;
let active = -1;

const load = () =>
  (pagefind ??= import(/* @vite-ignore */ new URL(`${root}pagefind/pagefind.js`, location.href).href)
    .then(async (m: Pagefind) => {
      await m.options?.({ baseUrl: new URL(root, location.href).pathname });
      return m;
    })
    .catch(() => null));

const close = () => {
  if (!list || !input) return;
  list.hidden = true;
  input.setAttribute("aria-expanded", "false");
  active = -1;
};

const select = (i: number) => {
  const items = [...(list?.querySelectorAll("a") ?? [])];
  if (!items.length) return;
  active = (i + items.length) % items.length;
  items.forEach((a, j) => a.setAttribute("aria-selected", String(j === active)));
  items[active].scrollIntoView({ block: "nearest" });
};

let seq = 0;
input?.addEventListener("input", async () => {
  const q = input.value.trim();
  const mine = ++seq;
  if (!q) return close();
  const pf = await load();
  if (!pf || mine !== seq || !list) return;
  const { results } = await pf.search(q);
  const data = await Promise.all(results.slice(0, 8).map((r) => r.data()));
  if (mine !== seq) return;
  list.replaceChildren();
  if (!data.length) {
    const li = document.createElement("li");
    li.className = "empty";
    li.textContent = `${document.body.dataset.noResults} "${q}"`;
    list.append(li);
  }
  for (const d of data) {
    const li = document.createElement("li");
    const a = document.createElement("a");
    a.href = d.url;
    a.setAttribute("role", "option");
    const t = document.createElement("strong");
    t.textContent = d.meta.title ?? d.url;
    const ex = document.createElement("span");
    appendExcerpt(ex, d.excerpt);
    a.append(t, ex);
    li.append(a);
    list.append(li);
  }
  list.hidden = false;
  input.setAttribute("aria-expanded", "true");
  active = -1;
});

input?.addEventListener("focus", () => void load());
input?.addEventListener("keydown", (e) => {
  if (e.key === "ArrowDown") (e.preventDefault(), select(active + 1));
  else if (e.key === "ArrowUp") (e.preventDefault(), select(active - 1));
  else if (e.key === "Enter" && active >= 0) list?.querySelectorAll("a")[active]?.click();
  else if (e.key === "Escape") (close(), input.blur());
});
document.addEventListener("click", (e) => {
  if (!(e.target as Element).closest(".search")) close();
});
document.addEventListener("keydown", (e) => {
  const isTyping = document.activeElement?.tagName === "INPUT" || document.activeElement?.tagName === "TEXTAREA";
  if ((e.key === "/" && !isTyping) || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k")) {
    e.preventDefault();
    input?.focus();
  }
});
