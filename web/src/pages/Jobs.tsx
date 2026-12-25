import { useState } from 'react'
import { api, date, getLang, projectName, t, useApi, type Job, type Project, type Retention, type Run, type Target } from '../api'
import { Actions, ALL, Button, Check, Choice, Confirm, Dialog, Empty, Field, Head, Loading, modeOptions, Parts, partsText, Problem, useAction, useShell } from '../ui'
import { Mounts } from './Projects'

// --- schedule ---

type Rhythm = 'none' | 'hourly' | 'daily' | 'weekly' | 'monthly' | 'custom'
interface Plan { rhythm: Rhythm; time: string; day: number; cron: string }

/** Reads the simple schedules back; anything else is shown as expert input. */
export function parseCron(cron: string): Plan {
  const plan: Plan = { rhythm: 'none', time: '03:00', day: 1, cron }
  if (!cron) return plan
  const m = /^(\d+) (\d+|\*) (\d+|\*) \* (\d|\*)$/.exec(cron)
  if (!m) return { ...plan, rhythm: 'custom' }
  const [, min, hour, dom, dow] = m
  if (hour === '*') return dom === '*' && dow === '*' ? { ...plan, rhythm: 'hourly', time: `00:${min.padStart(2, '0')}` } : { ...plan, rhythm: 'custom' }
  const time = `${hour.padStart(2, '0')}:${min.padStart(2, '0')}`
  if (dom === '*' && dow === '*') return { ...plan, rhythm: 'daily', time }
  if (dom === '*') return { ...plan, rhythm: 'weekly', time, day: Number(dow) }
  if (dow === '*') return { ...plan, rhythm: 'monthly', time, day: Number(dom) }
  return { ...plan, rhythm: 'custom' }
}

export function toCron(p: Plan): string {
  const [h, m] = p.time.split(':').map(Number)
  switch (p.rhythm) {
    case 'none': return ''
    case 'hourly': return `${m || 0} * * * *`
    case 'daily': return `${m} ${h} * * *`
    case 'weekly': return `${m} ${h} * * ${p.day}`
    case 'monthly': return `${m} ${h} ${p.day} * *`
    default: return p.cron
  }
}

const weekday = (d: number) => new Date(2024, 0, 7 + d).toLocaleDateString(getLang() === 'en' ? 'en-GB' : 'de-DE', { weekday: 'long' })

export function cronText(cron: string): string {
  const p = parseCron(cron)
  switch (p.rhythm) {
    case 'none': return t('Nur von Hand', 'Only by hand')
    case 'hourly': return t('Jede Stunde', 'Every hour')
    case 'daily': return t(`Täglich um ${p.time}`, `Daily at ${p.time}`)
    case 'weekly': return t(`Jeden ${weekday(p.day)} um ${p.time}`, `Every ${weekday(p.day)} at ${p.time}`)
    case 'monthly': return t(`Am ${p.day}. jeden Monats um ${p.time}`, `On day ${p.day} of every month at ${p.time}`)
    default: return `Cron ${cron}`
  }
}

export function Schedule({ value, onChange, none, label }: { value: string; onChange: (cron: string) => void; none: string; label: string }) {
  const [plan, setPlan] = useState(() => parseCron(value))
  const set = (p: Partial<Plan>) => {
    const next = { ...plan, ...p }
    if (p.rhythm === 'custom') next.cron = toCron(plan) || '0 3 * * *'
    if (p.rhythm === 'weekly') next.day = 0
    if (p.rhythm === 'monthly') next.day = 1
    setPlan(next)
    onChange(toCron(next))
  }
  return (
    <div className="schedule">
      <Field label={label}>
        <select value={plan.rhythm} onChange={e => set({ rhythm: e.target.value as Rhythm })}>
          <option value="none">{none}</option>
          <option value="hourly">{t('Stündlich', 'Hourly')}</option>
          <option value="daily">{t('Täglich', 'Daily')}</option>
          <option value="weekly">{t('Wöchentlich', 'Weekly')}</option>
          <option value="monthly">{t('Monatlich', 'Monthly')}</option>
          <option value="custom">{t('Eigener Cron-Ausdruck', 'Own cron expression')}</option>
        </select>
      </Field>
      {plan.rhythm === 'weekly' && <Field label={t('Wochentag', 'Weekday')}>
        <select value={plan.day} onChange={e => set({ day: Number(e.target.value) })}>{[1, 2, 3, 4, 5, 6, 0].map(d => <option key={d} value={d}>{weekday(d)}</option>)}</select>
      </Field>}
      {plan.rhythm === 'monthly' && <Field label={t('Tag', 'Day')}><input type="number" min={1} max={28} value={plan.day} onChange={e => set({ day: Math.min(28, Math.max(1, Number(e.target.value))) })} /></Field>}
      {['daily', 'weekly', 'monthly'].includes(plan.rhythm) && <Field label={t('Uhrzeit', 'Time')}><input type="time" required value={plan.time} onChange={e => e.target.value && set({ time: e.target.value })} /></Field>}
      {plan.rhythm === 'custom' && <Field label={t('Minute Stunde Tag Monat Wochentag', 'Minute hour day month weekday')}><input value={plan.cron} onChange={e => set({ cron: e.target.value })} /></Field>}
    </div>
  )
}

// --- retention ---

const keepNames = (): [keyof Retention, string][] => [
  ['last', t('Letzte', 'Last')], ['daily', t('Tage', 'Days')], ['weekly', t('Wochen', 'Weeks')], ['monthly', t('Monate', 'Months')], ['yearly', t('Jahre', 'Years')],
]
const keepText = (r: Retention) => {
  const parts = keepNames().filter(([k]) => r[k] > 0).map(([k, n]) => (k === 'last' ? t(`letzte ${r[k]}`, `last ${r[k]}`) : `${r[k]} ${n}`))
  return parts.length ? parts.join(', ') : t('Alle behalten', 'Keep everything')
}

// --- editor ---

const fresh = (targets: Target[]): Job => ({
  id: '', name: '', enabled: true, allProjects: true, allSelection: ALL, projects: [], targets: targets.slice(0, 1).map(x => x.id),
  cron: '0 3 * * *', mode: 'stop', retention: { last: 0, daily: 7, weekly: 4, monthly: 6, yearly: 0 },
})

function Editor({ job, targets, onClose, onSaved }: { job: Job; targets: Target[]; onClose: () => void; onSaved: () => void }) {
  const projects = useApi<Project[]>('/projects')
  const [j, setJ] = useState(job)
  const set = (p: Partial<Job>) => setJ({ ...j, ...p })
  const { busy, error, act } = useAction()
  const save = () => act(async () => {
    await (j.id ? api.put(`/jobs/${j.id}`, j) : api.post('/jobs', j))
    onSaved()
    onClose()
  }, t('Aufgabe gespeichert', 'Job saved'))
  const missing = j.projects.filter(p => projects.data && !projects.data.some(x => x.id === p.id))
  return (
    <Dialog wide title={j.id ? t('Aufgabe bearbeiten', 'Edit job') : t('Neue Aufgabe', 'New job')} onClose={onClose}>
      <div className="body">
        <Field label={t('Name', 'Name')}><input autoFocus value={j.name} placeholder={t('Nächtliches Backup', 'Nightly backup')} onChange={e => set({ name: e.target.value })} /></Field>
        <Choice label={t('Projekte', 'Projects')} value={j.allProjects ? 'all' : 'some'} onChange={v => set({ allProjects: v === 'all' })} options={[
          { value: 'all', label: t('Alle Projekte', 'All projects'), hint: t('Neue Projekte sind automatisch dabei.', 'New projects are included automatically.') },
          { value: 'some', label: t('Nur ausgewählte', 'Only selected ones') },
        ]} />
        {j.allProjects
          ? <Parts value={j.allSelection} onChange={allSelection => set({ allSelection })} />
          : !projects.data ? <Loading error={projects.error} /> : (
            <ul className="picks">
              {projects.data.map(p => {
                const chosen = j.projects.find(x => x.id === p.id)
                const put = (selection: typeof ALL) => set({ projects: j.projects.map(x => (x.id === p.id ? { ...x, selection } : x)) })
                return (
                  <li key={p.id}>
                    <Check label={p.name} hint={chosen && partsText(chosen.selection)} checked={!!chosen}
                      onChange={v => set({ projects: v ? [...j.projects, { id: p.id, selection: ALL }] : j.projects.filter(x => x.id !== p.id) })} />
                    {chosen && <details><summary>{t('Teile auswählen', 'Choose parts')}</summary><Parts value={chosen.selection} onChange={put} /><Mounts mounts={p.mounts} value={chosen.selection} onChange={put} /></details>}
                  </li>
                )
              })}
              {missing.map(p => (
                <li key={p.id}><Check label={projectName(p.id)} hint={t('Gibt es auf dieser NAS gerade nicht', 'Does not exist on this NAS right now')} checked onChange={() => set({ projects: j.projects.filter(x => x.id !== p.id) })} /></li>
              ))}
            </ul>
          )}
        <fieldset className="choice">
          <legend>{t('Ziele', 'Targets')}</legend>
          {targets.map(x => <Check key={x.id} label={x.name} checked={j.targets.includes(x.id)} onChange={v => set({ targets: v ? [...j.targets, x.id] : j.targets.filter(i => i !== x.id) })} />)}
          {j.targets.length > 1 && <p className="muted">{t('Die Container stehen nur während des ersten Ziels. Die weiteren erhalten eine Kopie.', 'Containers are only halted for the first target. The others receive a copy.')}</p>}
        </fieldset>
        <Schedule label={t('Zeitplan', 'Schedule')} value={j.cron} onChange={cron => set({ cron })} none={t('Nur von Hand', 'Only by hand')} />
        <Choice label={t('Container während des Lesens', 'Containers while reading')} value={j.mode} onChange={mode => set({ mode })} options={modeOptions()} />
        <fieldset className="choice keep">
          <legend>{t('Aufbewahren', 'Keep')}</legend>
          <div>{keepNames().map(([k, n]) => <Field key={k} label={n}><input type="number" min={0} max={999} value={j.retention[k]} onChange={e => set({ retention: { ...j.retention, [k]: Math.max(0, Number(e.target.value)) } })} /></Field>)}</div>
          <p className="muted">{t('Ältere Snapshots dieser Aufgabe werden nach jedem Lauf gelöscht. Überall 0 behält alles.', 'Older snapshots of this job are deleted after every run. 0 everywhere keeps everything.')}</p>
        </fieldset>
        <Check label={t('Zeitplan aktiv', 'Schedule active')} checked={j.enabled} onChange={enabled => set({ enabled })} />
        <Problem text={error} />
      </div>
      <Actions><Button onClick={onClose}>{t('Schließen', 'Close')}</Button><Button look="main" busy={busy} onClick={save}>{t('Aufgabe speichern', 'Save job')}</Button></Actions>
    </Dialog>
  )
}

export default function Jobs({ targets }: { targets?: Target[] }) {
  const { data, error, reload } = useApi<Job[]>('/jobs', 20000)
  const { watch, say } = useShell()
  const [edit, setEdit] = useState<Job>()
  const [remove, setRemove] = useState<Job>()
  if (!data || !targets) return <Loading error={error} />
  const create = <Button look="main" disabled={!targets.length} onClick={() => setEdit(fresh(targets))}>{t('Neue Aufgabe', 'New job')}</Button>
  const names = (j: Job) => j.targets.map(id => targets.find(x => x.id === id)?.name ?? '?').join(', ')
  return (
    <>
      <Head title={t('Aufgaben', 'Jobs')}>{data.length > 0 && create}</Head>
      <Problem text={error} />
      {data.length === 0 && (targets.length
        ? <Empty title={t('Noch keine Aufgabe', 'No job yet')} text={t('Eine Aufgabe legt fest, was wann wohin gesichert wird.', 'A job defines what is backed up, when and where to.')}>{create}</Empty>
        : <Empty title={t('Zuerst ein Ziel anlegen', 'Create a target first')} text={t('Eine Aufgabe braucht einen Ort für die Backups.', 'A job needs a place for its backups.')}><a className="button main" href="#/targets/new">{t('Ziel anlegen', 'Create target')}</a></Empty>)}
      <ul className="list">
        {data.map(j => (
          <li key={j.id}>
            <div className="grow">
              <b>{j.name}</b>
              <p className="facts">
                <span>{j.enabled ? cronText(j.cron) : t('Zeitplan aus', 'Schedule off')}</span>
                <span>{j.allProjects ? `${t('Alle Projekte', 'All projects')} (${partsText(j.allSelection)})` : j.projects.map(p => projectName(p.id)).join(', ')}</span>
                <span>{t('auf', 'to')} {names(j)}</span>
                <span>{keepText(j.retention)}</span>
                {j.nextRun && <span>{t('Nächster Lauf', 'Next run')} {date(j.nextRun)}</span>}
              </p>
            </div>
            <Button look="quiet" onClick={() => setRemove(j)}>{t('Löschen', 'Delete')}</Button>
            <Button onClick={() => setEdit(j)}>{t('Bearbeiten', 'Edit')}</Button>
            <Button onClick={() => api.post<Run>(`/jobs/${j.id}/run`).then(watch, e => say(e.message, true))}>{t('Jetzt sichern', 'Back up now')}</Button>
          </li>
        ))}
      </ul>
      {edit && <Editor job={edit} targets={targets} onClose={() => setEdit(undefined)} onSaved={reload} />}
      {remove && <Confirm title={t('Aufgabe löschen?', 'Delete job?')} action={t('Aufgabe löschen', 'Delete job')} onClose={() => setRemove(undefined)}
        text={t(`„${remove.name}“ läuft danach nicht mehr. Vorhandene Snapshots bleiben erhalten.`, `“${remove.name}” will no longer run. Existing snapshots are kept.`)}
        onYes={async () => { await api.del(`/jobs/${remove.id}`); await reload() }} />}
    </>
  )
}
