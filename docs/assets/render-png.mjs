// Turns the SVG files into PNG: node docs/assets/render-png.mjs
// Uses the Playwright installation of e2e/ui.
import { readFileSync } from 'node:fs'
import { chromium } from '../../e2e/ui/node_modules/playwright/index.mjs'

const here = new URL('.', import.meta.url)
const browser = await chromium.launch()
for (const [name, width, height] of [['mark-black', 512, 512], ['mark-white', 512, 512], ['logo-black', 1312, 224], ['logo-white', 1312, 224], ['avatar', 512, 512], ['banner', 1280, 640]]) {
  const page = await browser.newPage({ viewport: { width, height } })
  await page.setContent(`<style>body{margin:0}svg{display:block}</style>${readFileSync(new URL(`${name}.svg`, here), 'utf8')}`)
  await page.screenshot({ path: decodeURIComponent(new URL(`${name}.png`, here).pathname).replace(/^\/(\w:)/, '$1'), omitBackground: true })
  await page.close()
}
await browser.close()
