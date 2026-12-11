import { defineConfig } from 'vite'

const localService = 'http://127.0.0.1:18888'

export default defineConfig({
  oxc: { jsx: { runtime: 'automatic' } },
  build: { outDir: 'ui-dist' },
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/v1': localService,
      '/healthz': localService,
    },
  },
})
