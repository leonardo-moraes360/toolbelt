import { ENTRIES, type DocEntry, type Lang } from "../../docs.config";
import { entryMarkdown } from "../../lib/llms";
import { siteOrigin } from "../../lib/seo";

export function getStaticPaths() {
  return ENTRIES.flatMap((entry) =>
    (["en", "pt-BR"] as Lang[]).map((lang) => ({
      params: { path: entry.out[lang].replace(/^docs\//, "").replace(/\.html$/, "") },
      props: { entry, lang },
    })),
  );
}

export function GET({ site, props }: { site?: URL; props: { entry: DocEntry; lang: Lang } }) {
  return new Response(entryMarkdown(siteOrigin(site), props.entry, props.lang), {
    headers: { "content-type": "text/markdown; charset=utf-8" },
  });
}
