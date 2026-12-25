// Seite „Snapshots“: gesicherte Stände ansehen, einzelne Dateien holen und wiederherstellen.
import { useMemo, useState } from 'react'
import { ago, api, bytes, count, date, projectName, t, useApi, type Entry, type Manifest, type PathMapping, type Preview, type PreviewItem, type Run, type Snapshot, type Target } from '../api'
import { Actions, Button, Check, Choice, Confirm, Dialog, Empty, Field, Head, Loading, Note, Problem, useAction, useShell } from '../ui'

// --- Vorschau ---

// Namen für die Arten von Änderungen.
const kinds = (k: string) => ({
  container: t('Container', 'Container'), volume: 'Volume', folder: t('Ordner', 'Folder'), file: t('Datei', 'File'), network: t('Netzwerk', 'Network'),
  image: 'Image', config: t('Compose-Dateien', 'Compose files'), database: t('Datenbank', 'Database'),
}[k] ?? k)
// Was mit jedem Teil passiert.
const actions = (a: PreviewItem['action']) => ({
  create: t('wird angelegt', 'is created'), replace: t('wird ersetzt', 'is replaced'), overwrite: t('wird überschrieben', 'is overwritten'),
  keep: t('bleibt', 'stays'), blocked: t('nicht möglich', 'not possible'),
}[a])

// Tabelle aller Änderungen, darüber die Hinweise.
function PreviewList({ preview }: { preview: Preview }) {
  return (
    <>
      {preview.warnings?.map((w, i) => <Note key={i} kind="warn">{w}</Note>)}
      <table className="preview">
        <tbody>
          {preview.items.map((i, n) => (
            <tr key={n} className={i.action}><td>{kinds(i.kind)}</td><td><code>{i.name}</code>{i.note && <small>{i.note}</small>}</td><td>{actions(i.action)}</td></tr>
          ))}
        </tbody>
      </table>
    </>
  )
}

// Eingabe für umgeleitete Ordner, nötig bei anderen Laufwerken.
function PathMap({ value, onChange }: { value: PathMapping[]; onChange: (v: PathMapping[]) => void }) {
  return (
    <details className="more" open={value.length > 0}>
      <summary>{t('Ordner an anderer Stelle ablegen', 'Put folders in another place')}</summary>
      <p className="muted">{t('Nötig, wenn diese NAS andere Laufwerke hat, zum Beispiel /share/CACHEDEV1_DATA → /share/CACHEDEV2_DATA. Gilt auch für alle Unterordner.', 'Needed when this NAS has other volumes, for example /share/CACHEDEV1_DATA → /share/CACHEDEV2_DATA. Applies to all subfolders too.')}</p>
      {/* Je Zuordnung ein Paar aus altem und neuem Pfad. */}
      {value.map((m, i) => (
        <div className="pair even" key={i}>
          <Field label={t('Bisher', 'Before')}><input spellCheck={false} value={m.from} onChange={e => onChange(value.map((x, n) => (n === i ? { ...x, from: e.target.value } : x)))} /></Field>
          <Field label={t('Neu', 'New')}><input spellCheck={false} value={m.to} onChange={e => onChange(value.map((x, n) => (n === i ? { ...x, to: e.target.value } : x)))} /></Field>
          <Button look="quiet" onClick={() => onChange(value.filter((_, n) => n !== i))}>{t('Entfernen', 'Remove')}</Button>
        </div>
      ))}
      <Button onClick={() => onChange([...value, { from: '', to: '' }])}>{t('Zuordnung hinzufügen', 'Add mapping')}</Button>
    </details>
  )
}

// Leere Zeilen nicht mitschicken.
const filled = (m: PathMapping[]) => m.filter(x => x.from || x.to)

// --- Ein Projekt ---

// Fenster zum Wiederherstellen. Zuerst wird die Beschreibung des Snapshots geladen.
function RestoreDialog({ target, snap, onClose }: { target: Target; snap: Snapshot; onClose: () => void }) {
  const manifest = useApi<Manifest>(`/targets/${target.id}/snapshots/${snap.id}/manifest`)
  return (
    <Dialog wide title={t(`${projectName(snap.projectId)} wiederherstellen`, `Restore ${projectName(snap.projectId)}`)} onClose={onClose}>
      {manifest.data ? <RestoreForm target={target} snap={snap} m={manifest.data} onClose={onClose} /> : <div className="body"><Loading error={manifest.error} /></div>}
    </Dialog>
  )
}

// Das Formular darin: Was, wohin, Vorschau, los.
function RestoreForm({ target, snap, m, onClose }: { target: Target; snap: Snapshot; m: Manifest; onClose: () => void }) {
  const { watch } = useShell()
  const data = m.data ?? []
  // Vorgabe: alles, was im Backup ist. Der Datenbank-Export bleibt aus, weil die Daten selbst zurückkommen.
  const [parts, setParts] = useState({ containers: true, images: m.selection.images, data: data.length > 0, config: !!m.files?.length, dumps: false })
  // Abgewählte Ordner, Ort, neuer Name, umgeleitete Ordner, Sicherheits-Snapshot, danach starten.
  const [skip, setSkip] = useState<string[]>([])
  const [place, setPlace] = useState<'old' | 'new'>('old')
  const [newName, setNewName] = useState(`${m.project.toLowerCase().replace(/[^a-z0-9_-]/g, '-')}-test`)
  const [pathMap, setPathMap] = useState<PathMapping[]>([])
  const [safety, setSafety] = useState(true)
  const [start, setStart] = useState(true)
  // Ist eine Vorschau geladen, wird sie statt des Formulars gezeigt.
  const [preview, setPreview] = useState<Preview>()
  const { busy, error, act } = useAction()
  const change = (p: Partial<typeof parts>) => setParts({ ...parts, ...p })
  // Übrig gebliebene Ordner. Ist nichts abgewählt, geht eine leere Liste an den Server, das heißt „alle“.
  const keys = data.map(d => d.key).filter(k => !skip.includes(k))
  // Anfrage, die sowohl für die Vorschau als auch für den Start benutzt wird. So passiert genau das, was die
  // Vorschau zeigt.
  const request = {
    target: target.id, snapshot: snap.id, ...parts, data: parts.data && keys.length > 0, dataKeys: skip.length ? keys : [],
    newName: place === 'new' ? newName : '', pathMap: filled(pathMap), safety: safety && place === 'old', start,
  }
  // Zweiter Schritt: Vorschau mit Warnung vor dem Überschreiben.
  if (preview) return (
    <>
      <div className="body">
        <p>{t(`Stand vom ${date(snap.time)}. Das passiert auf dieser NAS:`, `State of ${date(snap.time)}. This happens on this NAS:`)}</p>
        <PreviewList preview={preview} />
        {preview.items.some(i => i.action === 'overwrite') && <Note kind="warn">{t('Überschriebene Ordner und Volumes sind danach exakt wie im Backup. Neuere und zusätzliche Dateien darin gehen verloren.', 'Overwritten folders and volumes are exactly as in the backup afterwards. Newer and additional files in them are lost.')}{request.safety && ' ' + t('Vorher wird ein Sicherheits-Snapshot erstellt.', 'A safety snapshot is created first.')}</Note>}
        <Problem text={error} />
      </div>
      <Actions>
        <Button onClick={() => setPreview(undefined)}>{t('Zurück', 'Back')}</Button>
        <Button look="main" busy={busy} disabled={preview.blocked} onClick={() => act(async () => { const run = await api.post<Run>('/restore', request); onClose(); watch(run) })}>{t('Wiederherstellen', 'Restore')}</Button>
      </Actions>
    </>
  )
  // Erster Schritt: Auswahl.
  return (
    <>
      <div className="body">
        <p className="facts"><span>{date(snap.time)}</span><span>{snap.host}</span>{snap.size > 0 && <span>{bytes(snap.size)}</span>}</p>
        {/* Was? Teile, die nicht im Backup sind, sind gesperrt. */}
        <fieldset className="choice">
          <legend>{t('Was?', 'What?')}</legend>
          <Check label={t('Container', 'Containers')} hint={m.containers?.map(c => c.name).join(', ')} checked={parts.containers} onChange={containers => change({ containers })} />
          <Check label="Images" hint={m.selection.images ? t('Mit allen Änderungen im Container', 'With all changes inside containers') : t('Nicht im Backup, werden bei Bedarf heruntergeladen', 'Not in the backup, downloaded if needed')} disabled={!m.selection.images} checked={parts.images} onChange={images => change({ images })} />
          <Check label={t('Compose-Dateien', 'Compose files')} hint={m.files?.map(f => f.dir).join(', ') || t('Nicht im Backup', 'Not in the backup')} disabled={!m.files?.length} checked={parts.config} onChange={config => change({ config })} />
          <Check label={t('Daten', 'Data')} hint={data.length ? undefined : t('Nicht im Backup', 'Not in the backup')} disabled={!data.length} checked={parts.data} onChange={v => change({ data: v })} />
          {parts.data && <div className="nested">{data.map(d => <Check key={d.key} label={<code>{d.source}</code>} checked={!skip.includes(d.key)} onChange={v => setSkip(v ? skip.filter(k => k !== d.key) : [...skip, d.key])} />)}</div>}
          {!!m.dumps?.length && <Check label={t('Datenbank aus dem Export einspielen', 'Import database from the export')} hint={t('Nur nötig, wenn die Daten allein nicht funktionieren', 'Only needed if the data alone does not work')} checked={parts.dumps} onChange={dumps => change({ dumps })} />}
        </fieldset>
        {/* Wohin? Alter Ort oder neuer Name daneben. */}
        <Choice label={t('Wohin?', 'Where to?')} value={place} onChange={setPlace} options={[
          { value: 'old', label: t('An den alten Ort', 'To the original place'), hint: t('Ersetzt das Projekt, falls es noch da ist', 'Replaces the project if it still exists') },
          { value: 'new', label: t('Unter neuem Namen daneben', 'Next to it under a new name'), hint: t('Das Original bleibt unberührt. Freie Ports werden automatisch gewählt.', 'The original stays untouched. Free ports are chosen automatically.') },
        ]} />
        {place === 'new' && <Field label={t('Neuer Name', 'New name')}><input value={newName} onChange={e => setNewName(e.target.value)} /></Field>}
        <PathMap value={pathMap} onChange={setPathMap} />
        {/* Ein Sicherheits-Snapshot ist nur am alten Ort sinnvoll. */}
        {place === 'old' && <Check label={t('Vorher Sicherheits-Snapshot erstellen', 'Create a safety snapshot first')} hint={t('Damit lässt sich der jetzige Stand zurückholen', 'So the current state can be brought back')} checked={safety} onChange={setSafety} />}
        {parts.containers && <Check label={t('Container danach starten', 'Start containers afterwards')} checked={start} onChange={setStart} />}
        <Problem text={error} />
      </div>
      <Actions><Button onClick={onClose}>{t('Schließen', 'Close')}</Button><Button look="main" busy={busy} onClick={() => act(async () => setPreview(await api.post<Preview>('/restore/preview', request)))}>{t('Vorschau zeigen', 'Show preview')}</Button></Actions>
    </>
  )
}

// --- Dateien ---

// Fenster zum Durchsuchen eines Snapshots.
function Files({ target, snap, onClose }: { target: Target; snap: Snapshot; onClose: () => void }) {
  const base = `/targets/${target.id}/snapshots/${snap.id}`
  // Aktueller Ordner und der Eintrag, der zurückgelegt werden soll.
  const [path, setPath] = useState('/backup')
  const [back, setBack] = useState<Entry>()
  const { watch } = useShell()
  const manifest = useApi<Manifest>(`${base}/manifest`)
  const { data, error } = useApi<Entry[]>(`${base}/browse?path=${encodeURIComponent(path)}`)
  // Verständliche Namen statt der Ordnernamen im Snapshot.
  const label = (p: string) => {
    const name = p.slice(p.lastIndexOf('/') + 1)
    if (p === '/backup/data') return t('Daten', 'Data')
    if (p === '/backup/meta') return t('Konfiguration und Images', 'Configuration and images')
    return manifest.data?.data?.find(d => p === `/backup/data/${d.key}`)?.source ?? name
  }
  // Pfad als Kette anklickbarer Ordner.
  const crumbs = path.split('/').slice(2).map((_, i, a) => '/backup/' + a.slice(0, i + 1).join('/'))
  return (
    <Dialog wide title={t(`Dateien in ${projectName(snap.projectId)}`, `Files in ${projectName(snap.projectId)}`)} onClose={onClose}>
      <div className="body">
        {/* Pfad zum Anklicken. */}
        <nav className="crumbs" aria-label={t('Ordner', 'Folder')}>
          <button type="button" onClick={() => setPath('/backup')}>{t('Snapshot', 'Snapshot')} {date(snap.time)}</button>
          {crumbs.map(c => <button type="button" key={c} onClick={() => setPath(c)}>{label(c)}</button>)}
        </nav>
        {!data ? <Loading error={error} /> : data.length === 0 ? <p className="muted">{t('Dieser Ordner ist leer.', 'This folder is empty.')}</p> : (
          <ul className="rows files">
            {data.map(e => (
              <li key={e.path}>
                {/* Ordner öffnen, Dateien mit Größe anzeigen. */}
                {e.type === 'dir' ? <button type="button" className="folder" onClick={() => setPath(e.path)}>{label(e.path)}</button> : <span>{e.name} <small>{e.type === 'file' ? bytes(e.size) : e.type}</small></span>}
                <span>
                  {/* Zurücklegen geht nur für Dateien aus Volumes und Ordnern. */}
                  {/^\/backup\/data\/[^/]+\/content\/./.test(e.path) && <Button look="quiet" onClick={() => setBack(e)}>{t('Zurücklegen', 'Put back')}</Button>}
                  {/* Herunterladen, Ordner als tar-Archiv. */}
                  {(e.type === 'dir' || e.type === 'file') && <a className="button quiet" download href={`/api${base}/download?path=${encodeURIComponent(e.path)}${e.type === 'dir' ? '&dir=1' : ''}`}>{t('Herunterladen', 'Download')}</a>}
                </span>
              </li>
            ))}
          </ul>
        )}
      </div>
      {/* Rückfrage, weil etwas überschrieben wird. */}
      {back && <Confirm title={t('An den alten Ort zurücklegen?', 'Put back to the original place?')} action={t('Zurücklegen', 'Put back')} onClose={() => setBack(undefined)}
        text={t(`„${back.name}“ wird auf der NAS mit dem Stand aus dem Backup überschrieben. Container, die darauf zugreifen, stehen währenddessen kurz.`, `“${back.name}” on the NAS is overwritten with the state from the backup. Containers using it are stopped briefly.`)}
        onYes={async () => { const run = await api.post<Run>('/restore/path', { target: target.id, snapshot: snap.id, path: back.path }); onClose(); watch(run) }} />}
    </Dialog>
  )
}

// --- Alles ---

// Fenster „Vollwiederherstellung“ für viele Projekte auf einmal.
function FullRestore({ targets, onClose }: { targets: Target[]; onClose: () => void }) {
  const { watch } = useShell()
  // Gewähltes Ziel und dessen Snapshots, nach Projekt geordnet und ohne Sicherheits-Snapshots.
  const [targetId, setTargetId] = useState(targets[0]?.id)
  const { data, error } = useApi<Snapshot[]>(targetId ? `/targets/${targetId}/snapshots` : null)
  const groups = useMemo(() => byProject(data?.filter(s => !s.safety) ?? []), [data])
  const [chosen, setChosen] = useState<Record<string, string>>({}) // '' bedeutet: auslassen
  const [pathMap, setPathMap] = useState<PathMapping[]>([])
  const [safety, setSafety] = useState(true)
  const [start, setStart] = useState(true)
  const [preview, setPreview] = useState<Preview[]>()
  const action = useAction()
  // Je Projekt gilt der gewählte Stand, sonst der neueste.
  const items = groups.map(([project, list]) => ({ project, snapshot: chosen[project] ?? list[0].id })).filter(i => i.snapshot)
  const request = { target: targetId, items, pathMap: filled(pathMap), safety, start }
  // Anzahl der Projekte, die so nicht möglich sind.
  const blocked = preview?.filter(p => p.blocked).length ?? 0
  return (
    <Dialog wide title={t('Vollwiederherstellung', 'Full restore')} onClose={onClose}>
      <div className="body">
        {/* Zweiter Schritt: Vorschau je Projekt, unmögliche sind aufgeklappt. */}
        {preview ? <>
          <p>{t('Das passiert auf dieser NAS. Schlägt ein Projekt fehl, laufen die übrigen weiter.', 'This happens on this NAS. If one project fails, the others go on.')}</p>
          {preview.map(p => (
            <details key={p.project} className="more" open={p.blocked}>
              <summary><b>{projectName(p.project)}</b> {p.blocked ? <span className="bad-text">{t('nicht möglich', 'not possible')}</span> : count(p.items.length, t('Änderung', 'change'), t('Änderungen', 'changes'))}</summary>
              <PreviewList preview={p} />
            </details>
          ))}
          {blocked > 0 && <Note kind="bad">{t(`${blocked === 1 ? '1 Projekt kann' : `${blocked} Projekte können`} so nicht wiederhergestellt werden. Bitte zurückgehen und Ordner zuordnen oder die Projekte auslassen.`, `${count(blocked, 'project', 'projects')} cannot be restored like this. Please go back and map folders or skip the projects.`)}</Note>}
        </> : <>
          <p>{t('Holt alle Projekte mit Containern, Images, Daten und Compose-Dateien in einem Durchgang zurück.', 'Brings back all projects with containers, images, data and compose files in one go.')}</p>
          {/* Erster Schritt: Ziel, Stand je Projekt und Optionen. */}
          {targets.length > 1 && <Field label={t('Aus welchem Ziel?', 'From which target?')}><select value={targetId} onChange={e => { setTargetId(e.target.value); setChosen({}) }}>{targets.map(x => <option key={x.id} value={x.id}>{x.name}</option>)}</select></Field>}
          {!data ? <Loading error={error} /> : groups.length === 0 ? <Note>{t('In diesem Ziel liegen noch keine Snapshots.', 'There are no snapshots in this target yet.')}</Note> : (
            <ul className="rows">
              {/* Je Projekt den Stand wählen oder es auslassen. */}
              {groups.map(([project, list]) => (
                <li key={project}><b>{projectName(project)}</b>
                  <select aria-label={t(`Stand für ${projectName(project)}`, `State for ${projectName(project)}`)} value={chosen[project] ?? list[0].id} onChange={e => setChosen({ ...chosen, [project]: e.target.value })}>
                    {list.map((s, i) => <option key={s.id} value={s.id}>{date(s.time)}{i === 0 ? ` (${t('neuester', 'latest')})` : ''}</option>)}
                    <option value="">{t('Auslassen', 'Skip')}</option>
                  </select>
                </li>
              ))}
            </ul>
          )}
          {/* Umgeleitete Ordner, Sicherheits-Snapshots und Start danach. */}
          <PathMap value={pathMap} onChange={setPathMap} />
          <Check label={t('Vorhandene Projekte vorher sichern', 'Back up existing projects first')} hint={t('Sicherheits-Snapshot für alles, was überschrieben wird', 'Safety snapshot of everything that is overwritten')} checked={safety} onChange={setSafety} />
          <Check label={t('Container danach starten', 'Start containers afterwards')} checked={start} onChange={setStart} />
        </>}
        <Problem text={action.error} />
      </div>
      <Actions>
        <Button onClick={() => (preview ? setPreview(undefined) : onClose())}>{preview ? t('Zurück', 'Back') : t('Schließen', 'Close')}</Button>
        {/* Starten geht erst nach der Vorschau und nur, wenn nichts blockiert ist. */}
        {preview
          ? <Button look="main" busy={action.busy} disabled={blocked > 0} onClick={() => action.act(async () => { const run = await api.post<Run>('/restore/full', request); onClose(); watch(run) })}>{t(`${count(items.length, 'Projekt', 'Projekte')} wiederherstellen`, `Restore ${count(items.length, 'project', 'projects')}`)}</Button>
          : <Button look="main" busy={action.busy} disabled={items.length === 0} onClick={() => action.act(async () => setPreview(await api.post<Preview[]>('/restore/full/preview', request)))}>{t('Vorschau zeigen', 'Show preview')}</Button>}
      </Actions>
    </Dialog>
  )
}

// Snapshots nach Projekt ordnen, Projekte nach Namen sortieren.
function byProject(list: Snapshot[]): [string, Snapshot[]][] {
  const map = new Map<string, Snapshot[]>()
  for (const s of list) map.set(s.projectId, [...(map.get(s.projectId) ?? []), s])
  return [...map].sort((a, b) => projectName(a[0]).localeCompare(projectName(b[0])))
}

// Die Seite selbst.
export default function Snapshots({ targets, action }: { targets?: Target[]; action?: string }) {
  const { stamp, watch } = useShell()
  // Ohne Auswahl gilt das erste Ziel. stamp lädt die Liste nach jedem Lauf neu.
  const [chosen, setChosen] = useState<string>()
  const id = chosen ?? targets?.[0]?.id
  const { data, error } = useApi<Snapshot[]>(id ? `/targets/${id}/snapshots?v=${encodeURIComponent(stamp)}` : null)
  // Snapshot, für den gerade ein Fenster offen ist.
  const [restore, setRestore] = useState<Snapshot>()
  const [files, setFiles] = useState<Snapshot>()
  const [remove, setRemove] = useState<Snapshot>()
  if (!targets) return <Loading />
  const target = targets.find(x => x.id === id)
  return (
    <>
      <Head title={t('Snapshots', 'Snapshots')}>
        {targets.length > 1 && <select aria-label={t('Ziel', 'Target')} value={id} onChange={e => setChosen(e.target.value)}>{targets.map(x => <option key={x.id} value={x.id}>{x.name}</option>)}</select>}
        {targets.length > 0 && <a className="button main" href="#/snapshots/full">{t('Vollwiederherstellung', 'Full restore')}</a>}
      </Head>
      {/* Kein Ziel, noch am Laden, keine Snapshots oder die Liste. */}
      {!target ? <Empty title={t('Noch kein Ziel', 'No target yet')} text={t('Snapshots erscheinen hier, sobald ein Ziel eingerichtet oder ein vorhandenes Backup verbunden ist.', 'Snapshots appear here once a target is set up or an existing backup is connected.')}><a className="button main" href="#/targets">{t('Zu den Zielen', 'Go to targets')}</a></Empty>
        : !data ? <Loading error={error} />
          : data.length === 0 ? <Empty title={t('Noch keine Snapshots', 'No snapshots yet')} text={t('Nach dem ersten Backup erscheinen sie hier.', 'They appear here after the first backup.')}><a className="button main" href="#/projects">{t('Projekt sichern', 'Back up a project')}</a></Empty>
            : byProject(data).map(([project, list]) => (
              <section key={project} className="group">
                <h2>{projectName(project)}</h2>
                <ul className="rows snaps">
                  {/* Je Snapshot: Zeitpunkt, Größe und die drei Aktionen. */}
                  {list.map(s => (
                    <li key={s.id}>
                      <span><b>{date(s.time)}</b> <small>{ago(s.time)}{s.size > 0 && `, ${bytes(s.size)}`}{s.safety && `, ${t('Sicherheits-Snapshot', 'safety snapshot')}`}</small></span>
                      <span>
                        <Button look="quiet" onClick={() => setRemove(s)}>{t('Löschen', 'Delete')}</Button>
                        <Button look="quiet" onClick={() => setFiles(s)}>{t('Dateien', 'Files')}</Button>
                        <Button onClick={() => setRestore(s)}>{t('Wiederherstellen', 'Restore')}</Button>
                      </span>
                    </li>
                  ))}
                </ul>
              </section>
            ))}
      {/* Die zugehörigen Fenster. */}
      {target && restore && <RestoreDialog target={target} snap={restore} onClose={() => setRestore(undefined)} />}
      {target && files && <Files target={target} snap={files} onClose={() => setFiles(undefined)} />}
      {target && remove && <Confirm title={t('Snapshot löschen?', 'Delete snapshot?')} action={t('Snapshot löschen', 'Delete snapshot')} onClose={() => setRemove(undefined)}
        text={t(`Der Stand von ${projectName(remove.projectId)} vom ${date(remove.time)} ist danach endgültig weg.`, `The state of ${projectName(remove.projectId)} of ${date(remove.time)} is gone for good afterwards.`)}
        onYes={async () => { watch(await api.post<Run>(`/targets/${target.id}/snapshots/delete`, { ids: [remove.id] })) }} />}
      {/* Die Adresse #/snapshots/full öffnet die Vollwiederherstellung. */}
      {action === 'full' && targets.length > 0 && <FullRestore targets={targets} onClose={() => { location.hash = '#/snapshots' }} />}
    </>
  )
}
