import { createHash } from "node:crypto";
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import { fileURLToPath, URL } from "node:url";

/**
 * Names the build in index.html, after the files it loads: their names change
 * with their content. web/Dockerfile copies the id into nginx.conf, see
 * src/lib/webBuild.ts.
 */
function buildId(): Plugin {
  return {
    name: "kanbanos-build-id",
    apply: "build",
    transformIndexHtml: {
      order: "post",
      handler: (html) => [
        {
          tag: "meta",
          attrs: { name: "kanbanos-build", content: createHash("sha256").update(html).digest("hex").slice(0, 12) },
          injectTo: "head",
        },
      ],
    },
  };
}

export default defineConfig({
  plugins: [react(), buildId()],
  // The bundle budget script reads the manifest to map source routes to their
  // hashed output chunks instead of guessing from filenames.
  build: {
    manifest: true,
    // The browsers the app has supported so far; Vite 7 and 8 raised their
    // default to browsers of 2023.
    target: ["es2020", "edge88", "firefox78", "chrome87", "safari14"],
  },
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    port: 5173,
    proxy: {
      "/api": {
        target: "http://localhost:8080",
        changeOrigin: true,
        ws: true,
      },
    },
  },
});
