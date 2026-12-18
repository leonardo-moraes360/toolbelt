import { createRequire } from "node:module";
import { dirname, join } from "node:path";

const require = createRequire(import.meta.url);
const dir = (pkg: string) => join(dirname(require.resolve(`${pkg}/package.json`)), "files");

const LATIN =
  "U+0000-00FF,U+0131,U+0152-0153,U+02BB-02BC,U+02C6,U+02DA,U+02DC,U+0304,U+0308,U+0329,U+2000-206F,U+20AC,U+2122,U+2191,U+2193,U+2212,U+2215,U+FEFF,U+FFFD";
const LATIN_EXT =
  "U+0100-02BA,U+02BD-02C5,U+02C7-02CC,U+02CE-02D7,U+02DD-02FF,U+0304,U+0308,U+0329,U+1D00-1DBF,U+1E00-1E9F,U+1EF2-1EFF,U+2020,U+20A0-20AB,U+20AD-20C0,U+2113,U+2C60-2C7F,U+A720-A7FF";

interface Face {
  file: string;
  from: string;
  family: string;
  weight: string;
  range: string;
}

const inter = dir("@fontsource-variable/inter");
const mono = dir("@fontsource/jetbrains-mono");

export const FACES: Face[] = [
  { file: "inter-latin.woff2", from: join(inter, "inter-latin-wght-normal.woff2"), family: "Inter", weight: "100 900", range: LATIN },
  { file: "inter-latin-ext.woff2", from: join(inter, "inter-latin-ext-wght-normal.woff2"), family: "Inter", weight: "100 900", range: LATIN_EXT },
  ...(["400", "500", "600", "700"] as const).flatMap((w) => [
    { file: `jetbrains-mono-latin-${w}.woff2`, from: join(mono, `jetbrains-mono-latin-${w}-normal.woff2`), family: "JetBrains Mono", weight: w, range: LATIN },
    { file: `jetbrains-mono-latin-ext-${w}.woff2`, from: join(mono, `jetbrains-mono-latin-ext-${w}-normal.woff2`), family: "JetBrains Mono", weight: w, range: LATIN_EXT },
  ]),
];

export const PRELOAD = "inter-latin.woff2";

export const fontFaces = (url: (file: string) => string) =>
  FACES.map(
    (f) =>
      `@font-face{font-family:"${f.family}";font-style:normal;font-display:swap;font-weight:${f.weight};src:url("${url(f.file)}") format("woff2");unicode-range:${f.range}}`,
  ).join("");
