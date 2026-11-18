import { defineConfig } from "vite";
import solidPlugin from "vite-plugin-solid";
import { docsPlugin } from "./vite-plugin-docs.ts";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));

export default defineConfig({
  plugins: [
    docsPlugin({ docsDir: path.resolve(__dirname, "..", "docs") }),
    solidPlugin(),
  ],
  build: {
    outDir: "dist",
    target: "esnext",
  },
  server: {
    port: 3000,
  },
});
