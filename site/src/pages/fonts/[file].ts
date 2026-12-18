import { readFileSync } from "node:fs";
import { FACES } from "../../lib/fonts";

export function getStaticPaths() {
  return FACES.map((face) => ({ params: { file: face.file }, props: { from: face.from } }));
}

export function GET({ props }: { props: { from: string } }) {
  return new Response(readFileSync(props.from), {
    headers: { "content-type": "font/woff2" },
  });
}
