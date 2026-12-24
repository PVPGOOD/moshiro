import { fileURLToPath } from 'node:url'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

const rootDir = fileURLToPath(new URL('.', import.meta.url))
const sharedDir = fileURLToPath(new URL('../shared', import.meta.url))

export default defineConfig({
  appType: 'mpa',
  plugins: [react()],
  resolve: {
    alias: {
      '@shared': sharedDir,
    },
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    fs: { allow: [rootDir, sharedDir] },
    proxy: {
      '/api/v1/display/': 'http://127.0.0.1:8080',
      '/api/v1/auth/': 'http://127.0.0.1:8080',
    },
  },
})
