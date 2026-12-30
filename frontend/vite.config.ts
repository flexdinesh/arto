import { defineConfig } from "vite"
import react from "@vitejs/plugin-react"
import { tanstackRouter } from "@tanstack/router-plugin/vite"
import tailwindcss from "@tailwindcss/vite"
import svgr from "vite-plugin-svgr"

export default defineConfig({
  base: "/static/spa/",
  resolve: { tsconfigPaths: true, dedupe: ["react", "react-dom"] },
  plugins: [
    tanstackRouter({ target: "react", autoCodeSplitting: true }),
    react(),
    tailwindcss(),
    svgr(),
  ],
  build: {
    outDir: "../internal/ui/static/spa",
    emptyOutDir: true,
    manifest: "manifest.json",
    // The licenses of every bundled package: served with the app, and part of
    // THIRD-PARTY-NOTICES.txt (internal/releaseartifact/notices.go).
    license: { fileName: "licenses.md" },
    rolldownOptions: {
      input: "src/main.tsx",
      // go:embed skips names starting with "_", such as pathless layout routes.
      output: { chunkFileNames: (chunk) => `assets/${chunk.name.replace(/^_+/, "")}-[hash].js` },
    },
  },
})
