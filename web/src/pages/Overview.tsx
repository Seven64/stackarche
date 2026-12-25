// Startseite: Welche Projekte sind gesichert, was läuft gerade und was kommt als Nächstes?
import { ago, bytes, date, kindName, t, useApi, type Job, type Project, type Run, type Target, type TargetSnapshots } from '../api'
import { Badge, Button, Head, Icon, Loading, Note, Progress, useShell } from '../ui'

// Zustand eines Projekts: frisch gesichert, veraltet, ohne Backup oder unbekannt.
type Freshness = 'fresh' | 'old' | 'none' | 'unknown'

// Ein Projekt mit dem Zeitpunkt seines letzten Backups.
interface Cargo { project: Project; last?: string; state: Freshness }

/** Ordnet jedem Projekt das Alter seines neuesten normalen Snapshots zu. */
export function loadCargo(projects: Project[], snaps: TargetSnapshots[] | undefined): Cargo[] {
  return projects.map(project => {
    // Snapshots noch nicht geladen.
    if (!snaps) return { project, state: 'unknown' }
    // Zeitpunkte aus allen Zielen sammeln. Sicherheits-Snapshots zählen nicht.
    const times = snaps.flatMap(s => s.list.filter(x => x.projectId === project.id && !x.safety).map(x => x.time)).sort()
    const last = times.at(-1)
    // Kein Snapshot gefunden. War ein Ziel nicht erreichbar, weiß man es nicht sicher.
    if (!last) return { project, state: snaps.some(s => s.error) ? 'unknown' : 'none' }
    // Die Grenze liegt bei 8 Tagen, also mit einem Tag Spielraum gegenüber der Anzeige „7 Tage“.
    return { project, last, state: Date.now() - new Date(last).getTime() < 8 * 86400_000 ? 'fresh' : 'old' }
  })
}

// Reihenfolge in der Tabelle: Probleme zuerst.
const order: Freshness[] = ['none', 'old', 'unknown', 'fresh']

// Zustand als Symbol und Text.
export function State({ state }: { state: Freshness }) {
  const [icon, text] = ({
    fresh: ['check', t('gesichert', 'backed up')], old: ['warning', t('älter als 7 Tage', 'older than 7 days')],
    none: ['error', t('kein Backup', 'no backup')], unknown: ['unknown', t('unbekannt', 'unknown')],
  } as const)[state]
  return <span className={`state ${state}`}><Icon name={icon} />{text}</span>
}

/** Alle Projekte. Was Aufmerksamkeit braucht, steht oben. */
function Standing({ cargo }: { cargo: Cargo[] }) {
  if (cargo.length === 0) return <p className="lead">{t('Keine Container auf dieser NAS gefunden', 'No containers found on this NAS')}</p>
  // Zählen und sortieren, bei gleichem Zustand nach Namen.
  const secured = cargo.filter(c => c.state === 'fresh').length
  const sorted = [...cargo].sort((a, b) => order.indexOf(a.state) - order.indexOf(b.state) || a.project.name.localeCompare(b.project.name))
  return (
    <>
      {/* Überschrift mit der Zahl der gesicherten Projekte, darunter die Tabelle. */}
      <div>
        <p className="lead">{t(`${secured} von ${cargo.length} Projekten sind gesichert`, `${secured} of ${cargo.length} projects are backed up`)}</p>
        <p className="muted">{t('Gesichert heißt: Das neueste Backup ist höchstens 7 Tage alt.', 'Backed up means: the newest backup is at most 7 days old.')}</p>
      </div>
      <table className="table standing">
        <thead><tr><th>{t('Projekt', 'Project')}</th><th>{t('Zustand', 'State')}</th><th>{t('Letztes Backup', 'Last backup')}</th><th className="number extra">{t('Container', 'Containers')}</th></tr></thead>
        <tbody>
          {/* Je Projekt eine Zeile mit Link, Zustand, letztem Backup und Anzahl der Container. */}
          {sorted.map(({ project: p, last, state }) => (
            <tr key={p.id}>
              <td><a href={`#/projects/${encodeURIComponent(p.id)}`}>{p.name}</a></td>
              <td><State state={state} /></td>
              <td title={last && date(last)}>{last ? ago(last) : '–'}</td>
              <td className="number extra">{p.containers.length}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </>
  )
}

// Starthilfe: erscheint nur, solange noch kein Ziel eingerichtet ist. Später stehen beide Funktionen auf der
// Seite „Ziele“.
function Welcome() {
  return (
    <section className="welcome">
      <h2>{t('Wohin sollen die Backups?', 'Where should the backups go?')}</h2>
      <div>
        {/* Weg 1: neu anfangen. */}
        <a href="#/targets/new"><Icon name="add" /><span>
          <b>{t('Neues Backup einrichten', 'Set up a new backup')}</b>
          <small>{t('Festplatte, Freigabe oder Server auswählen', 'Choose a disk, share or server')}</small>
        </span></a>
        {/* Weg 2: ein vorhandenes Backup wieder benutzen. */}
        <a href="#/targets/connect"><Icon name="link" /><span>
          <b>{t('Vorhandenes Backup verbinden', 'Connect an existing backup')}</b>
          <small>{t('Nach einer Neuinstallation oder auf einer anderen NAS', 'After a new installation or on another NAS')}</small>
        </span></a>
      </div>
    </section>
  )
}

// Die Seite selbst.
export default function Overview({ snaps, targets, runs }: { snaps?: TargetSnapshots[]; targets?: Target[]; runs?: Run[] }) {
  const { watch } = useShell()
  // Projekte alle 20 Sekunden, Aufgaben alle 30 Sekunden aktualisieren.
  const projects = useApi<Project[]>('/projects', 20000)
  const jobs = useApi<Job[]>('/jobs', 30000)
  if (!projects.data || !targets) return <Loading error={projects.error} />
  // Wartende und laufende Vorgänge.
  const active = runs?.filter(r => r.status === 'queued' || r.status === 'running') ?? []
  // Geplante Aufgaben, die nächste zuerst.
  const next = jobs.data?.filter(j => j.nextRun).sort((a, b) => a.nextRun!.localeCompare(b.nextRun!)) ?? []
  return (
    <>
      <Head title={t('Übersicht', 'Overview')}>
        {/* Vollwiederherstellung gibt es erst, wenn ein Ziel da ist. */}
        {targets.length > 0 && <a className="button" href="#/snapshots/full">{t('Vollwiederherstellung', 'Full restore')}</a>}
      </Head>
      {targets.length === 0 && <Welcome />}
      {/* Ziele, die gerade nicht erreichbar sind. */}
      {snaps?.filter(s => s.error).map(s => <Note key={s.target.id} kind="warn"><b>{s.target.name}</b>: {s.error}</Note>)}
      {/* Laufende Vorgänge mit Fortschritt, ein Klick öffnet das Protokoll. */}
      {active.map(r => (
        <button type="button" key={r.id} className="live" onClick={() => watch(r)}>
          <b>{kindName(r.kind)}: {r.title}</b>
          <Progress run={r} />
        </button>
      ))}
      <Standing cargo={loadCargo(projects.data, targets.length ? snaps : [])} />
      {/* Unten zwei Spalten: die nächsten fünf Aufgaben und die letzten fünf Läufe. */}
      <div className="columns">
        <section>
          <h2>{t('Als Nächstes', 'Coming up')}</h2>
          {next.length === 0
            ? <p className="muted">{t('Kein Zeitplan aktiv.', 'No schedule is active.')} <a href="#/jobs">{t('Aufgabe anlegen', 'Create a job')}</a></p>
            : <ul className="rows">{next.slice(0, 5).map(j => <li key={j.id}><a href="#/jobs">{j.name}</a><span>{date(j.nextRun!)}</span></li>)}</ul>}
        </section>
        {/* Die letzten fünf beendeten Läufe. */}
        <section>
          <h2>{t('Zuletzt', 'Recently')}</h2>
          {!runs?.length
            ? <p className="muted">{t('Noch nichts passiert.', 'Nothing has happened yet.')}</p>
            : <ul className="rows">
              {runs.filter(r => !active.includes(r)).slice(0, 5).map(r => (
                <li key={r.id}>
                  <Button look="quiet" onClick={() => watch(r)}>{kindName(r.kind)}: {r.title}</Button>
                  <span title={r.bytesAdded ? bytes(r.bytesAdded) : undefined}>{ago(r.createdAt)} <Badge status={r.status} /></span>
                </li>
              ))}
            </ul>}
        </section>
      </div>
    </>
  )
}
