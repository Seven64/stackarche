// Rahmen der Oberfläche: Anmeldung, Menü, Statusleiste und die Auswahl der Seite.
import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, getLang, kindName, setLang, t, useAllSnapshots, useApi, whenLoggedOut, type Run, type Status, type Target } from './api'
import { Boundary, Button, Field, Icon, Loading, Problem, RunDialog, ShellContext, useAction } from './ui'
// Die einzelnen Seiten.
import Overview from './pages/Overview'
import Projects from './pages/Projects'
import Jobs from './pages/Jobs'
import Snapshots from './pages/Snapshots'
import Targets from './pages/Targets'
import Settings, { Log } from './pages/Settings'

// Liest die aktuelle Seite aus der Adresse, zum Beispiel #/targets/new → „targets“ und „new“. Dadurch
// funktionieren auch die Zurück-Taste und Lesezeichen.
function useRoute() {
  const read = () => location.hash.replace(/^#\/?/, '').split('/').map(decodeURIComponent)
  const [route, setRoute] = useState(read)
  // Bei jeder Änderung der Adresse neu lesen.
  useEffect(() => {
    const on = () => setRoute(read())
    addEventListener('hashchange', on)
    return () => removeEventListener('hashchange', on)
  }, [])
  return route
}

// Die AGPL verlangt, dass veränderte Versionen hier auf ihren eigenen Quelltext verweisen.
export const source = 'https://github.com/Seven64/stackarche'

// Logo mit Namen: drei gestapelte Container in einem Schiffsrumpf.
function Logo() {
  return (
    <span className="logo">
      <svg width="1.35em" height="1.35em" viewBox="0 0 64 64" fill="currentColor" aria-hidden><path d="M21 6h22v9H21zM21 19h22v9H21zM21 32h22v9H21z" /><path fill="none" stroke="currentColor" strokeWidth="6" d="M10 26v8a22 22 0 0 0 44 0v-8" /></svg>
      StackArche
    </span>
  )
}

/** Ersteinrichtung und Anmeldung teilen sich ein Formular. */
function Entry({ setup, onDone, onLanguage }: { setup: boolean; onDone: () => void; onLanguage: (l: string) => void }) {
  // Eingaben merken. Bei der Einrichtung ist „admin“ vorgeschlagen.
  const [user, setUser] = useState(setup ? 'admin' : '')
  const [password, setPassword] = useState('')
  const [again, setAgain] = useState('')
  const { busy, error, act, setError } = useAction()
  // Absenden. Bei der Einrichtung müssen beide Passwörter übereinstimmen.
  const submit = async () => {
    if (setup && password !== again) { setError(t('Die beiden Passwörter sind verschieden', 'The two passwords are different')); return }
    if (await act(() => api.post(setup ? '/setup' : '/login', { user, password, language: getLang() }))) onDone()
  }
  return (
    <main className="entry">
      {/* Kopf mit Logo und Sprachumschalter. */}
      <div className="entry-top">
        <Logo />
        <Button look="quiet" onClick={() => onLanguage(getLang() === 'de' ? 'en' : 'de')}>{t('In English', 'Auf Deutsch')}</Button>
      </div>
      {/* Sobald etwas geändert wird, verschwindet eine alte Fehlermeldung. */}
      <form className="panel" onChange={() => setError('')} onSubmit={e => { e.preventDefault(); void submit() }}>
        <h1>{setup ? t('Zugang anlegen', 'Create access') : t('Anmelden', 'Log in')}</h1>
        {setup && <p>{t('Mit diesem Zugang steuerst du später alle Backups.', 'You will control all backups with this access.')}</p>}
        <Field label={t('Benutzername', 'User name')}><input autoFocus={!setup} autoComplete="username" required value={user} onChange={e => setUser(e.target.value)} /></Field>
        <Field label={t('Passwort', 'Password')} hint={setup ? t('Mindestens 10 Zeichen', 'At least 10 characters') : undefined}><input type="password" autoFocus={setup} autoComplete={setup ? 'new-password' : 'current-password'} minLength={setup ? 10 : undefined} required value={password} onChange={e => setPassword(e.target.value)} /></Field>
        {setup && <Field label={t('Passwort wiederholen', 'Repeat password')}><input type="password" autoComplete="new-password" required value={again} onChange={e => setAgain(e.target.value)} /></Field>}
        <Problem text={error} />
        <Button look="main" type="submit" busy={busy}>{setup ? t('Zugang anlegen', 'Create access') : t('Anmelden', 'Log in')}</Button>
      </form>
    </main>
  )
}

// Menü: Gruppen mit Seiten. Der erste Wert steht in der Adresse, der zweite ist sichtbar.
const pages = (): { group?: string; items: [string, string][] }[] => [
  { items: [['', t('Übersicht', 'Overview')]] },
  { group: t('Sichern', 'Back up'), items: [['projects', t('Projekte', 'Projects')], ['jobs', t('Aufgaben', 'Jobs')], ['targets', t('Ziele', 'Targets')]] },
  { group: t('Wiederherstellen', 'Restore'), items: [['snapshots', t('Snapshots', 'Snapshots')]] },
  { group: t('Verwaltung', 'Administration'), items: [['log', t('Protokoll', 'Log')], ['settings', t('Einstellungen', 'Settings')]] },
]

// Alles, was man nach der Anmeldung sieht.
function Main({ status, onLogout, onLanguage }: { status: Status; onLogout: () => void; onLanguage: (l: string) => void }) {
  // page ist die Seite, action ein Zusatz wie „new“.
  const [page = '', action] = useRoute()
  // Ziele einmal laden, Läufe alle 3 Sekunden.
  const targets = useApi<Target[]>('/targets')
  const runs = useApi<Run[]>('/runs', 3000)
  // Ändert sich, sobald ein Lauf geendet hat. Dann werden auch die Snapshot-Listen neu geladen.
  const stamp = useMemo(() => runs.data?.filter(r => r.finishedAt).map(r => r.id).slice(0, 3).join() ?? '', [runs.data])
  const snaps = useAllSnapshots(targets.data, stamp)
  // Kurze Meldung am Rand und der Lauf, dessen Fenster gerade offen ist.
  const [message, setMessage] = useState<{ text: string; bad: boolean; id: number }>()
  const [watching, setWatching] = useState<string>()
  const say = useCallback((text: string, bad = false) => setMessage({ text, bad, id: Date.now() }), [])
  const watch = useCallback((r: Run) => { setWatching(r.id); void runs.reload() }, [runs.reload])
  // Meldungen verschwinden von selbst: Fehler nach 12, andere nach 4 Sekunden.
  useEffect(() => {
    if (!message) return
    const id = setTimeout(() => setMessage(undefined), message.bad ? 12000 : 4000)
    return () => clearTimeout(id)
  }, [message])
  // Nach jedem Lauf die Ziele neu laden, denn eine Prüfung ändert sie.
  useEffect(() => { void targets.reload() }, [stamp])
  // Laufender Vorgang für die Statusleiste.
  const active = runs.data?.find(r => r.status === 'running')
  return (
    <ShellContext.Provider value={{ say, watch, stamp }}>
      <div className="shell">
        {/* Schmaler Farbstreifen ganz oben. */}
        <div className="strip" />
        {/* Kopfzeile mit Logo, Rechnername und „Abmelden“. */}
        <header className="titlebar">
          <Logo />
          <div className="host">{status.host && <><i /><span>{status.host.Name}</span></>}<Button look="quiet" onClick={onLogout}>{t('Abmelden', 'Log out')}</Button></div>
        </header>
        {/* Menü links. aria-current markiert die offene Seite. */}
        <nav className="tree" aria-label={t('Bereiche', 'Sections')}>
          {pages().map(({ group, items }) => (
            <div key={group ?? ''}>
              {group && <b>{group}</b>}
              <ul>{items.map(([key, name]) => <li key={key}><a href={`#/${key}`} aria-current={page === key ? 'page' : undefined}>{name}</a></li>)}</ul>
            </div>
          ))}
        </nav>
        {/* Arbeitsbereich: Es wird immer genau eine Seite angezeigt. */}
        <main className="work" key={page}><Boundary key={page}>
          <Problem text={targets.error || runs.error} />
          {page === '' && <Overview snaps={snaps} targets={targets.data} runs={runs.data} />}
          {page === 'projects' && <Projects snaps={snaps} targets={targets.data} open={action} />}
          {page === 'jobs' && <Jobs targets={targets.data} />}
          {page === 'snapshots' && <Snapshots targets={targets.data} action={action} />}
          {page === 'targets' && <Targets targets={targets.data} snaps={snaps} action={action} reload={targets.reload} />}
          {page === 'log' && <Log runs={runs.data} />}
          {page === 'settings' && <Settings status={status} onLanguage={onLanguage} />}
        </Boundary></main>
        {/* Statusleiste: laufender Vorgang oder „Bereit“, daneben die Versionen und der Quelltext. */}
        <footer className="statusbar">
          {active
            ? <button type="button" onClick={() => setWatching(active.id)}><span className="spinner" aria-hidden /><span>{kindName(active.kind)}: {active.title}{active.percent > 0 && `, ${Math.round(active.percent * 100)} %`}</span></button>
            : <span>{t('Bereit', 'Ready')}</span>}
          <p><span>StackArche {status.version}</span>{status.host && <span>Docker {status.host.ServerVersion}</span>}<span><a href={source} target="_blank" rel="noreferrer">{t('Quelltext', 'Source code')}</a></span></p>
        </footer>
      </div>
      {/* Fenster mit dem Protokoll eines Laufs. */}
      {watching && <RunDialog key={watching} id={watching} onClose={() => setWatching(undefined)} />}
      {/* Kurze Meldungen. role="status" lässt sie auch vorlesen. */}
      <div className="toasts" role="status">{message && <p key={message.id} className={message.bad ? 'bad' : ''}><Icon name={message.bad ? 'error' : 'check'} />{message.text}<button type="button" className="iconbutton" aria-label={t('Schließen', 'Close')} onClick={() => setMessage(undefined)}><Icon name="close" /></button></p>}</div>
    </ShellContext.Provider>
  )
}

// Einstieg: entscheidet zwischen Laden, Einrichtung, Anmeldung und Hauptansicht.
export default function App() {
  const [status, setStatus] = useState<Status>()
  const [error, setError] = useState('')
  // redraw zeichnet alles neu, nachdem die Sprache umgestellt wurde.
  const [, redraw] = useState(0)
  // Zustand vom Server holen. Vor der Einrichtung gilt weiter die Sprache des Browsers.
  const load = useCallback(async () => {
    try {
      const s = await api.get<Status>('/status')
      if (!s.setup) setLang(s.language)
      setStatus(s)
      setError('')
    } catch (e) {
      setError((e as Error).message)
    }
  }, [])
  // Einmal zu Beginn laden und wieder, sobald die Anmeldung abgelaufen ist.
  useEffect(() => { whenLoggedOut(() => void load()); void load() }, [load])
  // Sprache umstellen.
  const language = (l: string) => { setLang(l); redraw(n => n + 1) }
  // Noch keine Antwort: Ladeanzeige oder Fehler mit neuem Versuch.
  if (!status) return <main className="entry"><Loading error={error} />{error && <Button onClick={load}>{t('Noch einmal versuchen', 'Try again')}</Button>}</main>
  // Nicht angemeldet: Formular zeigen.
  if (!status.loggedIn) return <Entry key={String(status.setup)} setup={status.setup} onDone={load} onLanguage={language} />
  // key erzwingt einen frischen Aufbau, wenn sich die Sprache ändert.
  return <Main key={getLang()} status={status} onLogout={async () => { await api.post('/logout'); await load() }} onLanguage={language} />
}
