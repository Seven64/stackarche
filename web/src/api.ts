import { useCallback, useEffect, useRef, useState } from 'react'

// --- language ---

let lang: 'de' | 'en' = navigator.language.startsWith('de') ? 'de' : 'en'
export const setLang = (l: string) => {
  lang = l === 'en' ? 'en' : 'de'
  document.documentElement.lang = lang
}
export const getLang = () => lang
/** Picks the German or English text. */
export const t = (de: string, en: string) => (lang === 'en' ? en : de)
/** Number with the matching word: 1 Snapshot, 2 Snapshots. */
export const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

// --- types ---

export interface Host { Name: string; ServerVersion: string; Architecture: string; OperatingSystem: string }
export interface Status { setup: boolean; loggedIn: boolean; language: string; version: string; https: boolean; host?: Host }

export interface Selection { config: boolean; images: boolean; data: boolean; dumps: boolean; excludeMounts?: string[] }
export interface ProjectContainer { id: string; name: string; image: string; state: string; status: string; database?: string }
export interface ProjectMount { key: string; type: 'volume' | 'bind'; source: string; containers: string[]; system: boolean }
export interface Project { id: string; name: string; compose: boolean; containers: ProjectContainer[]; mounts: ProjectMount[] }

export interface Retention { last: number; daily: number; weekly: number; monthly: number; yearly: number }
export interface Job {
  id: string; name: string; enabled: boolean; allProjects: boolean; allSelection: Selection
  projects: { id: string; selection: Selection }[]; targets: string[]; cron: string; mode: string
  retention: Retention; nextRun?: string
}

export type TargetType = 'local' | 'usb' | 'smb' | 'webdav' | 'sftp'
export interface Target {
  id: string; name: string; type: TargetType; path: string; host?: string; port?: number; share?: string; domain?: string
  url?: string; user?: string; checkCron: string; lastCheckAt?: string; lastCheckOk: boolean
  password?: string; privateKey?: string; repoPassword?: string; fingerprint?: string; hasPassword?: boolean; hasKey?: boolean
}

export interface Snapshot {
  id: string; time: string; host: string; projectId: string; runId: string; jobId?: string; safety: boolean; size: number; added: number
}

export type RunStatus = 'queued' | 'running' | 'success' | 'warning' | 'failed' | 'canceled'
export interface RunItem { name: string; target?: string; status: RunStatus; message?: string; snapshotId?: string }
export interface Run {
  id: string; kind: string; title: string; jobId?: string; trigger: string; status: RunStatus; createdAt: string
  startedAt?: string; finishedAt?: string; phase?: string; percent: number; bytesTotal: number; bytesAdded: number
  message?: string; items: RunItem[]
}
export interface LogLine { seq: number; time: string; level: 'info' | 'warn' | 'error'; text: string }

export interface Settings {
  language: string; notifyOn: string; webhookUrl: string; smtpHost: string; smtpPort: number; smtpUser: string
  smtpPassword?: string; smtpFrom: string; smtpTo: string; stopTimeout: number; keepRuns: number; hasSmtpPassword?: boolean
}

export interface PathMapping { from: string; to: string }
export interface PreviewItem { kind: string; name: string; action: 'create' | 'replace' | 'overwrite' | 'keep' | 'blocked'; note?: string }
export interface Preview { project: string; items: PreviewItem[]; warnings: string[] | null; blocked: boolean }
export interface Manifest {
  project: string; compose: boolean; selection: Selection; containers: { name: string; image: string; running: boolean }[] | null
  data: { key: string; type: string; source: string; file: boolean }[] | null; dumps: { container: string }[] | null
  files: { dir: string; names: string[] }[] | null; warnings: string[] | null
}
export interface Entry { name: string; type: string; path: string; size: number; mtime: string }

// --- requests ---

export class ApiError extends Error {
  constructor(public code: number, message: string) { super(message) }
}

let onLogout = () => {}
export const whenLoggedOut = (fn: () => void) => { onLogout = fn }

async function send(method: string, path: string, body?: unknown): Promise<Response> {
  let res: Response
  try {
    res = await fetch('/api' + path, {
      method,
      headers: { 'X-StackArche': '1', ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, t('StackArche antwortet nicht. Läuft der Container?', 'StackArche does not answer. Is the container running?'))
  }
  if (!res.ok) {
    const data = await res.json().catch(() => ({}))
    if (res.status === 401) onLogout()
    throw new ApiError(res.status, data.error ?? res.statusText)
  }
  return res
}

export const api = {
  get: async <T,>(path: string): Promise<T> => (await send('GET', path)).json(),
  post: async <T = unknown,>(path: string, body?: unknown): Promise<T> => (await send('POST', path, body ?? {})).json(),
  put: async <T = unknown,>(path: string, body: unknown): Promise<T> => (await send('PUT', path, body)).json(),
  del: async (path: string) => { await send('DELETE', path) },
  text: async (path: string, body: unknown) => (await send('POST', path, body)).text(),
}

/** Loads data and, with interval set, keeps it fresh. */
export function useApi<T>(path: string | null, interval = 0) {
  const [data, setData] = useState<T>()
  const [error, setError] = useState('')
  const current = useRef(path)
  current.current = path
  const reload = useCallback(async () => {
    if (!path) return
    try {
      const v = await api.get<T>(path)
      if (current.current === path) { setData(v); setError('') }
    } catch (e) {
      if (current.current === path) setError((e as Error).message)
    }
  }, [path])
  useEffect(() => {
    setData(undefined)
    setError('')
    void reload()
    if (!interval) return
    const id = setInterval(() => { if (!document.hidden) void reload() }, interval)
    return () => clearInterval(id)
  }, [reload, interval])
  return { data, error, reload }
}

export interface TargetSnapshots { target: Target; list: Snapshot[]; error?: string }

/** Snapshots of all targets. Unreachable targets carry an error instead. */
export function useAllSnapshots(targets: Target[] | undefined, stamp: string) {
  const [out, setOut] = useState<TargetSnapshots[]>()
  const ids = targets?.map(x => x.id).join()
  useEffect(() => {
    if (!targets) return
    let live = true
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

// --- formatting ---

const locale = () => (lang === 'en' ? 'en-GB' : 'de-DE')
export const date = (s: string) => new Date(s).toLocaleString(locale(), { dateStyle: 'medium', timeStyle: 'short' })

export function ago(s: string): string {
  const seconds = (new Date(s).getTime() - Date.now()) / 1000
  const f = new Intl.RelativeTimeFormat(locale(), { numeric: 'auto' })
  const abs = Math.abs(seconds)
  if (abs < 60) return t('gerade eben', 'just now')
  if (abs < 3600) return f.format(Math.round(seconds / 60), 'minute')
  if (abs < 86400) return f.format(Math.round(seconds / 3600), 'hour')
  return f.format(Math.round(seconds / 86400), 'day')
}

export function bytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  while (n >= 1000 && i < units.length - 1) { n /= 1000; i++ }
  return `${n.toLocaleString(locale(), { maximumFractionDigits: n < 10 && i > 0 ? 1 : 0 })} ${units[i]}`
}

export function duration(a?: string, b?: string): string {
  if (!a) return ''
  const s = Math.max(0, Math.round((new Date(b ?? Date.now()).getTime() - new Date(a).getTime()) / 1000))
  if (s < 60) return `${s} s`
  if (s < 3600) return `${Math.floor(s / 60)} min ${s % 60} s`
  return `${Math.floor(s / 3600)} h ${Math.floor((s % 3600) / 60)} min`
}

export const projectName = (id: string) => id.slice(id.indexOf(':') + 1)

export const kindName = (k: string) => ({
  backup: t('Backup', 'Backup'), restore: t('Wiederherstellung', 'Restore'), 'full-restore': t('Vollwiederherstellung', 'Full restore'),
  check: t('Prüfung', 'Check'), delete: t('Löschen', 'Deletion'),
}[k] ?? k)

export const statusName = (s: RunStatus) => ({
  queued: t('Wartet', 'Waiting'), running: t('Läuft', 'Running'), success: t('Erfolgreich', 'Successful'),
  warning: t('Mit Warnungen', 'With warnings'), failed: t('Fehlgeschlagen', 'Failed'), canceled: t('Abgebrochen', 'Canceled'),
}[s])

export const targetTypeName = (k: TargetType) => ({
  local: t('Ordner auf dieser NAS', 'Folder on this NAS'), usb: t('USB-Festplatte', 'USB disk'),
  smb: t('Netzwerkfreigabe (SMB)', 'Network share (SMB)'), webdav: 'WebDAV', sftp: 'SFTP',
}[k])

export const targetPlace = (x: Target) => {
  const p = x.path.replace(/^\/|\/$/g, '')
  switch (x.type) {
    case 'smb': return `\\\\${x.host}\\${x.share}${p ? '\\' + p.replaceAll('/', '\\') : ''}`
    case 'webdav': return `${x.url?.replace(/\/$/, '')}/${p}`
    case 'sftp': return `${x.user}@${x.host}${x.port ? ':' + x.port : ''}, ${x.path}`
    default: return x.path
  }
}
