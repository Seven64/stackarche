// Bausteine, aus denen alle Seiten bestehen: Schaltflächen, Dialoge, Eingabefelder, Hinweise und Fortschritt.
import { Component, createContext, useContext, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { api, bytes, date, duration, kindName, statusName, t, useApi, type LogLine, type Run, type RunStatus, type Selection } from './api'

// --- Meldungen ---

// Dienste, die jede Seite benutzen darf: say zeigt eine kurze Meldung, watch öffnet das Protokoll eines
// Laufs, stamp ändert sich nach jedem beendeten Lauf.
interface Shell { say: (text: string, bad?: boolean) => void; watch: (run: Run) => void; stamp: string }
export const ShellContext = createContext<Shell>({ say: () => {}, watch: () => {}, stamp: '' })
export const useShell = () => useContext(ShellContext)

/** Führt eine Aktion aus, verhindert Doppelklicks und zeigt Fehler an. */
export function useAction() {
  // busy: läuft gerade. error: Fehlertext für die Anzeige.
  const { say } = useShell()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  // act liefert true, wenn alles geklappt hat. done ist die Erfolgsmeldung.
  const act = async (fn: () => Promise<unknown>, done?: string) => {
    setBusy(true)
    setError('')
    try {
      await fn()
      if (done) say(done)
      return true
    } catch (e) {
      setError((e as Error).message)
      return false
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, act, setError }
}

// --- Bausteine ---

// Symbole als Linienzeichnungen in einem Feld von 24 × 24 Punkten.
const icons = {
  check: 'M5 13l4 4L19 7',
  warning: 'M12 4 2.5 20h19zM12 10v4M12 17v.1',
  error: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M12 7.5v5M12 16v.1',
  close: 'M6 6l12 12M18 6 6 18',
  pause: 'M9 6v12M15 6v12',
  unknown: 'M7 12h10',
  add: 'M12 5v14M5 12h14',
  link: 'M10 14a4 4 0 0 0 6 .4l3-3a4 4 0 0 0-5.7-5.7L12 7M14 10a4 4 0 0 0-6-.4l-3 3a4 4 0 0 0 5.7 5.7L12 17',
}

/** Symbole sind nur Schmuck: Die Bedeutung steht immer als Text daneben. */
export const Icon = ({ name, size = 16 }: { name: keyof typeof icons; size?: number }) => (
  <svg className="icon" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.75} strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d={icons[name]} /></svg>
)

// Schaltfläche. look: main für die wichtigste Aktion, quiet für unauffällig, danger für gefährlich. Während
// busy ist sie gesperrt und zeigt einen Kreisel.
type ButtonProps = React.ButtonHTMLAttributes<HTMLButtonElement> & { look?: 'main' | 'quiet' | 'danger'; busy?: boolean }
export function Button({ look, busy, className = '', children, ...rest }: ButtonProps) {
  return (
    <button type="button" className={`button ${look ?? ''} ${className}`} {...rest} disabled={rest.disabled || busy} aria-busy={busy}>
      {busy && <span className="spinner" aria-hidden />}
      {children}
    </button>
  )
}

// Fenster über der Seite. Es benutzt das Dialog-Element des Browsers, das auch Tastatur und Vorleseprogramme
// richtig bedient.
export function Dialog({ title, onClose, wide, children }: { title: string; onClose: () => void; wide?: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  // Beim Einblenden öffnen, beim Ausblenden schließen.
  useEffect(() => {
    const d = ref.current!
    if (!d.open) d.showModal()
    return () => d.close()
  }, [])
  // Mit der Taste Esc wird das Fenster über onClose geschlossen, damit React davon weiß.
  return (
    <dialog ref={ref} className={wide ? 'wide' : ''} aria-labelledby={id} onCancel={e => { if (e.target === ref.current) { e.preventDefault(); onClose() } }}>
      <header>
        <h2 id={id}>{title}</h2>
        <button type="button" className="iconbutton" onClick={onClose} aria-label={t('Schließen', 'Close')}><Icon name="close" /></button>
      </header>
      {children}
    </dialog>
  )
}

// Leiste mit den Schaltflächen am unteren Rand eines Fensters.
export const Actions = ({ children }: { children: ReactNode }) => <footer className="actions">{children}</footer>

// Beschriftetes Eingabefeld mit optionalem Hinweis.
export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {hint && <small>{hint}</small>}
    </label>
  )
}

// Kontrollkästchen mit Beschriftung.
export function Check({ label, hint, checked, onChange, disabled }: { label: ReactNode; hint?: ReactNode; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
  return (
    <label className={`check ${disabled ? 'off' : ''}`}>
      <input type="checkbox" checked={checked} disabled={disabled} onChange={e => onChange(e.target.checked)} />
      <span>{label}{hint && <small>{hint}</small>}</span>
    </label>
  )
}

// Auswahl genau einer Möglichkeit aus mehreren.
export function Choice<T extends string>({ label, value, onChange, options }: { label: string; value: T; onChange: (v: T) => void; options: { value: T; label: string; hint?: string }[] }) {
  // Gemeinsamer Name, damit immer nur eine Möglichkeit aktiv ist.
  const name = useId()
  return (
    <fieldset className="choice">
      <legend>{label}</legend>
      {options.map(o => (
        <label key={o.value} className="check">
          <input type="radio" name={name} checked={value === o.value} onChange={() => onChange(o.value)} />
          <span>{o.label}{o.hint && <small>{o.hint}</small>}</span>
        </label>
      ))}
    </fieldset>
  )
}

// Farbiger Hinweis. Fehler werden Vorleseprogrammen sofort gemeldet.
export const Note = ({ kind = 'info', children }: { kind?: 'info' | 'warn' | 'bad' | 'good'; children: ReactNode }) =>
  <div className={`note ${kind}`} role={kind === 'bad' ? 'alert' : undefined}>{children}</div>

// Fehlermeldung, die nur erscheint, wenn es einen Text gibt.
export const Problem = ({ text }: { text: string }) => (text ? <Note kind="bad">{text}</Note> : null)

// Symbol je Zustand und das Etikett, das ihn anzeigt.
const statusIcon: Partial<Record<RunStatus, keyof typeof icons>> = { success: 'check', warning: 'warning', failed: 'error', canceled: 'close', queued: 'pause' }
export const Badge = ({ status }: { status: RunStatus }) => (
  <span className={`badge ${status}`}>{status === 'running' ? <span className="spinner" aria-hidden /> : <Icon name={statusIcon[status] ?? 'unknown'} size={14} />}{statusName(status)}</span>
)

// „Wird geladen“ oder der Fehler, der das Laden verhindert hat.
export const Loading = ({ error }: { error?: string }) =>
  error ? <Problem text={error} /> : <p className="loading"><span className="spinner" aria-hidden /> {t('Wird geladen…', 'Loading…')}</p>

// Erklärung, wenn es auf einer Seite noch nichts gibt.
export function Empty({ title, text, children }: { title: string; text: string; children?: ReactNode }) {
  return <div className="empty"><h2>{title}</h2><p>{text}</p>{children}</div>
}

// Seitenüberschrift mit Schaltflächen daneben.
export function Head({ title, children }: { title: string; children?: ReactNode }) {
  return <div className="head"><h1>{title}</h1><div className="buttons">{children}</div></div>
}

/** Rückfrage vor etwas, das sich nicht rückgängig machen lässt. */
export function Confirm({ title, text, action, onYes, onClose }: { title: string; text: ReactNode; action: string; onYes: () => Promise<unknown>; onClose: () => void }) {
  const { busy, error, act } = useAction()
  return (
    <Dialog title={title} onClose={onClose}>
      <div className="body"><p>{text}</p><Problem text={error} /></div>
      <Actions>
        <Button onClick={onClose}>{t('Behalten', 'Keep')}</Button>
        {/* Erst schließen, wenn die Aktion geklappt hat. Sonst bleibt der Fehler sichtbar. */}
        <Button look="danger" busy={busy} onClick={async () => { if (await act(onYes)) onClose() }}>{action}</Button>
      </Actions>
    </Dialog>
  )
}

// --- Was gesichert wird ---

// Vorlagen für häufige Fälle.
export const ALL: Selection = { config: true, images: true, data: true, dumps: true }
const presets = (): { name: string; value: Selection }[] => [
  { name: t('Alles', 'Everything'), value: ALL },
  { name: t('Nur Konfiguration', 'Configuration only'), value: { config: true, images: false, data: false, dumps: false } },
  { name: t('Nur Container', 'Containers only'), value: { config: false, images: true, data: false, dumps: false } },
  { name: t('Nur Daten', 'Data only'), value: { config: false, images: false, data: true, dumps: true } },
]
// Stimmen zwei Auswahlen überein? Einzelne abgewählte Ordner zählen nicht.
const same = (a: Selection, b: Selection) => a.config === b.config && a.images === b.images && a.data === b.data && a.dumps === b.dumps

// Auswahl der vier Teile mit den Vorlagen darüber.
export function Parts({ value, onChange }: { value: Selection; onChange: (s: Selection) => void }) {
  // Eine Einstellung ändern und die übrigen behalten.
  const set = (k: keyof Selection) => (v: boolean) => onChange({ ...value, [k]: v })
  return (
    <div className="parts">
      <div className="presets" role="group" aria-label={t('Vorlagen', 'Presets')}>
        {presets().map(p => (
          <button type="button" key={p.name} aria-pressed={same(p.value, value)} onClick={() => onChange({ ...value, ...p.value })}>{p.name}</button>
        ))}
      </div>
      <Check label={t('Konfiguration', 'Configuration')} hint={t('Compose-Datei, .env, Container-Einstellungen, Netzwerke', 'Compose file, .env, container settings, networks')} checked={value.config} onChange={set('config')} />
      <Check label={t('Container', 'Containers')} hint={t('Images und Änderungen im Container', 'Images and changes inside containers')} checked={value.images} onChange={set('images')} />
      <Check label={t('Daten', 'Data')} hint={t('Volumes und eingebundene Ordner', 'Volumes and mounted folders')} checked={value.data} onChange={set('data')} />
      <Check label={t('Datenbank-Export', 'Database export')} hint={t('Zusätzliche Sicherheit für MariaDB, MySQL und PostgreSQL', 'Extra safety for MariaDB, MySQL and PostgreSQL')} checked={value.dumps} onChange={set('dumps')} />
    </div>
  )
}

// Auswahl als kurzer Text, wenn möglich mit dem Namen der Vorlage.
export const partsText = (s: Selection) => {
  const p = presets().find(x => same(x.value, s))
  if (p) return p.name
  return [s.config && t('Konfiguration', 'configuration'), s.images && t('Container', 'containers'), s.data && t('Daten', 'data'), s.dumps && t('Datenbank-Export', 'database export')].filter(Boolean).join(', ')
}

// Was mit den Containern beim Sichern passiert, mit Erklärung.
export const modeOptions = () => [
  { value: 'stop', label: t('Kurz stoppen', 'Stop briefly'), hint: t('Am sichersten. Die Container starten danach von selbst wieder.', 'Safest. The containers start again by themselves.') },
  { value: 'pause', label: t('Pausieren', 'Pause'), hint: t('Kürzere Unterbrechung, für die meisten Programme geeignet.', 'Shorter interruption, fine for most programs.') },
  { value: 'live', label: t('Weiterlaufen lassen', 'Keep running'), hint: t('Keine Unterbrechung. Bei Datenbanken nur zusammen mit dem Datenbank-Export verlässlich.', 'No interruption. For databases only reliable together with the database export.') },
]

// --- Läufe ---

// Fortschrittsbalken. Solange noch kein Wert bekannt ist, läuft er hin und her.
export function Progress({ run }: { run: Run }) {
  const known = run.percent > 0
  return (
    <div className="progress">
      <div className={`bar ${known ? '' : 'unknown'}`} role="progressbar" aria-valuenow={known ? Math.round(run.percent * 100) : undefined} aria-valuemin={0} aria-valuemax={100}>
        <i style={known ? { width: `${run.percent * 100}%` } : undefined} />
      </div>
      <span>{run.status === 'queued' ? t('Wartet auf andere Vorgänge', 'Waiting for other work') : run.phase}{known && `, ${Math.round(run.percent * 100)} %`}</span>
    </div>
  )
}

// Fenster mit Zustand, Ergebnis und Protokoll eines Laufs. Es lädt alle 1,5 Sekunden nach.
export function RunDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const { data, error, reload } = useApi<{ run: Run; logs: LogLine[] }>(`/runs/${id}`, 1500)
  const { busy, act } = useAction()
  const run = data?.run
  // Nur wartende und laufende Vorgänge zeigen Fortschritt und „Abbrechen“.
  const active = run && (run.status === 'queued' || run.status === 'running')
  return (
    <Dialog wide title={run ? `${kindName(run.kind)}: ${run.title}` : t('Vorgang', 'Activity')} onClose={onClose}>
      <div className="body">
        {!run && <Loading error={error} />}
        {run && <>
          {/* Zustand, Zeitpunkt, Dauer und Datenmenge. */}
          <p className="facts">
            <Badge status={run.status} />
            <span>{date(run.createdAt)}</span>
            {run.startedAt && <span>{duration(run.startedAt, run.finishedAt)}</span>}
            {run.bytesTotal > 0 && <span>{t(`${bytes(run.bytesTotal)} geprüft, ${bytes(run.bytesAdded)} neu gespeichert`, `${bytes(run.bytesTotal)} checked, ${bytes(run.bytesAdded)} newly stored`)}</span>}
          </p>
          {active && <Progress run={run} />}
          {/* Gesamtmeldung, zum Beispiel der Grund für einen Fehlschlag. */}
          {run.message && run.status !== 'success' && <Note kind={run.status === 'canceled' ? 'info' : 'bad'}>{run.message}</Note>}
          {/* Ergebnis je Projekt. */}
          {run.items.length > 0 && (
            <ul className="items">
              {run.items.map((i, n) => <li key={n}><Badge status={i.status} /> <b>{i.name}</b>{i.target && ` ${t('auf', 'on')} ${i.target}`}{i.message && <small>{i.message}</small>}</li>)}
            </ul>
          )}
          {/* Protokollzeilen, Warnungen und Fehler farbig. */}
          <h3>{t('Protokoll', 'Log')}</h3>
          <ol className="log">
            {data.logs.map(l => <li key={l.seq} className={l.level}><time>{new Date(l.time).toLocaleTimeString()}</time><span>{l.text}</span></li>)}
          </ol>
        </>}
      </div>
      <Actions>
        {active && <Button look="danger" busy={busy} onClick={() => act(async () => { await api.post(`/runs/${id}/cancel`); await reload() })}>{t('Abbrechen', 'Cancel')}</Button>}
        <Button onClick={onClose}>{t('Schließen', 'Close')}</Button>
      </Actions>
    </Dialog>
  )
}

/** Fängt Fehler einer einzelnen Seite ab, damit das Menü benutzbar bleibt. */
export class Boundary extends Component<{ children: ReactNode }, { error?: Error }> {
  state: { error?: Error } = {}
  static getDerivedStateFromError(error: Error) { return { error } }
  render() {
    if (!this.state.error) return this.props.children
    return <Note kind="bad">{t('Diese Seite konnte nicht angezeigt werden. Bitte neu laden. Technische Meldung:', 'This page could not be shown. Please reload. Technical message:')} {this.state.error.message}</Note>
  }
}
