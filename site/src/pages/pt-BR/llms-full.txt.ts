import { llmsFullTxt } from "../../lib/llms";
import { siteOrigin } from "../../lib/seo";

export function GET({ site }: { site?: URL }) {
  return new Response(llmsFullTxt(siteOrigin(site), "pt-BR"), {
    headers: { "content-type": "text/plain; charset=utf-8" },
  });
}
