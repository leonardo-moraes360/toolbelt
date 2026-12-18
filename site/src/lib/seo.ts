import { trimTrailing } from "./markdown";
import { RELEASES_URL, REPO, VERSION, pretty } from "./paths";

export const SITE_NAME = "toolbelt";
export const DEFAULT_SITE = "https://leonardo-moraes360.github.io/toolbelt";

export const siteOrigin = (site?: URL) => (site?.href ?? `${DEFAULT_SITE}/`).replace(/\/$/, "");
export const absoluteUrl = (origin: string, page: string) => {
  const p = pretty(page);
  return p ? `${origin}/${p}` : `${origin}/`;
};

export type JsonLd = Record<string, unknown>;

export function website(origin: string, lang: string): JsonLd {
  return {
    "@type": "WebSite",
    "@id": `${origin}/#website`,
    name: SITE_NAME,
    url: `${origin}/`,
    inLanguage: lang,
    publisher: { "@id": `${origin}/#organization` },
  };
}

export function organization(origin: string): JsonLd {
  return {
    "@type": "Organization",
    "@id": `${origin}/#organization`,
    name: SITE_NAME,
    url: `${origin}/`,
    logo: `${origin}/assets/logo-512.png`,
    sameAs: [REPO],
  };
}

export function softwareApplication(origin: string, url: string, lang: string, description: string): JsonLd {
  return {
    "@type": "SoftwareApplication",
    "@id": `${origin}/#software`,
    name: "toolbelt (tb)",
    url,
    description,
    inLanguage: lang,
    applicationCategory: "DeveloperApplication",
    operatingSystem: "Linux, macOS, Windows",
    isAccessibleForFree: true,
    license: `${REPO}/blob/main/LICENSE`,
    offers: { "@type": "Offer", price: "0", priceCurrency: "USD" },
    softwareVersion: VERSION.replace(/^v/, ""),
    downloadUrl: RELEASES_URL,
    softwareHelp: `${origin}/${lang === "pt-BR" ? "docs/pt-BR/" : "docs/"}`,
    image: `${origin}/og/cover.png`,
    publisher: { "@id": `${origin}/#organization` },
  };
}

export function techArticle(origin: string, url: string, lang: string, headline: string, description: string, markdown?: string): JsonLd {
  return {
    "@type": "TechArticle",
    "@id": `${url}#article`,
    headline,
    description,
    url,
    inLanguage: lang,
    isPartOf: { "@id": `${origin}/#website` },
    about: { "@id": `${origin}/#software` },
    ...(markdown ? { encoding: { "@type": "MediaObject", encodingFormat: "text/markdown", contentUrl: markdown } } : {}),
  };
}

export function breadcrumbs(items: [string, string][]): JsonLd {
  return {
    "@type": "BreadcrumbList",
    itemListElement: items.map(([name, item], i) => ({ "@type": "ListItem", position: i + 1, name, item })),
  };
}

export const graph = (nodes: JsonLd[]) => JSON.stringify({ "@context": "https://schema.org", "@graph": nodes }).replace(/</g, "\\u003c");

export function seoTitle(title: string, suffix: string, max = 60): string {
  const full = `${title} · ${suffix}`;
  if (full.length <= max) return full;
  const short = `${title} · ${SITE_NAME}`;
  if (short.length <= max) return short;
  const room = max - ` · ${SITE_NAME}`.length - 1;
  const cut = title.slice(0, room);
  return `${trimTrailing(cut.slice(0, cut.lastIndexOf(" ")), ",;:. -")}… · ${SITE_NAME}`;
}
