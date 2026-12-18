import { existsSync, readFileSync, statSync } from "node:fs";
import { join, posix } from "node:path";
import { Marked, type Token, type Tokens } from "marked";
import { createHighlighter } from "shiki";
import { ENTRIES } from "../docs.config";
import { REPO, href, rel } from "./paths";
import { ROOT } from "./root";

export { ROOT };

export interface Heading {
  depth: number;
  id: string;
  text: string;
}

const pageOf = new Map<string, string>(
  ENTRIES.flatMap((e) => [
    [e.src.en, e.out.en] as [string, string],
    [e.src["pt-BR"], e.out["pt-BR"]] as [string, string],
  ]).filter(([s]) => s),
);

const LANGS = [
  "bash",
  "sh",
  "shell",
  "json",
  "yaml",
  "ts",
  "tsx",
  "js",
  "javascript",
  "typescript",
  "go",
  "rust",
  "python",
  "toml",
  "html",
  "css",
  "text",
  "dockerfile",
  "diff",
  "sql",
  "markdown",
  "mermaid",
];
const highlighter = await createHighlighter({ themes: ["github-dark-default"], langs: LANGS });

const assets = new Set<string>();
export const assetFiles = () => [...assets];

const slug = (s: string) =>
  s
    .toLowerCase()
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "")
    .replace(/[^\w\s-]/g, "")
    .trim()
    .replace(/ /g, "-");

const foldAnchor = (hash: string) => {
  let h: string;
  try {
    h = decodeURIComponent(hash);
  } catch {
    h = hash;
  }
  return h.normalize("NFD").replace(/[\u0300-\u036f]/g, "");
};

const escapeHtml = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

type Target = { page: string; anchor: string } | { url: string } | { asset: string } | null;

function resolveHref(link: string, src: string): Target {
  if (!link || /^(?:[a-z]+:|#|\/\/)/i.test(link)) return null;
  const [path, hash = ""] = link.split("#");
  const target = posix.normalize(posix.join(posix.dirname(src), path));
  const anchor = hash ? `#${hash}` : "";
  const out = pageOf.get(target);
  if (out) return { page: out, anchor: hash ? `#${foldAnchor(hash)}` : "" };
  if (target.startsWith("..")) return null;
  const abs = join(ROOT, target);
  const isDir = existsSync(abs) && statSync(abs).isDirectory();
  return { url: `${REPO}/${isDir ? "tree" : "blob"}/main/${target}${anchor}` };
}

function resolveImage(link: string, src: string): Target {
  if (!link || /^(?:[a-z]+:|\/\/)/i.test(link)) return null;
  const target = posix.normalize(posix.join(posix.dirname(src), link));
  if (target.startsWith("..")) return null;
  if (!existsSync(join(ROOT, target))) return { url: `${REPO}/raw/main/${target}` };
  assets.add(target);
  return { asset: `repo-assets/${target}` };
}

function rewriteHref(link: string, src: string, page: string): string {
  if (link.startsWith("#")) return `#${foldAnchor(link.slice(1))}`;
  const t = resolveHref(link, src);
  if (!t) return link;
  return "page" in t ? href(page, t.page) + t.anchor : "url" in t ? t.url : link;
}

function rewriteImage(link: string, src: string, page: string): string {
  const t = resolveImage(link, src);
  if (!t) return link;
  return "asset" in t ? rel(page, t.asset) : "url" in t ? t.url : link;
}

export const markdownPage = (page: string) => page.replace(/\.html$/, ".md");

function absolute(t: Target, link: string, site: string): string {
  if (!t) return link;
  if ("page" in t) return `${site}/${markdownPage(t.page)}${t.anchor}`;
  if ("asset" in t) return `${site}/${t.asset}`;
  return t.url;
}

function readSource(src: string): string {
  return readFileSync(join(ROOT, src), "utf8")
    .replace(/^.*(?:English|Português)\s*\|.*\n+/m, "")
    .replace(/^\[.*Português\]\(.*\)\s*\n+/m, "");
}

const HTML_ATTR = /\b(src|href)="([^"]+)"/g;
const plain = new Marked({ gfm: true });

export function docMarkdown(src: string, site: string): string {
  const md = readSource(src);
  const links = new Map<string, string>();
  plain.walkTokens(plain.lexer(md), (t) => {
    if (t.type === "link" || t.type === "image") {
      const link = (t as Tokens.Link).href;
      links.set(`${t.type === "image" ? "!" : ""}${link}`, absolute(t.type === "image" ? resolveImage(link, src) : resolveHref(link, src), link, site));
    }
  });
  const parts = md.split(/(^```[\s\S]*?^```)/m);
  return (
    parts
      .map((part, i) => {
        if (i % 2) return part;
        let out = part;
        for (const [key, to] of links) {
          const from = key.startsWith("!") ? key.slice(1) : key;
          if (from === to) continue;
          for (const end of [")", " "]) out = out.split(`](${from}${end}`).join(`](${to}${end}`);
        }
        return out.replace(HTML_ATTR, (_, attr: string, v: string) => `${attr}="${absolute(attr === "src" ? resolveImage(v, src) : resolveHref(v, src), v, site)}"`);
      })
      .join("")
      .trim() + "\n"
  );
}

const decode = (s: string) =>
  s.replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");

export function trimTrailing(s: string, chars: string): string {
  let end = s.length;
  while (end > 0 && chars.includes(s[end - 1])) end--;
  return s.slice(0, end);
}

export function summarize(text: string, max = 155): string {
  const t = text.replace(/\s+/g, " ").trim();
  if (t.length <= max) return t;
  const cut = t.slice(0, max - 1);
  const sentence = cut.lastIndexOf(". ");
  if (sentence > max * 0.5) return cut.slice(0, sentence + 1);
  return trimTrailing(cut.slice(0, cut.lastIndexOf(" ")), ",;:. ") + "…";
}

function plainText(tokens: Token[] = []): string {
  return tokens
    .map((t) => {
      if (t.type === "html") return "";
      if ("tokens" in t && t.tokens) return plainText(t.tokens);
      return "text" in t ? String(t.text) : "";
    })
    .join("");
}

function describe(md: string): string {
  for (const t of plain.lexer(md)) {
    if (t.type !== "paragraph") continue;
    const raw = decode(plainText((t as Tokens.Paragraph).tokens)).trim();
    if (raw.length >= 40) return summarize(raw);
  }
  return "";
}

export interface RenderedDoc {
  html: string;
  title: string;
  description: string;
  headings: Heading[];
}

export const docDescription = (src: string) => describe(readSource(src));

export function renderDoc(src: string, page: string, lang: "en" | "pt-BR"): RenderedDoc {
  const md = readSource(src);
  const headings: Heading[] = [];
  const used = new Map<string, number>();
  let title = "";
  const marked = new Marked({ gfm: true });
  marked.use({
    walkTokens(t) {
      if (t.type === "link") (t as Tokens.Link).href = rewriteHref((t as Tokens.Link).href, src, page);
      if (t.type === "image") (t as Tokens.Image).href = rewriteImage((t as Tokens.Image).href, src, page);
      if (t.type === "html") {
        const h = t as Tokens.HTML;
        h.text = h.text.replace(/\b(src|href)="([^"]+)"/g, (_, attr: string, v: string) =>
          `${attr}="${escapeHtml(attr === "src" ? rewriteImage(v, src, page) : rewriteHref(v, src, page))}"`,
        );
        h.raw = h.text;
      }
    },
    renderer: {
      heading({ tokens, depth }) {
        const html = this.parser.parseInline(tokens);
        const text = this.parser.parseInline(tokens, this.parser.textRenderer);
        let id = slug(text) || "section";
        const n = used.get(id) ?? 0;
        used.set(id, n + 1);
        if (n) id = `${id}-${n}`;
        if (depth === 1 && !title) {
          title = text;
          return `<h1 id="${id}">${html}</h1>\n`;
        }
        if (depth <= 3) headings.push({ depth, id, text });
        const label = lang === "pt-BR" ? `Link para a seção "${text}"` : `Link to the "${text}" section`;
        return `<h${depth} id="${id}"><a class="anchor" href="#${id}" aria-label="${escapeHtml(label)}">#</a>${html}</h${depth}>\n`;
      },
      code({ text, lang: codeLang }) {
        const l = (codeLang ?? "").split(/\s/)[0].toLowerCase();
        const known = LANGS.includes(l) ? l : "text";
        const body = highlighter.codeToHtml(text, {
          lang: known,
          theme: "github-dark-default",
        });
        const copy = lang === "pt-BR" ? "Copiar" : "Copy";
        const copied = lang === "pt-BR" ? "Copiado" : "Copied";
        return `<figure class="code"><figcaption data-pagefind-ignore><span>${escapeHtml(l || "text")}</span><button type="button" class="copy" data-copied="${copied}">${copy}</button></figcaption>${body}</figure>\n`;
      },
    },
  });
  const html = (marked.parse(md, { async: false }) as string).replace(/<table>/g, '<div class="table"><table>').replace(/<\/table>/g, "</table></div>");
  return { html, title, description: describe(md), headings };
}
