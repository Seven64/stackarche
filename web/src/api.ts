// Gemeinsame Grundlage aller Seiten: Sprache, Datentypen, Anfragen an den Server und Anzeigeformate.
import { useCallback, useEffect, useRef, useState } from 'react'

// --- Sprache ---

// Vor der Anmeldung gilt die Sprache des Browsers, danach die gespeicherte Einstellung.
let lang: 'de' | 'en' = navigator.language.startsWith('de') ? 'de' : 'en'
// Sprache umstellen und dem Browser mitteilen, z. B. für Vorleseprogramme.
export const setLang = (l: string) => {
  lang = l === 'en' ? 'en' : 'de'
  document.documentElement.lang = lang
}
// Eingestellte Sprache abfragen.
export const getLang = () => lang
/** Wählt den deutschen oder englischen Text. Alle sichtbaren Texte laufen hier durch. */
export const t = (de: string, en: string) => (lang === 'en' ? en : de)
/** Zahl mit passendem Wort: 1 Snapshot, 2 Snapshots. */
export const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

// --- Datentypen --- Sie entsprechen den Typen in internal/model und internal/engine. Ein ? bedeutet: kann
// fehlen.

// Angaben zum Rechner und zum Zustand von StackArche.
export interface Host { Name: string; ServerVersion: string; Architecture: string; OperatingSystem: string }
export interface Status { setup: boolean; loggedIn: boolean; language: string; version: string; https: boolean; host?: Host }

// Was gesichert wird, und die Projekte mit ihren Containern und Ordnern.
export interface Selection { config: boolean; images: boolean; data: boolean; dumps: boolean; excludeMounts?: string[] }
export interface ProjectContainer { id: string; name: string; image: string; state: string; status: string; database?: string }
export interface ProjectMount { key: string; type: 'volume' | 'bind'; source: string; containers: string[]; system: boolean }
export interface Project { id: string; name: string; compose: boolean; containers: ProjectContainer[]; mounts: ProjectMount[] }

// Aufbewahrung und Aufgaben.
export interface Retention { last: number; daily: number; weekly: number; monthly: number; yearly: number }
export interface Job {
  id: string; name: string; enabled: boolean; allProjects: boolean; allSelection: Selection
  projects: { id: string; selection: Selection }[]; targets: string[]; cron: string; mode: string
  retention: Retention; nextRun?: string
}

// Backup-Ziele. password, privateKey und repoPassword werden nur gesendet, nie empfangen.
export type TargetType = 'local' | 'usb' | 'smb' | 'webdav' | 'sftp'
export interface Target {
  id: string; name: string; type: TargetType; path: string; host?: string; port?: number; share?: string; domain?: string
  url?: string; user?: string; checkCron: string; lastCheckAt?: string; lastCheckOk: boolean
  password?: string; privateKey?: string; repoPassword?: string; fingerprint?: string; hasPassword?: boolean; hasKey?: boolean
}

// Ein gespeicherter Stand eines Projekts.
export interface Snapshot {
  id: string; time: string; host: string; projectId: string; runId: string; jobId?: string; safety: boolean; size: number; added: number
}

// Läufe mit Ergebnis je Projekt und Protokollzeilen.
export type RunStatus = 'queued' | 'running' | 'success' | 'warning' | 'failed' | 'canceled'
export interface RunItem { name: string; target?: string; status: RunStatus; message?: string; snapshotId?: string }
export interface Run {
  id: string; kind: string; title: string; jobId?: string; trigger: string; status: RunStatus; createdAt: string
  startedAt?: string; finishedAt?: string; phase?: string; percent: number; bytesTotal: number; bytesAdded: number
  message?: string; items: RunItem[]
}
export interface LogLine { seq: number; time: string; level: 'info' | 'warn' | 'error'; text: string }

// Allgemeine Einstellungen.
export interface Settings {
  language: string; notifyOn: string; webhookUrl: string; smtpHost: string; smtpPort: number; smtpUser: string
  smtpPassword?: string; smtpFrom: string; smtpTo: string; stopTimeout: number; keepRuns: number; hasSmtpPassword?: boolean
}

// Wiederherstellung: umgeleitete Ordner, Vorschau und Beschreibung aus dem Snapshot.
export interface PathMapping { from: string; to: string }
export interface PreviewItem { kind: string; name: string; action: 'create' | 'replace' | 'overwrite' | 'keep' | 'blocked'; note?: string }
export interface Preview { project: string; items: PreviewItem[]; warnings: string[] | null; blocked: boolean }
export interface Manifest {
  project: string; compose: boolean; selection: Selection; containers: { name: string; image: string; running: boolean }[] | null
  data: { key: string; type: string; source: string; file: boolean }[] | null; dumps: { container: string }[] | null
  files: { dir: string; names: string[] }[] | null; warnings: string[] | null
}
// Datei oder Ordner in einem Snapshot.
export interface Entry { name: string; type: string; path: string; size: number; mtime: string }

// --- Anfragen ---

// Fehler vom Server mit HTTP-Status. 0 bedeutet: gar keine Antwort.
export class ApiError extends Error {
  constructor(public code: number, message: string) { super(message) }
}

// Wird aufgerufen, sobald der Server „nicht angemeldet“ meldet. App.tsx zeigt dann die Anmeldung.
let onLogout = () => {}
export const whenLoggedOut = (fn: () => void) => { onLogout = fn }

// Gemeinsamer Weg für alle Anfragen.
async function send(method: string, path: string, body?: unknown): Promise<Response> {
  let res: Response
  try {
    // Die Kopfzeile X-StackArche beweist dem Server, dass die Anfrage von der eigenen Oberfläche kommt.
    res = await fetch('/api' + path, {
      method,
      headers: { 'X-StackArche': '1', ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    // Netzwerkfehler in eine verständliche Meldung übersetzen.
    throw new ApiError(0, t('StackArche antwortet nicht. Läuft der Container?', 'StackArche does not answer. Is the container running?'))
  }
  // Fehlerantwort: Text des Servers übernehmen, falls vorhanden.
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    if (res.status === 401) onLogout()
    throw new ApiError(res.status, data.error ?? res.statusText)
  }
  return res
}

// Kurzformen: lesen, anlegen oder starten, ändern, löschen und Text statt JSON holen.
export const api = {
  get: async <T,>(path: string): Promise<T> => (await send('GET', path)).json(),
  post: async <T = unknown,>(path: string, body?: unknown): Promise<T> => (await send('POST', path, body ?? {})).json(),
  put: async <T = unknown,>(path: string, body: unknown): Promise<T> => (await send('PUT', path, body)).json(),
  del: async (path: string) => { await send('DELETE', path) },
  text: async (path: string, body: unknown) => (await send('POST', path, body)).text(),
}

/** Lädt Daten für eine Seite und hält sie mit interval (Millisekunden) aktuell. */
export function useApi<T>(path: string | null, interval = 0) {
  // Geladene Daten, letzter Fehler und die gerade gewünschte Adresse.
  const [data, setData] = useState<T>()
  const [error, setError] = useState('')
  const current = useRef(path)
  current.current = path
  // Laden. Kommt die Antwort erst nach einem Seitenwechsel, wird sie verworfen.
  const reload = useCallback(async () => {
    if (!path) return
    try {
      const v = await api.get<T>(path)
      if (current.current === path) { setData(v); setError('') }
    } catch (e) {
      if (current.current === path) setError((e as Error).message)
    }
  }, [path])
  // Bei neuer Adresse alles leeren und neu laden.
  useEffect(() => {
    setData(undefined)
    setError('')
    void reload()
    if (!interval) return
    // Regelmäßig nachladen, aber nicht, wenn der Browser-Tab im Hintergrund ist.
    const id = setInterval(() => { if (!document.hidden) void reload() }, interval)
    return () => clearInterval(id)
  }, [reload, interval])
  return { data, error, reload }
}

// Snapshots eines Ziels oder der Grund, warum sie fehlen.
export interface TargetSnapshots { target: Target; list: Snapshot[]; error?: string }

/** Snapshots aller Ziele. Nicht erreichbare Ziele bekommen stattdessen einen Fehlertext. */
export function useAllSnapshots(targets: Target[] | undefined, stamp: string) {
  const [out, setOut] = useState<TargetSnapshots[]>()
  // Nur neu laden, wenn sich die Ziele ändern oder ein Lauf geendet hat (stamp).
  const ids = targets?.map(x => x.id).join()
  useEffect(() => {
    if (!targets) return
    // live verhindert, dass eine veraltete Antwort eine neuere überschreibt.
    let live = true
    // Alle Ziele gleichzeitig fragen.
    void Promise.all(targets.map(async target => {
      try {
        return { target, list: await api.get<Snapshot[]>(`/targets/${target.id}/snapshots`) }
      } catch (e) {
        return { target, list: [], error: (e as Error).message }
      }
    })).then(v => { if (live) setOut(v) })
    return () => { live = false }
  }, [ids, stamp])
  return out
}

// --- Anzeigeformate ---

// Schreibweise für Datum und Zahlen passend zur Sprache.
const locale = () => (lang === 'en' ? 'en-GB' : 'de-DE')
export const date = (s: string) => new Date(s).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' })

// Zeitabstand in Worten, zum Beispiel „vor 5 Minuten“ oder „in 2 Stunden“.
export function ago(s: string): string {
  const seconds = (new Date(s).getTime() - Date.now()) / 1000
  const f = new Intl.RelativeTimeFormat(locale(), { numeric: 'auto' })
  const abs = Math.abs(seconds)
  if (abs < 60) return t('gerade eben', 'just now')
  if (abs < 3600) return f.format(Math.round(seconds / 60), 'minute')
  if (abs < 86400) return f.format(Math.round(seconds / 3600), 'hour')
  return f.format(Math.round(seconds / 86400), 'day')
}

// Datenmenge lesbar machen, zum Beispiel 1,5 GB.
export function bytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1000 && i < units.length - 1) { n /= 1000; i++ }
  return `${n.toLocaleString(locale(), { maximumFractionDigits: n < 10 && i > 0 ? 1 : 0 })} ${units[i]}`
}

// Dauer zwischen zwei Zeitpunkten. Ohne Ende zählt die Zeit bis jetzt.
export function duration(a?: string, b?: string): string {
  if (!a) return ''
  const s = Math.max(0, Math.round((new Date(b ?? Date.now()).getTime() - new Date(a).getTime()) / 1000))
  if (s < 60) return `${s} s`
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`
}

// Aus „compose:nextcloud“ wird „nextcloud“.
export const projectName = (id: string) => id.slice(id.indexOf(':') + 1)

// Namen für die Arten von Läufen.
export const kindName = (k: string) => ({
  backup: t('Backup', 'Backup'), restore: t('Wiederherstellung', 'Restore'), 'full-restore': t('Vollwiederherstellung', 'Full restore'),
  check: t('Prüfung', 'Check'), delete: t('Löschen', 'Deletion'),
}[k] ?? k)

// Namen für die Zustände eines Laufs.
export const statusName = (s: RunStatus) => ({
  queued: t('Wartet', 'Waiting'), running: t('Läuft', 'Running'), success: t('Erfolgreich', 'Successful'),
  warning: t('Mit Warnungen', 'With warnings'), failed: t('Fehlgeschlagen', 'Failed'), canceled: t('Abgebrochen', 'Canceled'),
}[s])

// Namen für die Arten von Zielen.
export const targetTypeName = (k: TargetType) => ({
  local: t('Ordner auf dieser NAS', 'Folder on this NAS'), usb: t('USB-Festplatte', 'USB disk'),
  smb: t('Netzwerkfreigabe (SMB)', 'Network share (SMB)'), webdav: 'WebDAV', sftp: 'SFTP',
}[k])

// Ort eines Ziels in der üblichen Schreibweise: Windows-Freigabe, Webadresse, Benutzer@Server oder Ordner.
export const targetPlace = (x: Target) => {
  const p = x.path.replace(/^\/|\/$/g, '')
  switch (x.type) {
    case 'smb': return `\\\\${x.host}\\${x.share}${p ? '\\' + p.replaceAll('/', '\\') : ''}`
    case 'webdav': return `${x.url?.replace(/\/$/, '')}/${p}`
    case 'sftp': return `${x.user}@${x.host}${x.port ? ':' + x.port : ''}, ${x.path}`
    default: return x.path
  }
}
