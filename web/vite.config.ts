import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// For development, point STACKARCHE_URL at a running StackArche.
export default defineConfig({
  plugins: [react()],
  server: { proxy: { '/api': process.env.STACKARCHE_URL ?? 'http://127.0.0.1:8787' } },
  build: { assetsInlineLimit: 0 },
})
