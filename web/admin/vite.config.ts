import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [react()],
  server: {
    host: '127.0.0.1',
    port: 5174,
    strictPort: true,
    proxy: {
      '/api/v1/admin/': 'http://127.0.0.1:8080',
      '/api/v1/auth/': 'http://127.0.0.1:8080',
    },
  },
})
