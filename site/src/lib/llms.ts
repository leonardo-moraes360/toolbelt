import { ENTRIES, GROUPS, HOME, type DocEntry, type Lang } from "../docs.config";
import { docDescription, docMarkdown, markdownPage } from "./markdown";
import { RELEASES_URL, REPO } from "./paths";
import { UI } from "./ui";

const fullFile = (lang: Lang) => (lang === "en" ? "llms-full.txt" : "pt-BR/llms-full.txt");

const describeEntry = (e: DocEntry, lang: Lang) => (e === HOME ? UI[lang].homeLead : docDescription(e.src[lang]));

const item = (origin: string, e: DocEntry, lang: Lang) => {
  const d = describeEntry(e, lang);
  return `- [${e.title[lang]}](${origin}/${markdownPage(e.out[lang])})${d ? `: ${d}` : ""}`;
};

export function llmsTxt(origin: string, lang: Lang): string {
  const ui = UI[lang];
  const t = ui.llms;
  const sections = GROUPS.map((g) => {
    const items = g.items.filter((e) => e.index);
    return items.length ? `## ${g.title[lang]}\n\n${items.map((e) => item(origin, e, lang)).join("\n")}` : "";
  }).filter(Boolean);
  const hidden = ENTRIES.filter((e) => !e.index);
  return [
    `# toolbelt (tb)`,
    `> ${ui.description}`,
    ...t.intro,
    `- ${t.full}: ${origin}/${fullFile(lang)}\n- Releases: ${RELEASES_URL}\n- ${t.other[0]}: ${origin}/${t.other[1]}\n- GitHub: ${REPO}`,
    ...sections,
    hidden.length ? `## ${t.optional}\n\n${hidden.map((e) => item(origin, e, lang)).join("\n")}` : "",
  ]
    .filter(Boolean)
    .join("\n\n")
    .concat("\n");
}

export function docsHomeMarkdown(origin: string, lang: Lang): string {
  const ui = UI[lang];
  return [
    `# ${ui.homeTitle}`,
    ui.homeLead,
    ...GROUPS.map((g) => `## ${g.title[lang]}\n\n${g.items.filter((e) => e !== HOME).map((e) => item(origin, e, lang)).join("\n")}`),
  ]
    .join("\n\n")
    .concat("\n");
}

export const entryMarkdown = (origin: string, e: DocEntry, lang: Lang) =>
  e === HOME ? docsHomeMarkdown(origin, lang) : docMarkdown(e.src[lang], origin);

export function llmsFullTxt(origin: string, lang: Lang): string {
  return ENTRIES.filter((e) => e.index && e !== HOME)
    .map((e) => `<!-- ${origin}/${markdownPage(e.out[lang])} -->\n\n${docMarkdown(e.src[lang], origin)}`)
    .join("\n---\n\n");
}
