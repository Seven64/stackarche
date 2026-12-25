// Seite „Ziele“: Orte für Backups anlegen, verbinden, prüfen und das Notfallblatt herunterladen.
import { useEffect, useState } from 'react'
import { api, count, date, t, targetPlace, targetTypeName, type Run, type Target, type TargetSnapshots, type TargetType } from '../api'
import { Actions, Button, Confirm, Dialog, Empty, Field, Head, Loading, Note, Problem, useAction, useShell } from '../ui'
import { cronText, Schedule } from './Jobs'

// Reihenfolge der Arten in der Auswahl.
const types: TargetType[] = ['usb', 'local', 'smb', 'webdav', 'sftp']

// Erklärung zu jeder Art.
const hint = (k: TargetType) => ({
  usb: t('Die Platte muss angeschlossen sein. StackArche erkennt sie später wieder und schreibt nie auf eine andere.', 'The disk must be connected. StackArche recognises it later and never writes to another one.'),
  local: t('Schützt vor versehentlichem Löschen, aber nicht vor einem Defekt der NAS. Besser zusätzlich ein zweites Ziel nutzen.', 'Protects against accidental deletion, but not against a broken NAS. Better use a second target as well.'),
  smb: t('Für eine andere QNAP, eine Fritzbox mit USB-Platte oder einen Windows-PC.', 'For another QNAP, a Fritzbox with a USB disk or a Windows PC.'),
  webdav: t('Für Nextcloud und andere WebDAV-Server.', 'For Nextcloud and other WebDAV servers.'),
  sftp: t('Für eine andere QNAP mit aktiviertem SSH/SFTP oder einen Linux-Server.', 'For another QNAP with SSH/SFTP enabled or a Linux server.'),
}[k])

// Vorgeschlagener Ordner je Art.
const start: Record<TargetType, string> = {
  usb: '/share/external/DEV3301_1/stackarche', local: '/share/Backup/stackarche', smb: 'stackarche', webdav: 'stackarche', sftp: '/share/Backup/stackarche',
}

// Erzeugt ein sicheres Backup-Passwort aus fünf Gruppen mit je fünf Zeichen. Leicht verwechselbare Zeichen
// wie 0 und O fehlen.
function password(): string {
  const chars = 'abcdefghijkmnpqrstuvwxyzACDEFGHJKLMNPQRSTUVWXYZ2345679'
  // Zufallszahlen am oberen Rand werden verworfen, damit jedes Zeichen gleich wahrscheinlich ist.
  const pick = (max: number) => {
    const limit = 256 - (256 % max)
    for (;;) { const [n] = crypto.getRandomValues(new Uint8Array(1)); if (n < limit) return n % max }
  }
  return Array.from({ length: 5 }, () => Array.from({ length: 5 }, () => chars[pick(chars.length)]).join('')).join('-')
}

/** Fragt nach dem Anmeldepasswort und gibt dann das Notfallblatt heraus. */
function Sheet({ target, onClose }: { target: Target; onClose: () => void }) {
  const [pw, setPw] = useState('')
  const { busy, error, act } = useAction()
  // Blatt laden und dem Browser als Datei zum Herunterladen geben.
  const load = () => act(async () => {
    const html = await api.text(`/targets/${target.id}/emergency`, { password: pw })
    const url = URL.createObjectURL(new Blob([html], { type: 'text/html' }))
    const a = document.createElement('a')
    a.href = url
    // Dateiname ohne Sonderzeichen.
    a.download = `StackArche-${t('Notfallblatt', 'emergency-sheet')}-${target.name.replace(/[^\p{L}\p{N}_-]+/gu, '_')}.html`
    a.click()
    URL.revokeObjectURL(url)
    onClose()
  }, t('Notfallblatt heruntergeladen', 'Emergency sheet downloaded'))
  return (
    <Dialog title={t('Notfallblatt herunterladen', 'Download emergency sheet')} onClose={onClose}>
      <form onSubmit={e => { e.preventDefault(); void load() }}>
        <div className="body">
          {/* Warnung: Ohne Backup-Passwort sind die Backups nicht lesbar. */}
          <Note kind="warn">{t('Auf dem Blatt stehen Ort und Backup-Passwort. Bitte ausdrucken oder im Passwort-Manager ablegen, nicht auf der NAS. Ohne das Passwort sind die Backups nicht lesbar.', 'The sheet shows location and backup password. Please print it or keep it in a password manager, not on the NAS. Without the password the backups cannot be read.')}</Note>
          <Field label={t('Dein StackArche-Anmeldepasswort', 'Your StackArche login password')}><input type="password" autoFocus autoComplete="current-password" value={pw} onChange={e => setPw(e.target.value)} /></Field>
          <Problem text={error} />
        </div>
        <Actions><Button onClick={onClose}>{t('Später', 'Later')}</Button><Button look="main" type="submit" busy={busy}>{t('Notfallblatt herunterladen', 'Download emergency sheet')}</Button></Actions>
      </form>
    </Dialog>
  )
}

// Fenster zum Anlegen, Bearbeiten oder Verbinden eines Ziels. connect bedeutet: Dort liegt schon ein Backup.
function Editor({ target, connect, onClose, onSaved }: { target?: Target; connect: boolean; onClose: () => void; onSaved: (x: Target) => void }) {
  // Vorgaben für ein neues Ziel. Beim Verbinden bleibt das Passwort leer, weil es schon feststeht.
  const [x, setX] = useState<Target>(() => target ?? {
    id: '', name: '', type: 'usb', path: start.usb, checkCron: '0 4 * * 0', lastCheckOk: false, repoPassword: connect ? '' : password(),
  })
  // Der Port ist getrennt, damit das Feld leer sein darf.
  const [port, setPort] = useState(target?.port ? String(target.port) : '')
  const { busy, error, act } = useAction()
  const set = (p: Partial<Target>) => setX({ ...x, ...p })
  // Kurzform für ein Textfeld.
  const text = (k: keyof Target, label: string, more: { hint?: string; placeholder?: string; type?: string } = {}) => (
    <Field label={label} hint={more.hint}><input type={more.type ?? 'text'} autoComplete="off" spellCheck={false} placeholder={more.placeholder} value={(x[k] as string) ?? ''} onChange={e => set({ [k]: e.target.value })} /></Field>
  )
  // Beim Bearbeiten bleiben leere Passwortfelder unverändert.
  const keep = target ? t('Leer lassen, um es nicht zu ändern', 'Leave empty to keep it') : undefined
  // create erlaubt dem Server, ein neues Backup anzulegen. Beim Verbinden und Bearbeiten ist das aus.
  const save = () => act(async () => {
    const body = { create: !connect && !target, target: { ...x, port: Number(port) || 0 } }
    onSaved(await (target ? api.put<Target>(`/targets/${target.id}`, body) : api.post<Target>('/targets', body)))
  }, target || connect ? t('Ziel verbunden', 'Target connected') : t('Ziel angelegt', 'Target created'))
  const title = target ? t('Ziel bearbeiten', 'Edit target') : connect ? t('Vorhandenes Backup verbinden', 'Connect an existing backup') : t('Neues Ziel', 'New target')
  return (
    <Dialog title={title} onClose={onClose}>
      <form onSubmit={e => { e.preventDefault(); void save() }}>
        <div className="body">
          {/* Die Art lässt sich nur beim Anlegen wählen. */}
          {!target && <Field label={t('Art', 'Type')} hint={hint(x.type)}>
            <select value={x.type} onChange={e => { const type = e.target.value as TargetType; set({ type, path: start[type] }) }}>{types.map(k => <option key={k} value={k}>{targetTypeName(k)}</option>)}</select>
          </Field>}
          {text('name', t('Name', 'Name'), { placeholder: t('USB-Platte im Büro', 'USB disk in the office') })}
          {/* Felder je nach Art: Server und Port, Freigabe, Adresse, Ordner, Zugangsdaten. */}
          {(x.type === 'smb' || x.type === 'sftp') && <div className="pair">
            {text('host', t('Server (IP-Adresse)', 'Server (IP address)'), { placeholder: '192.168.178.1' })}
            <Field label="Port"><input inputMode="numeric" value={port} placeholder={x.type === 'smb' ? '445' : '22'} onChange={e => setPort(e.target.value.replace(/\D/g, ''))} /></Field>
          </div>}
          {x.type === 'smb' && text('share', t('Freigabe', 'Share'), { placeholder: 'Backup', hint: t('Bei einer Fritzbox meist „fritz.nas“', 'For a Fritzbox usually “fritz.nas”') })}
          {x.type === 'webdav' && text('url', t('Adresse', 'Address'), { placeholder: 'https://cloud.example.org/remote.php/dav/files/name' })}
          {text('path', x.type === 'local' || x.type === 'usb' ? t('Ordner auf der NAS', 'Folder on the NAS') : t('Ordner am Ziel', 'Folder at the target'), x.type === 'usb' ? { hint: t('Externe Platten liegen auf einer QNAP unter /share/external/', 'On a QNAP, external disks are under /share/external/') } : {})}
          {x.type !== 'local' && x.type !== 'usb' && <>
            {text('user', t('Benutzer', 'User'))}
            {text('password', t('Passwort', 'Password'), { type: 'password', hint: keep })}
          </>}
          {x.type === 'smb' && text('domain', t('Domäne (meist leer)', 'Domain (usually empty)'))}
          {x.type === 'sftp' && <Field label={t('Privater Schlüssel statt Passwort (optional)', 'Private key instead of password (optional)')} hint={target?.hasKey ? keep : undefined}><textarea rows={3} spellCheck={false} value={x.privateKey ?? ''} onChange={e => set({ privateKey: e.target.value })} /></Field>}
          {/* Beim Anlegen ist das Backup-Passwort sichtbar, damit man es notieren kann. */}
          <Field label={t('Backup-Passwort', 'Backup password')} hint={target ? keep : connect ? t('Steht auf dem Notfallblatt', 'Shown on the emergency sheet') : t('Damit sind alle Backups verschlüsselt. Es steht auch auf dem Notfallblatt.', 'All backups are encrypted with it. It is also on the emergency sheet.')}>
            <input type={target || connect ? 'password' : 'text'} autoComplete="off" spellCheck={false} value={x.repoPassword ?? ''} onChange={e => set({ repoPassword: e.target.value })} />
          </Field>
          {/* Regelmäßige Prüfung der Backups. */}
          <Schedule label={t('Backups auf Fehler prüfen', 'Check backups for errors')} value={x.checkCron} onChange={checkCron => set({ checkCron })} none={t('Nicht regelmäßig', 'Not regularly')} />
          <Problem text={error} />
        </div>
        <Actions><Button onClick={onClose}>{t('Schließen', 'Close')}</Button><Button look="main" type="submit" busy={busy}>{target ? t('Ziel speichern', 'Save target') : connect ? t('Backup verbinden', 'Connect backup') : t('Ziel anlegen', 'Create target')}</Button></Actions>
      </form>
    </Dialog>
  )
}

/** Nach dem Verbinden: die alten Aufgaben zurückholen und weiter zur Wiederherstellung. */
function Connected({ target, onClose, reload }: { target: Target; onClose: () => void; reload: () => void }) {
  const [done, setDone] = useState<{ jobs: number; targets: number }>()
  const { busy, error, act } = useAction()
  return (
    <Dialog title={t('Backup verbunden', 'Backup connected')} onClose={onClose}>
      <div className="body">
        {/* Was im Backup liegt und was übernommen wurde. */}
        <p>{t('Alle Snapshots sind wieder da. Im Backup liegen auch die Aufgaben, Ziele und Einstellungen von StackArche.', 'All snapshots are available again. The backup also holds the jobs, targets and settings of StackArche.')}</p>
        {done && <Note kind="good">{t(`${count(done.jobs, 'Aufgabe', 'Aufgaben')} und ${count(done.targets, 'weiteres Ziel', 'weitere Ziele')} übernommen. Zeitpläne sind wieder aktiv.`, `${count(done.jobs, 'job', 'jobs')} and ${count(done.targets, 'more target', 'more targets')} taken over. Schedules are active again.`)}</Note>}
        <Problem text={error} />
      </div>
      <Actions>
        <Button onClick={onClose}>{t('Schließen', 'Close')}</Button>
        {/* Einstellungen übernehmen, nur einmal möglich. */}
        {!done && <Button busy={busy} onClick={() => act(async () => { setDone(await api.post(`/targets/${target.id}/import`)); reload() })}>{t('Einstellungen übernehmen', 'Take over settings')}</Button>}
        <a className="button main" href="#/snapshots/full" onClick={onClose}>{t('Weiter zur Vollwiederherstellung', 'Continue to full restore')}</a>
      </Actions>
    </Dialog>
  )
}

// Die Seite selbst.
export default function Targets({ targets, snaps, action, reload }: { targets?: Target[]; snaps?: TargetSnapshots[]; action?: string; reload: () => void }) {
  const { watch, say } = useShell()
  // Welches Fenster gerade offen ist: bearbeiten, Notfallblatt, verbunden oder entfernen. busy ist das Ziel,
  // an dem gerade gearbeitet wird.
  const [edit, setEdit] = useState<{ target?: Target; connect: boolean }>()
  const [sheet, setSheet] = useState<Target>()
  const [connected, setConnected] = useState<Target>()
  const [remove, setRemove] = useState<Target>()
  const [busy, setBusy] = useState('')
  // Adressen wie #/targets/new öffnen das passende Fenster sofort.
  useEffect(() => { if (action === 'new' || action === 'connect') setEdit({ connect: action === 'connect' }) }, [action])
  if (!targets) return <Loading />
  // Fenster schließen und die Adresse zurücksetzen.
  const close = () => { setEdit(undefined); if (action) location.hash = '#/targets' }
  // Kurze Aktion mit Erfolgs- oder Fehlermeldung am Rand.
  const quick = async (id: string, fn: () => Promise<unknown>, done: string) => {
    setBusy(id)
    try { await fn(); say(done) } catch (e) { say((e as Error).message, true) } finally { setBusy('') }
  }
  return (
    <>
      <Head title={t('Ziele', 'Targets')}>
        <Button onClick={() => setEdit({ connect: true })}>{t('Vorhandenes verbinden', 'Connect existing')}</Button>
        <Button look="main" onClick={() => setEdit({ connect: false })}>{t('Neues Ziel', 'New target')}</Button>
      </Head>
      {targets.length === 0 && <Empty title={t('Noch kein Ziel', 'No target yet')} text={t('Am besten eine USB-Festplatte und zusätzlich einen Ort außerhalb dieser NAS.', 'Best is a USB disk plus a place outside this NAS.')} />}
      <ul className="list">
        {targets.map(x => {
          // Snapshots dieses Ziels für die Anzeige der Anzahl.
          const s = snaps?.find(v => v.target.id === x.id)
          return (
            <li key={x.id}>
              {/* Name, Art, Ort, Anzahl der Snapshots und letzte Prüfung. */}
              <div className="grow">
                <b>{x.name}</b>
                <p className="facts">
                  <span>{targetTypeName(x.type)}</span>
                  <code>{targetPlace(x)}</code>
                  {s && !s.error && <span>{count(s.list.length, t('Snapshot', 'snapshot'), t('Snapshots', 'snapshots'))}</span>}
                  <span>{t('Prüfung', 'Check')}: {x.checkCron ? cronText(x.checkCron) : t('aus', 'off')}{x.lastCheckAt && `, ${t('zuletzt', 'last')} ${date(x.lastCheckAt)} ${x.lastCheckOk ? t('in Ordnung', 'fine') : t('mit Fehler', 'with error')}`}</span>
                </p>
                {x.fingerprint && <small className="muted">{t('Server-Schlüssel', 'Server key')} {x.fingerprint}</small>}
                {s?.error && <Note kind="warn">{s.error}</Note>}
              </div>
              {/* Seltener gebrauchte Aktionen im Menü „Mehr“. */}
              <details className="menu">
                <summary className="button quiet">{t('Mehr', 'More')}</summary>
                <div>
                  <Button look="quiet" onClick={() => setEdit({ target: x, connect: false })}>{t('Bearbeiten', 'Edit')}</Button>
                  <Button look="quiet" onClick={() => api.post<Run>(`/targets/${x.id}/check`).then(watch, e => say(e.message, true))}>{t('Backups jetzt prüfen', 'Check backups now')}</Button>
                  <Button look="quiet" onClick={() => quick(x.id, () => api.post(`/targets/${x.id}/unlock`), t('Sperre aufgehoben', 'Lock removed'))}>{t('Sperre aufheben', 'Remove lock')}</Button>
                  <Button look="quiet" onClick={() => setRemove(x)}>{t('Entfernen', 'Remove')}</Button>
                </div>
              </details>
              <Button busy={busy === x.id} onClick={() => quick(x.id, () => api.post(`/targets/${x.id}/test`), t('Verbindung in Ordnung', 'Connection is fine'))}>{t('Verbindung testen', 'Test connection')}</Button>
              <Button onClick={() => setSheet(x)}>{t('Notfallblatt', 'Emergency sheet')}</Button>
            </li>
          )
        })}
      </ul>
      {/* Nach dem Anlegen folgt das Notfallblatt, nach dem Verbinden die Frage nach den alten
          Einstellungen. */}
      {edit && <Editor {...edit} onClose={close} onSaved={x => { const { target, connect } = edit; close(); reload(); if (!target) { if (connect) setConnected(x); else setSheet(x) } }} />}
      {sheet && <Sheet target={sheet} onClose={() => setSheet(undefined)} />}
      {connected && <Connected target={connected} onClose={() => setConnected(undefined)} reload={reload} />}
      {/* Entfernen löscht nur den Eintrag in StackArche, nicht die Backups. */}
      {remove && <Confirm title={t('Ziel entfernen?', 'Remove target?')} action={t('Ziel entfernen', 'Remove target')} onClose={() => setRemove(undefined)}
        text={t(`StackArche vergisst „${remove.name}“. Die Backups dort bleiben liegen und lassen sich mit dem Backup-Passwort wieder verbinden.`, `StackArche forgets “${remove.name}”. The backups stay there and can be connected again with the backup password.`)}
        onYes={async () => { await api.del(`/targets/${remove.id}`); reload() }} />}
    </>
  )
}
