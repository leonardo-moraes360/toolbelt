import { llmsFullTxt } from "../lib/llms";
import { siteOrigin } from "../lib/seo";

export function GET({ site }: { site?: URL }) {
  return new Response(llmsFullTxt(siteOrigin(site), "en"), {
    headers: { "content-type": "text/plain; charset=utf-8" },
  });
}
