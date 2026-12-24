import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// The Go server listens on 127.0.0.1:7340 by default (make run PORT=...).
const api = process.env.API_URL ?? 'http://127.0.0.1:7340'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  server: {
    port: 5173,
    strictPort: true,
    // changeOrigin rewrites Host to the Go server's address, so its host check passes.
    proxy: {
      '/api': { target: api, changeOrigin: true },
      // Sign-in links (runfoundry open -url http://127.0.0.1:5173) set the session cookie.
      '/auth': { target: api, changeOrigin: true },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
})
