import { ENTRIES, type Lang } from "../docs.config";
import { absoluteUrl, siteOrigin } from "../lib/seo";

const LANGS: Lang[] = ["en", "pt-BR"];

export function GET({ site }: { site?: URL }) {
  const origin = siteOrigin(site);
  const groups: Record<Lang, string>[] = [
    { en: "index.html", "pt-BR": "pt-BR/index.html" },
    ...ENTRIES.filter((e) => e.index).map((e) => e.out),
  ];
  const urls = groups.flatMap((g) =>
    LANGS.map((lang) => {
      const links = [...LANGS.map((l) => [l, g[l]]), ["x-default", g.en]]
        .map(([l, p]) => `<xhtml:link rel="alternate" hreflang="${l}" href="${absoluteUrl(origin, p)}"/>`)
        .join("");
      return `  <url><loc>${absoluteUrl(origin, g[lang])}</loc>${links}</url>`;
    }),
  );
  const body = `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">\n${urls.join("\n")}\n</urlset>\n`;
  return new Response(body, { headers: { "content-type": "application/xml" } });
}
