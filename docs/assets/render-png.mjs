// Macht aus den SVG-Dateien PNG-Bilder: node docs/assets/render-png.mjs
// Benutzt das Playwright von e2e/ui.
// Dateien lesen und einen Browser fernsteuern.
import { readFileSync } from 'node:fs'
import { chromium } from '../../e2e/ui/node_modules/playwright/index.mjs'

// Ordner dieser Datei.
const here = new URL('.', import.meta.url)
// Unsichtbaren Browser starten.
const browser = await chromium.launch()
// Alle Bilder mit Name, Breite und Höhe.
for (const [name, width, height] of [['mark-black', 512, 512], ['mark-white', 512, 512], ['logo-black', 1312, 224], ['logo-white', 1312, 224], ['avatar', 512, 512], ['banner', 1280, 640]]) {
  // Seite in genau dieser Größe öffnen, SVG hineinlegen und fotografieren. omitBackground lässt den
  // Hintergrund durchsichtig.
  const page = await browser.newPage({ viewport: { width, height } })
  await page.setContent(`<style>body{margin:0}svg{display:block}</style>${readFileSync(new URL(`${name}.svg`, here), 'utf8')}`)
  // Unter Windows den Schrägstrich vor dem Laufwerksbuchstaben entfernen.
  await page.screenshot({ path: decodeURIComponent(new URL(`${name}.png`, here).pathname).replace(/^\/(\w:)/, '$1'), omitBackground: true })
  await page.close()
}
// Browser schließen.
await browser.close()
