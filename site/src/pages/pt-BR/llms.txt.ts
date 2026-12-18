import { llmsTxt } from "../../lib/llms";
import { siteOrigin } from "../../lib/seo";

export function GET({ site }: { site?: URL }) {
  return new Response(llmsTxt(siteOrigin(site), "pt-BR"), {
    headers: { "content-type": "text/plain; charset=utf-8" },
  });
}
