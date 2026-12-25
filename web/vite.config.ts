// Einstellungen für Vite, das die Weboberfläche baut.
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Zum Entwickeln STACKARCHE_URL auf ein laufendes StackArche zeigen lassen.
export default defineConfig({
  // React-Unterstützung einschalten.
  plugins: [react()],
  // Beim Entwickeln Anfragen an /api an StackArche weiterreichen.
  server: { proxy: { '/api': process.env.STACKARCHE_URL ?? 'http://127.0.0.1:8787' } },
  // Bilder und Schriften immer als eigene Dateien ablegen, das passt zu den Sicherheitsregeln des Servers.
  build: { assetsInlineLimit: 0 },
})
