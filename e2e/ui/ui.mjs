// Geht wie ein neuer Benutzer durch die ganze Oberfläche und macht dabei die Bildschirmfotos für das
// Handbuch. Vorher demo.sh starten.
// Playwright steuert einen echten Browser.
import { chromium } from 'playwright'
import { mkdirSync, readFileSync } from 'node:fs'

// Adresse, Ordner der Beispielprojekte und Ordner für die Fotos.
const base = process.env.BASE_URL ?? 'http://127.0.0.1:8787'
const demo = process.env.DEMO_DIR ?? '/tmp/stackarche-demo'
const out = process.env.SHOTS ?? 'shots'
mkdirSync(out, { recursive: true })

// Browser auf Deutsch, hell und in fester Größe, damit die Fotos immer gleich aussehen.
const browser = await chromium.launch({ args: ['--lang=de-DE'], env: { ...process.env, LANGUAGE: 'de_DE', LANG: 'de_DE.UTF-8' } })
const context = await browser.newContext({ viewport: { width: 1280, height: 860 }, locale: 'de-DE', timezoneId: 'Europe/Berlin', colorScheme: 'light', acceptDownloads: true })
const page = await context.newPage()
// Höchstens 30 Sekunden auf ein Element warten.
page.setDefaultTimeout(30_000)
// Fehler im Browser sammeln. Abgelehnte Anfragen (4xx) sind Teil des Tests und zählen nicht.
const problems = []
let secret = ''
page.on('pageerror', e => problems.push(e.message))
page.on('console', m => { if (m.type() === 'error' && !/status of 4\d\d/.test(m.text())) problems.push(m.text()) })

// Kurzformen: Foto machen, Schaltfläche finden, oberstes Fenster, Seite im Menü öffnen, Schritt ausführen.
const shot = async name => { await page.waitForTimeout(300); await page.screenshot({ path: `${out}/${name}.png` }) }
const button = (name, scope = page) => scope.getByRole('button', { name, exact: true })
const dialog = () => page.getByRole('dialog').last()
const go = async name => {
  await page.getByRole('navigation').first().getByRole('link', { name }).click()
  await page.getByRole('heading', { level: 1, name }).waitFor()
}
const step = async (name, fn) => { console.log('•', name); await fn() }

try {
  // Ersteinrichtung: Verschiedene Passwörter werden gemeldet, und die Meldung verschwindet nach der
  // Korrektur.
  await step('Zugang anlegen', async () => {
    await page.goto(base)
    await page.getByLabel('Passwort', { exact: false }).first().fill('demo-passwort')
    await page.getByLabel('Passwort wiederholen').fill('verschieden')
    await button('Zugang anlegen').click()
    await page.getByText('sind verschieden').waitFor()
    await page.getByLabel('Passwort wiederholen').fill('demo-passwort')
    if (await page.getByText('sind verschieden').count()) throw new Error('the old message is still shown')
    await shot('zugang')
    await button('Zugang anlegen').click()
    await page.getByText('Wohin sollen die Backups?').waitFor()
    await page.getByText('nextcloud').waitFor()
    await shot('willkommen')
  })
  // Ziel anlegen: erst mit falschem Ordner, dann mit richtigem.
  await step('Ziel anlegen', async () => {
    await page.getByRole('link', { name: /Neues Backup einrichten/ }).click()
    await dialog().getByLabel('Name').fill('USB-Platte')
    // Backup-Passwort für später merken.
    secret = await dialog().getByLabel('Backup-Passwort').inputValue()
    await shot('neues-ziel')
    await dialog().getByLabel('Art').selectOption('local')
    await dialog().getByLabel('Ordner auf der NAS').fill('/gibt/es/nicht/backup')
    await button('Ziel anlegen', dialog()).click()
    await dialog().getByRole('alert').waitFor()
    await dialog().getByLabel('Ordner auf der NAS').fill(`${demo}/backup`)
    await button('Ziel anlegen', dialog()).click()
    await page.getByText('Notfallblatt herunterladen').first().waitFor()
    // Notfallblatt herunterladen und prüfen, ob Passwort und Befehle darauf stehen.
    await dialog().getByLabel(/Anmeldepasswort/).fill('demo-passwort')
    await shot('notfallblatt')
    const [file] = await Promise.all([page.waitForEvent('download'), button('Notfallblatt herunterladen', dialog()).click()])
    const html = readFileSync(await file.path(), 'utf8')
    if (!html.includes('restic/restic') || !/[\w]{5}(-[\w]{5}){4}/.test(html)) throw new Error('the sheet lacks password or commands')
  })
  // Aufgabe mit fünf Projekten anlegen und sofort starten.
  await step('Aufgabe anlegen und starten', async () => {
    await go('Aufgaben')
    await button('Neue Aufgabe').click()
    await dialog().getByLabel('Name').fill('Nächtliches Backup')
    await dialog().getByText('Nur ausgewählte').click()
    for (const p of ['home-assistant', 'jellyfin', 'nextcloud', 'pihole', 'vaultwarden']) await dialog().getByRole('checkbox', { name: new RegExp(`^${p}`) }).check()
    // Für das Foto nach oben scrollen.
    await dialog().locator('.body').evaluate(e => { e.scrollTop = 0 })
    await shot('aufgabe')
    await button('Aufgabe speichern', dialog()).click()
    await page.getByText('Täglich um 03:00').waitFor()
    await button('Jetzt sichern').click()
    // Foto während des Laufs, dann auf den Erfolg warten.
    await dialog().getByText(/Sichere Images/).first().waitFor({ timeout: 90_000 })
    await shot('laufendes-backup')
    await dialog().locator('.facts .badge.success').waitFor({ timeout: 240_000 })
    await shot('protokoll')
    await button('Schließen', dialog().locator('footer')).click()
  })
  // Die Übersicht zeigt fünf gesicherte Projekte und den nächsten Start.
  await step('Übersicht', async () => {
    await go('Übersicht')
    await page.getByText(/^5 von \d+ Projekten sind gesichert/).waitFor()
    await page.getByText(/03:00/).waitFor()
    await shot('uebersicht')
  })
  // Von der Übersicht zu einem Projekt springen und ein anderes einzeln sichern.
  await step('Projekte', async () => {
    await page.locator('.standing').getByRole('link', { name: 'nextcloud' }).click()
    await page.getByText('nextcloud_db').waitFor()
    await shot('projekte')
    await page.locator('.list > li', { hasText: 'paperless' }).getByRole('button', { name: 'Sichern' }).click()
    await button('Nur Daten', dialog()).click()
    await shot('projekt-sichern')
    await button('Jetzt sichern', dialog()).click()
    await dialog().locator('.facts .badge.success').waitFor({ timeout: 120_000 })
    await button('Schließen', dialog().locator('footer')).click()
  })
  // Im Snapshot bis zu einer Datei klicken, sie herunterladen und den Inhalt vergleichen.
  await step('Dateien', async () => {
    await go('Snapshots')
    const group = page.locator('.group', { hasText: 'paperless' })
    await group.waitFor()
    await shot('snapshots')
    await button('Dateien', group).click()
    // Vom Snapshot über „Daten“ in das Volume klicken.
    await button('Daten', dialog()).click()
    await dialog().locator('.folder').first().click()
    await button('content', dialog()).click()
    await dialog().getByText('rechnung.txt').waitFor()
    await shot('dateien')
    const [file] = await Promise.all([page.waitForEvent('download'), dialog().getByRole('link', { name: 'Herunterladen' }).first().click()])
    if (readFileSync(await file.path(), 'utf8') !== 'Rechnung\n') throw new Error('downloaded file differs')
    await page.keyboard.press('Escape')
  })
  // Vorschau einer Wiederherstellung ansehen, ohne sie zu starten.
  await step('Wiederherstellen', async () => {
    await button('Wiederherstellen', page.locator('.group', { hasText: 'nextcloud' })).click()
    await dialog().getByText('Wohin?').waitFor()
    await shot('wiederherstellen')
    // Vorschau öffnen und wieder schließen.
    await button('Vorschau zeigen', dialog()).click()
    await dialog().getByText('wird überschrieben').first().waitFor()
    await shot('vorschau')
    await page.keyboard.press('Escape')
  })
  // Vollwiederherstellung: nextcloud auslassen, die übrigen fünf wirklich zurückholen.
  await step('Vollwiederherstellung', async () => {
    await page.getByRole('link', { name: 'Vollwiederherstellung' }).click()
    await dialog().getByLabel('Stand für nextcloud').waitFor()
    await dialog().getByLabel('Stand für nextcloud').selectOption('')
    await shot('vollwiederherstellung')
    await dialog().getByText('Vorhandene Projekte vorher sichern').click()
    await button('Vorschau zeigen', dialog()).click()
    await button('5 Projekte wiederherstellen', dialog()).click({ timeout: 120_000 })
    await dialog().locator('.facts .badge.success').waitFor({ timeout: 240_000 })
    await shot('abschlussbericht')
    await button('Schließen', dialog().locator('footer')).click()
  })
  // Aufgabe und Ziel löschen, dann das vorhandene Backup wieder verbinden und die Aufgabe zurückholen.
  await step('Vorhandenes Backup verbinden', async () => {
    await go('Aufgaben')
    await button('Löschen').click()
    await button('Aufgabe löschen', dialog()).click()
    await page.getByText('Noch keine Aufgabe').waitFor()
    // Ziel entfernen. Die Backups bleiben liegen.
    await go('Ziele')
    await page.getByText('Mehr', { exact: true }).click()
    await button('Entfernen').click()
    await button('Ziel entfernen', dialog()).click()
    await page.getByText('Noch kein Ziel').waitFor()
    // Mit dem gemerkten Passwort neu verbinden.
    await go('Übersicht')
    await page.getByRole('link', { name: /Vorhandenes Backup verbinden/ }).click()
    await dialog().getByLabel('Art').selectOption('local')
    await dialog().getByLabel('Name').fill('USB-Platte')
    await dialog().getByLabel('Ordner auf der NAS').fill(`${demo}/backup`)
    await dialog().getByLabel('Backup-Passwort').fill(secret)
    await button('Backup verbinden', dialog()).click()
    // Alte Einstellungen übernehmen, dann muss die Aufgabe wieder da sein.
    await button('Einstellungen übernehmen', dialog()).click()
    await dialog().getByText(/^1 Aufgabe und/).waitFor()
    await button('Schließen', dialog().locator('footer')).click()
    await go('Aufgaben')
    await page.getByText('Nächtliches Backup').waitFor()
  })
  // Übrige Seiten ansehen, Sprache hin und zurück stellen.
  await step('Ziele, Einstellungen, Englisch, Handy', async () => {
    await go('Ziele')
    await page.getByText('USB-Platte').waitFor()
    await shot('ziele')
    await go('Einstellungen')
    await page.getByLabel('Sprache').selectOption('en')
    await button('Einstellungen speichern').click()
    await page.getByRole('heading', { name: 'Settings' }).waitFor()
    // Zurück auf Deutsch.
    await page.getByLabel('Language').selectOption('de')
    await button('Save settings').click()
    await page.getByRole('heading', { name: 'Einstellungen' }).waitFor()
    await shot('einstellungen')
    // Handygröße und dunkles Design: Keine Seite darf breiter als der Bildschirm sein.
    await page.setViewportSize({ width: 390, height: 844 })
    await page.emulateMedia({ colorScheme: 'dark' })
    for (const p of ['Übersicht', 'Projekte', 'Aufgaben', 'Snapshots', 'Ziele', 'Protokoll', 'Einstellungen']) {
      await go(p)
      await page.waitForTimeout(800)
      const wide = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)
      if (wide > 0) throw new Error(`${p} is ${wide}px too wide on a phone`)
      if (p === 'Übersicht') { await page.locator('.standing .fresh').first().waitFor(); await shot('handy') }
    }
    // Abmelden.
    await button('Abmelden').click()
    await page.getByRole('heading', { name: 'Anmelden' }).waitFor()
  })
  // Fehler im Browser lassen den Test scheitern.
  if (problems.length) throw new Error('browser errors: ' + problems.join(' | '))
  console.log('ok')
} catch (e) {
  // Bei einem Fehler ein letztes Foto machen und mit Fehler enden.
  await page.screenshot({ path: `${out}/zz-fehler.png` }).catch(() => {})
  console.error(e)
  process.exitCode = 1
} finally {
  // Den Browser immer schließen.
  await browser.close()
}
