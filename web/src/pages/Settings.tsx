// Zwei Seiten in einer Datei: „Protokoll“ und „Einstellungen“.
import { useEffect, useState } from 'react'
import { api, bytes, date, duration, kindName, t, useApi, type Run, type Settings as Values, type Status } from '../api'
import { Badge, Button, Choice, Empty, Field, Head, Loading, Problem, Progress, useAction, useShell } from '../ui'

// Seite „Protokoll“: alle Läufe, ein Klick öffnet die Einzelheiten.
export function Log({ runs }: { runs?: Run[] }) {
  const { watch } = useShell()
  if (!runs) return <Loading />
  return (
    <>
      <Head title={t('Protokoll', 'Log')} />
      {runs.length === 0 && <Empty title={t('Noch keine Einträge', 'No entries yet')} text={t('Jedes Backup und jede Wiederherstellung steht später hier.', 'Every backup and every restore will be listed here.')} />}
      <ul className="rows runs">
        {runs.map(r => (
          // Je Lauf: Überschrift, Zeitpunkt, Auslöser, Dauer, neue Datenmenge und Zustand.
          <li key={r.id}>
            <button type="button" onClick={() => watch(r)}>
              <span><b>{kindName(r.kind)}: {r.title}</b> <small>{date(r.createdAt)}{r.trigger === 'schedule' && `, ${t('nach Zeitplan', 'scheduled')}`}{r.finishedAt && `, ${duration(r.startedAt, r.finishedAt)}`}{r.bytesAdded > 0 && `, ${bytes(r.bytesAdded)} ${t('neu', 'new')}`}</small></span>
              <Badge status={r.status} />
            </button>
            {r.status === 'running' && <Progress run={r} />}
          </li>
        ))}
      </ul>
    </>
  )
}

// Formular zum Ändern des Anmeldepassworts. Nach Erfolg werden die Felder geleert.
function Password() {
  const [old, setOld] = useState('')
  const [next, setNext] = useState('')
  const { busy, error, act } = useAction()
  return (
    <form className="panel" onSubmit={async e => { e.preventDefault(); if (await act(() => api.post('/password', { old, new: next }), t('Passwort geändert', 'Password changed'))) { setOld(''); setNext('') } }}>
      <h2>{t('Anmeldepasswort', 'Login password')}</h2>
      <Field label={t('Bisheriges Passwort', 'Current password')}><input type="password" autoComplete="current-password" required value={old} onChange={e => setOld(e.target.value)} /></Field>
      <Field label={t('Neues Passwort', 'New password')} hint={t('Mindestens 10 Zeichen. Andere Geräte werden abgemeldet.', 'At least 10 characters. Other devices are logged out.')}><input type="password" autoComplete="new-password" minLength={10} required value={next} onChange={e => setNext(e.target.value)} /></Field>
      <Problem text={error} />
      <Button type="submit" busy={busy}>{t('Passwort ändern', 'Change password')}</Button>
    </form>
  )
}

// Seite „Einstellungen“.
export default function Settings({ status, onLanguage }: { status: Status; onLanguage: (l: string) => void }) {
  const { data, error } = useApi<Values>('/settings')
  // v enthält die Eingaben. Gespeichert wird erst mit der Schaltfläche.
  const [v, setV] = useState<Values>()
  // Zwei getrennte Aktionen: speichern und Testmeldung schicken.
  const save = useAction()
  const test = useAction()
  // Eingaben mit den geladenen Werten füllen.
  useEffect(() => { if (data) setV(data) }, [data])
  if (!v) return <Loading error={error} />
  // Kurzformen für ein geändertes Feld, ein Zahlenfeld und ein Textfeld.
  const set = (p: Partial<Values>) => setV({ ...v, ...p })
  const number = (k: 'smtpPort' | 'stopTimeout' | 'keepRuns', label: string, hint?: string) =>
    <Field label={label} hint={hint}><input type="number" min={1} value={v[k]} onChange={e => set({ [k]: Number(e.target.value) })} /></Field>
  const text = (k: 'webhookUrl' | 'smtpHost' | 'smtpUser' | 'smtpFrom' | 'smtpTo', label: string, hint?: string) =>
    <Field label={label} hint={hint}><input spellCheck={false} value={v[k]} onChange={e => set({ [k]: e.target.value })} /></Field>
  return (
    <>
      <Head title={t('Einstellungen', 'Settings')} />
      {/* Speichern. Danach gilt die gewählte Sprache sofort. */}
      <form className="panel" onSubmit={async e => { e.preventDefault(); await save.act(async () => { const s = await api.put<Values>('/settings', v); setV(s); onLanguage(s.language) }, t('Einstellungen gespeichert', 'Settings saved')) }}>
        <h2>{t('Allgemein', 'General')}</h2>
        <Field label={t('Sprache', 'Language')} hint={t('Gilt auch für Protokolle und Meldungen', 'Also applies to logs and notifications')}>
          <select value={v.language} onChange={e => set({ language: e.target.value })}><option value="de">Deutsch</option><option value="en">English</option></select>
        </Field>
        {number('stopTimeout', t('Sekunden Zeit zum Beenden', 'Seconds to shut down'), t('So lange darf ein Container brauchen, bis er hart beendet wird.', 'How long a container may take before it is forced to stop.'))}
        {number('keepRuns', t('Einträge im Protokoll', 'Entries in the log'))}
        {/* Benachrichtigungen per Webhook und E-Mail. */}
        <h2>{t('Meldungen', 'Notifications')}</h2>
        <Choice label={t('Wann?', 'When?')} value={v.notifyOn} onChange={notifyOn => set({ notifyOn })} options={[
          { value: 'problems', label: t('Nur bei Problemen', 'Only when there are problems') }, { value: 'always', label: t('Immer', 'Always') }, { value: 'never', label: t('Nie', 'Never') },
        ]} />
        {text('webhookUrl', t('Webhook-Adresse', 'Webhook address'), t('Zum Beispiel für Discord, Slack oder Home Assistant', 'For example for Discord, Slack or Home Assistant'))}
        <div className="pair">{text('smtpHost', t('E-Mail-Server', 'E-mail server'))}{number('smtpPort', 'Port')}</div>
        {text('smtpUser', t('Benutzer', 'User'))}
        <Field label={t('Passwort', 'Password')} hint={v.hasSmtpPassword ? t('Gespeichert. Leer lassen, um es nicht zu ändern.', 'Saved. Leave empty to keep it.') : undefined}><input type="password" autoComplete="off" value={v.smtpPassword ?? ''} onChange={e => set({ smtpPassword: e.target.value })} /></Field>
        {text('smtpFrom', t('Absender', 'Sender'))}
        {text('smtpTo', t('Empfänger', 'Recipient'), t('Mehrere mit Komma trennen', 'Separate several with commas'))}
        {/* Fehler und Schaltflächen. Die Testmeldung benutzt die gespeicherten Werte. */}
        <Problem text={save.error || test.error} />
        <div className="buttons">
          <Button look="main" type="submit" busy={save.busy}>{t('Einstellungen speichern', 'Save settings')}</Button>
          <Button busy={test.busy} onClick={() => test.act(() => api.post('/settings/test'), t('Testmeldung verschickt', 'Test message sent'))}>{t('Testmeldung senden', 'Send test message')}</Button>
        </div>
      </form>
      <Password />
      {/* Version, Rechner, Hinweis auf fehlendes HTTPS und Lizenz. */}
      <p className="muted about">StackArche {status.version}. {status.host && `${status.host.Name}, Docker ${status.host.ServerVersion}, ${status.host.Architecture}.`} {!status.https && t('Verbindung ohne HTTPS: nur im eigenen Netz benutzen.', 'Connection without HTTPS: only use it in your own network.')} {t('Freie Software unter der GNU AGPL 3.0.', 'Free software under the GNU AGPL 3.0.')}</p>
    </>
  )
}
