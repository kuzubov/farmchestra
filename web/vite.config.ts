import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

// The build is embedded into the Go server (internal/web/dist/app).
// During development run the server on :8080 and `npm run dev`; API calls are proxied.
export default defineConfig({
  plugins: [svelte()],
  build: {
    outDir: '../internal/web/dist/app',
    emptyOutDir: true,
  },
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
      '/monitor': 'http://localhost:8080',
      '/ws': { target: 'ws://localhost:8080', ws: true },
    },
  },
});
