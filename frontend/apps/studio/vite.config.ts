import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
	base: "/studio/",
	plugins: [react(), tailwindcss()],
	build: {
		rollupOptions: {
			output: {
				manualChunks(id) {
					const normalized = id.replaceAll("\\", "/");
					if (!normalized.includes("/node_modules/")) {
						return undefined;
					}
					if (normalized.includes("/node_modules/pixi-live2d-display-lipsyncpatch/")) {
						return "vendor-live2d";
					}
					if (
						normalized.includes("/node_modules/pixi.js/") ||
						normalized.includes("/node_modules/@pixi/")
					) {
						return "vendor-pixi";
					}
					if (
						normalized.includes("/node_modules/react/") ||
						normalized.includes("/node_modules/react-dom/") ||
						normalized.includes("/node_modules/scheduler/")
					) {
						return "vendor-react";
					}
					return undefined;
				},
			},
		},
	},
	server: {
		host: "127.0.0.1",
		port: 5174,
		proxy: {
			"/api": "http://127.0.0.1:18080",
			"/minigames": "http://127.0.0.1:18080",
			"/ws": {
				target: "ws://127.0.0.1:18080",
				ws: true,
			},
		},
	},
});
