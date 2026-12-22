import { fileURLToPath } from "node:url";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
	plugins: [react(), tailwindcss()],
	resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
	// Croft's pages may load only files from Croft, so nothing can be written into the page itself.
	build: { assetsInlineLimit: 0 },
	server: { proxy: { "/api": "http://localhost:4747" } },
});
