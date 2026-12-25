import { ago, bytes, date, kindName, t, useApi, type Job, type Project, type Run, type Target, type TargetSnapshots } from '../api'
import { Badge, Button, Head, Icon, Loading, Note, Progress, useShell } from '../ui'

type Freshness = 'fresh' | 'old' | 'none' | 'unknown'

interface Cargo { project: Project; last?: string; state: Freshness }

/** Pairs every project with the age of its newest regular snapshot. */
export function loadCargo(projects: Project[], snaps: TargetSnapshots[] | undefined): Cargo[] {
  return projects.map(project => {
    if (!snaps) return { project, state: 'unknown' }
    const times = snaps.flatMap(s => s.list.filter(x => x.projectId === project.id && !x.safety).map(x => x.time)).sort()
    const last = times.at(-1)
    if (!last) return { project, state: snaps.some(s => s.error) ? 'unknown' : 'none' }
    return { project, last, state: Date.now() - new Date(last).getTime() < 8 * 86400_000 ? 'fresh' : 'old' }
  })
}

const order: Freshness[] = ['none', 'old', 'unknown', 'fresh']

export function State({ state }: { state: Freshness }) {
  const [icon, text] = ({
    fresh: ['check', t('gesichert', 'backed up')], old: ['warning', t('älter als 7 Tage', 'older than 7 days')],
    none: ['error', t('kein Backup', 'no backup')], unknown: ['unknown', t('unbekannt', 'unknown')],
  } as const)[state]
  return <span className={`state ${state}`}><Icon name={icon} />{text}</span>
}

/** All projects, those that need attention first. */
function Standing({ cargo }: { cargo: Cargo[] }) {
  if (cargo.length === 0) return <p className="lead">{t('Keine Container auf dieser NAS gefunden', 'No containers found on this NAS')}</p>
  const secured = cargo.filter(c => c.state === 'fresh').length
  const sorted = [...cargo].sort((a, b) => order.indexOf(a.state) - order.indexOf(b.state) || a.project.name.localeCompare(b.project.name))
  return (
    <>
      <div>
        <p className="lead">{t(`${secured} von ${cargo.length} Projekten sind gesichert`, `${secured} of ${cargo.length} projects are backed up`)}</p>
        <p className="muted">{t('Gesichert heißt: Das neueste Backup ist höchstens 7 Tage alt.', 'Backed up means: the newest backup is at most 7 days old.')}</p>
      </div>
      <table className="table standing">
        <thead><tr><th>{t('Projekt', 'Project')}</th><th>{t('Zustand', 'State')}</th><th>{t('Letztes Backup', 'Last backup')}</th><th className="number extra">{t('Container', 'Containers')}</th></tr></thead>
        <tbody>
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

function Welcome() {
  return (
    <section className="welcome">
      <h2>{t('Wohin sollen die Backups?', 'Where should the backups go?')}</h2>
      <div>
        <a href="#/targets/new"><Icon name="add" /><span>
          <b>{t('Neues Backup einrichten', 'Set up a new backup')}</b>
          <small>{t('Festplatte, Freigabe oder Server auswählen', 'Choose a disk, share or server')}</small>
        </span></a>
        <a href="#/targets/connect"><Icon name="link" /><span>
          <b>{t('Vorhandenes Backup verbinden', 'Connect an existing backup')}</b>
          <small>{t('Nach einer Neuinstallation oder auf einer anderen NAS', 'After a new installation or on another NAS')}</small>
        </span></a>
      </div>
    </section>
  )
}

export default function Overview({ snaps, targets, runs }: { snaps?: TargetSnapshots[]; targets?: Target[]; runs?: Run[] }) {
  const { watch } = useShell()
  const projects = useApi<Project[]>('/projects', 20000)
  const jobs = useApi<Job[]>('/jobs', 30000)
  if (!projects.data || !targets) return <Loading error={projects.error} />
  const active = runs?.filter(r => r.status === 'queued' || r.status === 'running') ?? []
  const next = jobs.data?.filter(j => j.nextRun).sort((a, b) => a.nextRun!.localeCompare(b.nextRun!)) ?? []
  return (
    <>
      <Head title={t('Übersicht', 'Overview')}>
        {targets.length > 0 && <a className="button" href="#/snapshots/full">{t('Vollwiederherstellung', 'Full restore')}</a>}
      </Head>
      {targets.length === 0 && <Welcome />}
      {snaps?.filter(s => s.error).map(s => <Note key={s.target.id} kind="warn"><b>{s.target.name}</b>: {s.error}</Note>)}
      {active.map(r => (
        <button type="button" key={r.id} className="live" onClick={() => watch(r)}>
          <b>{kindName(r.kind)}: {r.title}</b>
          <Progress run={r} />
        </button>
      ))}
      <Standing cargo={loadCargo(projects.data, targets.length ? snaps : [])} />
      <div className="columns">
        <section>
          <h2>{t('Als Nächstes', 'Coming up')}</h2>
          {next.length === 0
            ? <p className="muted">{t('Kein Zeitplan aktiv.', 'No schedule is active.')} <a href="#/jobs">{t('Aufgabe anlegen', 'Create a job')}</a></p>
            : <ul className="rows">{next.slice(0, 5).map(j => <li key={j.id}><a href="#/jobs">{j.name}</a><span>{date(j.nextRun!)}</span></li>)}</ul>}
        </section>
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
