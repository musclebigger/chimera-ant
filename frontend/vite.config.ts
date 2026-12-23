import path from "node:path"

import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"

// The backend (backend/host) serves the API on 127.0.0.1:8787; in development
// the dev server forwards /api to it, so the app always calls same-origin /api.
// It forwards the browser's Host as it came: the backend takes a correction
// only from its own origin, and to it the app's origin is the one the browser
// opened.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: { "@": path.resolve(__dirname, "src") },
  },
  server: {
    proxy: { "/api": { target: "http://127.0.0.1:8787", changeOrigin: false } },
  },
  test: {
    include: ["src/**/*.test.ts"],
  },
})
