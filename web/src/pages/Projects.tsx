import { useEffect, useState } from 'react'
import { ago, api, t, useApi, type Project, type ProjectMount, type Run, type Selection, type Target, type TargetSnapshots } from '../api'
import { Actions, ALL, Button, Check, Choice, Dialog, Empty, Head, Loading, modeOptions, Parts, Problem, useAction, useShell } from '../ui'
import { loadCargo, State } from './Overview'

/** Chooses single volumes and folders. */
export function Mounts({ mounts, value, onChange }: { mounts: ProjectMount[]; value: Selection; onChange: (s: Selection) => void }) {
  const own = mounts.filter(m => !m.system)
  const skip = value.excludeMounts ?? []
  if (!value.data || own.length === 0) return null
  return (
    <fieldset className="choice">
      <legend>{t('Diese Daten sichern', 'Back up this data')}</legend>
      {own.map(m => (
        <Check key={m.key} label={<code>{m.source}</code>} hint={`${m.type === 'volume' ? 'Volume' : t('Ordner oder Datei', 'Folder or file')}, ${m.containers.join(', ')}`}
          checked={!skip.includes(m.key)}
          onChange={v => onChange({ ...value, excludeMounts: v ? skip.filter(k => k !== m.key) : [...skip, m.key] })} />
      ))}
    </fieldset>
  )
}

function BackupDialog({ project, targets, onClose }: { project: Project; targets: Target[]; onClose: () => void }) {
  const { watch } = useShell()
  const [selection, setSelection] = useState<Selection>(ALL)
  const [chosen, setChosen] = useState<string[]>(targets.slice(0, 1).map(x => x.id))
  const [mode, setMode] = useState('stop')
  const { busy, error, act } = useAction()
  const start = () => act(async () => {
    const run = await api.post<Run>('/backup', { name: project.name, mode, targets: chosen, projects: [{ id: project.id, selection }] })
    onClose()
    watch(run)
  })
  return (
    <Dialog title={t(`${project.name} sichern`, `Back up ${project.name}`)} onClose={onClose}>
      <div className="body">
        <Parts value={selection} onChange={setSelection} />
        <Mounts mounts={project.mounts} value={selection} onChange={setSelection} />
        <fieldset className="choice">
          <legend>{t('Ziel', 'Target')}</legend>
          {targets.map(x => <Check key={x.id} label={x.name} checked={chosen.includes(x.id)} onChange={v => setChosen(v ? [...chosen, x.id] : chosen.filter(i => i !== x.id))} />)}
        </fieldset>
        {selection.data && <Choice label={t('Container während des Lesens', 'Containers while reading')} value={mode} onChange={setMode} options={modeOptions()} />}
        <Problem text={error} />
      </div>
      <Actions>
        <Button onClick={onClose}>{t('Schließen', 'Close')}</Button>
        <Button look="main" busy={busy} onClick={start}>{t('Jetzt sichern', 'Back up now')}</Button>
      </Actions>
    </Dialog>
  )
}

export default function Projects({ snaps, targets, open }: { snaps?: TargetSnapshots[]; targets?: Target[]; open?: string }) {
  const { data, error } = useApi<Project[]>('/projects', 15000)
  const [backup, setBackup] = useState<Project>()
  useEffect(() => { if (open && data) document.getElementById(open)?.scrollIntoView({ block: 'center' }) }, [open, !data])
  if (!data) return <Loading error={error} />
  return (
    <>
      <Head title={t('Projekte', 'Projects')} />
      <Problem text={error} />
      {data.length === 0 && <Empty title={t('Keine Container gefunden', 'No containers found')} text={t('Sobald in Container Station etwas läuft, erscheint es hier.', 'As soon as something runs in Container Station, it appears here.')} />}
      <ul className="list">
        {loadCargo(data, targets?.length ? snaps : []).map(({ project: p, last, state }) => (
          <li key={p.id} id={p.id} className={open === p.id ? 'marked' : ''}>
            <details open={open === p.id}>
              <summary>
                <b>{p.name}</b>
                <span>{t(`${p.containers.length} Container`, p.containers.length === 1 ? '1 container' : `${p.containers.length} containers`)}</span>
                <State state={state} />
                {last && <span>{ago(last)}</span>}
              </summary>
              <div className="inside">
                <h3>{t('Container', 'Containers')}</h3>
                <ul className="rows">
                  {p.containers.map(c => <li key={c.id}><span><b>{c.name}</b> <code>{c.image}</code></span><span>{c.state === 'running' ? t('läuft', 'running') : c.state === 'exited' ? t('gestoppt', 'stopped') : c.state}</span></li>)}
                </ul>
                {p.mounts.some(m => !m.system) && <>
                  <h3>{t('Daten', 'Data')}</h3>
                  <ul className="rows">{p.mounts.filter(m => !m.system).map(m => <li key={m.key}><code>{m.source}</code><span>{m.type === 'volume' ? 'Volume' : t('Ordner', 'Folder')}</span></li>)}</ul>
                </>}
              </div>
            </details>
            <Button disabled={!targets?.length} title={targets?.length ? undefined : t('Zuerst ein Backup-Ziel anlegen', 'Create a backup target first')} onClick={() => setBackup(p)}>{t('Sichern', 'Back up')}</Button>
          </li>
        ))}
      </ul>
      {backup && targets && <BackupDialog project={backup} targets={targets} onClose={() => setBackup(undefined)} />}
    </>
  )
}
