import { siteOrigin } from "../lib/seo";

const AGENTS = [
  "*",
  "GPTBot",
  "OAI-SearchBot",
  "ChatGPT-User",
  "ClaudeBot",
  "Claude-SearchBot",
  "Claude-User",
  "PerplexityBot",
  "Perplexity-User",
  "Google-Extended",
  "Applebot-Extended",
  "CCBot",
  "Amazonbot",
  "meta-externalagent",
  "DuckAssistBot",
  "MistralAI-User",
];

export function GET({ site }: { site?: URL }) {
  const origin = siteOrigin(site);
  const basePath = new URL(origin).pathname.replace(/\/$/, "");
  const rules = AGENTS.map((a) => `User-agent: ${a}\nAllow: /\nDisallow: ${basePath}/pagefind/`).join("\n\n");
  return new Response(`${rules}\n\nSitemap: ${origin}/sitemap.xml\n`, {
    headers: { "content-type": "text/plain; charset=utf-8" },
  });
}
