import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    host: "127.0.0.1",
    proxy: {
      "/api": "http://127.0.0.1:18098",
      "/health": "http://127.0.0.1:18098",
      // Jellyfin clients, posters and HLS use root-level protocol routes.
      "^/(?:System|Users|Items|UserItems|Search|Genres|Studios|Persons|Playlists|Sessions|Videos|Shows|DisplayPreferences|Branding|QuickConnect|Startup|Auth|Localization|Environment|emby)(?:/|$)": "http://127.0.0.1:18098",
    },
  },
  build: {
    sourcemap: false,
  },
});
