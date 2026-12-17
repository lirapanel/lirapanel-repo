// SPDX-License-Identifier: AGPL-3.0-only
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: { port: 5173, proxy: { "/api": "http://localhost:8080", "/health": "http://localhost:8080" } },
  preview: { port: 4173, proxy: { "/api": "http://localhost:8080", "/health": "http://localhost:8080" } },
});
