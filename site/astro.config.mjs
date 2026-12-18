import { defineConfig } from "astro/config";

export default defineConfig({
  site: process.env.TOOLBELT_SITE_URL ?? "https://leonardo-moraes360.github.io/toolbelt",
  output: "static",
  outDir: "dist",
  trailingSlash: "ignore",
  build: {
    format: "preserve",
    inlineStylesheets: "always",
  },
  devToolbar: { enabled: false },
  vite: {
    server: {
      fs: {
        allow: [".."],
      },
    },
  },
});
