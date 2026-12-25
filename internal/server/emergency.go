package server

// html/template setzt Werte so ein, dass sie keinen Schaden im HTML anrichten können.
import (
	"bytes"         // Daten im Arbeitsspeicher
	"html/template" // HTML sicher ausfüllen
	"net/http"      // Webserver und Anfragen
	"path"          // Pfade mit /
	"strings"       // Texte durchsuchen und zerlegen
	"time"          // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/model" // gemeinsame Datentypen
)

// sheet ist das Notfallblatt: alles, was man braucht, wenn StackArche weg ist. Es ist eine vollständige
// HTML-Seite. {{if eq .Lang "de"}} wählt die Sprache, {{.T.…}} setzt Angaben zum Ziel ein. Reihenfolge:
// Warnhinweis, Tabelle mit Ort und Backup-Passwort, Weg 1 mit StackArche, Weg 2 nur mit restic, Inhalt des
// wiederhergestellten Ordners.
var sheet = template.Must(template.New("sheet").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><title>{{.Title}}</title>
<style>
body{font:15px/1.5 "Segoe UI",system-ui,sans-serif;max-width:46rem;margin:2rem auto;padding:0 1rem;color:#1b1b1a}
h1{font-size:24px;font-weight:600}h2{font-size:16px;font-weight:600;margin-top:2rem}
code,pre{font:13px/1.5 "Cascadia Mono",Consolas,ui-monospace,monospace;background:#ececeb;border-radius:6px}
code{padding:.1em .3em}pre{padding:.8rem;white-space:pre-wrap;word-break:break-all}
table{border-collapse:collapse;width:100%}td{border:solid #dededc;border-width:1px 0;padding:.4rem .6rem .4rem 0;vertical-align:top}
td:first-child{color:#5a5a57;white-space:nowrap}
.warn{border:1px solid #a8201a;border-radius:6px;padding:.6rem 1rem;color:#a8201a}
</style></head><body>
<h1>{{.Title}}</h1>
{{if eq .Lang "de"}}
<p class="warn"><strong>Dieses Blatt enthält das Backup-Passwort.</strong> Ausdrucken oder im Passwort-Manager ablegen,
nicht auf der NAS. Ohne dieses Passwort kann niemand die Backups lesen.</p>
<table>
<tr><td>Erstellt am</td><td>{{.Date}}</td></tr><tr><td>NAS</td><td>{{.Host}}</td></tr>
<tr><td>Ziel</td><td>{{.T.Name}} ({{.T.Type}})</td></tr><tr><td>Ort</td><td><code>{{.Place}}</code></td></tr>
{{if .T.User}}<tr><td>Benutzer am Ziel</td><td>{{.T.User}} (Passwort steht hier absichtlich nicht)</td></tr>{{end}}
<tr><td>Backup-Passwort</td><td><code>{{.T.RepoPassword}}</code></td></tr></table>
<h2>Weg 1: StackArche neu installieren</h2>
<ol><li>StackArche installieren: <code>https://github.com/Seven64/stackarche</code></li>
<li>Im Assistenten <strong>„Vorhandenes Backup verbinden“</strong> wählen.</li>
<li>Ort und Backup-Passwort von diesem Blatt eingeben.</li>
<li><strong>„Vollwiederherstellung“</strong> öffnen, Vorschau prüfen, starten.</li></ol>
<h2>Weg 2: ohne StackArche, nur mit restic</h2>
{{else}}
<p class="warn"><strong>This sheet contains the backup password.</strong> Print it or keep it in a password manager,
not on the NAS. Without this password nobody can read the backups.</p>
<table>
<tr><td>Created</td><td>{{.Date}}</td></tr><tr><td>NAS</td><td>{{.Host}}</td></tr>
<tr><td>Target</td><td>{{.T.Name}} ({{.T.Type}})</td></tr><tr><td>Location</td><td><code>{{.Place}}</code></td></tr>
{{if .T.User}}<tr><td>User at the target</td><td>{{.T.User}} (password left out on purpose)</td></tr>{{end}}
<tr><td>Backup password</td><td><code>{{.T.RepoPassword}}</code></td></tr></table>
<h2>Way 1: install StackArche again</h2>
<ol><li>Install StackArche: <code>https://github.com/Seven64/stackarche</code></li>
<li>In the assistant choose <strong>“Connect an existing backup”</strong>.</li>
<li>Enter location and backup password from this sheet.</li>
<li>Open <strong>“Full restore”</strong>, check the preview, start.</li></ol>
<h2>Way 2: without StackArche, only with restic</h2>
{{end}}
{{if .Local}}
<pre>docker run --rm -it -v "{{.T.Path}}:/repo" restic/restic -r /repo snapshots
docker run --rm -it -v "{{.T.Path}}:/repo" -v "{{.Out}}:/restore" restic/restic -r /repo restore SNAPSHOT_ID --target /restore</pre>
{{else if eq .Lang "de"}}
<p>Den Ordner <code>{{.Place}}</code> zuerst vollständig auf eine Festplatte kopieren, zum Beispiel nach
<code>/share/Backup/kopie</code>. Danach:</p>
<pre>docker run --rm -it -v "/share/Backup/kopie:/repo" restic/restic -r /repo snapshots
docker run --rm -it -v "/share/Backup/kopie:/repo" -v "{{.Out}}:/restore" restic/restic -r /repo restore SNAPSHOT_ID --target /restore</pre>
{{else}}
<p>First copy the whole folder <code>{{.Place}}</code> to a disk, for example to <code>/share/Backup/copy</code>. Then:</p>
<pre>docker run --rm -it -v "/share/Backup/copy:/repo" restic/restic -r /repo snapshots
docker run --rm -it -v "/share/Backup/copy:/repo" -v "{{.Out}}:/restore" restic/restic -r /repo restore SNAPSHOT_ID --target /restore</pre>
{{end}}
{{if eq .Lang "de"}}
<p>Danach liegen in <code>{{.Out}}/backup</code>:</p>
<ul><li><code>data/…/content</code>: Volumes und Ordner</li><li><code>meta/compose</code>: Compose-Dateien und .env</li>
<li><code>meta/dumps</code>: Datenbank-Exporte</li>
<li><code>meta/images</code>: Images, laden mit <code>tar -C {{.Out}}/backup/meta/images -cf - . | docker load</code></li>
<li><code>meta/manifest.json</code>: alle Container-Einstellungen</li></ul>
{{else}}
<p>Afterwards <code>{{.Out}}/backup</code> contains:</p>
<ul><li><code>data/…/content</code>: volumes and folders</li><li><code>meta/compose</code>: compose files and .env</li>
<li><code>meta/dumps</code>: database exports</li>
<li><code>meta/images</code>: images, load with <code>tar -C {{.Out}}/backup/meta/images -cf - . | docker load</code></li>
<li><code>meta/manifest.json</code>: all container settings</li></ul>
{{end}}
</body></html>
`))

// place schreibt den Ort des Backups so, wie man ihn auch woanders eingeben würde.
func place(t model.Target) string {
	switch t.Type {
	// Windows-Schreibweise: zwei umgekehrte Schrägstriche, Server, Freigabe und Pfad.
	case model.TargetSMB:
		return `\\` + t.Host + `\` + strings.ReplaceAll(strings.Trim(path.Join(t.Share, t.Path), "/"), "/", `\`)
	case model.TargetWebDAV:
		return strings.TrimSuffix(t.URL, "/") + "/" + strings.Trim(t.Path, "/")
	case model.TargetSFTP:
		return "sftp://" + t.Host + "/" + strings.Trim(t.Path, "/")
	}
	// Ordner und USB-Festplatten: einfach der Pfad.
	return t.Path
}

// emergency liefert das Blatt. Weil darauf das Backup-Passwort steht, wird das Anmeldepasswort noch einmal
// verlangt.
func (s *Server) emergency(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Password string `json:"password"`
	}
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	if err := s.checkPassword(r, nil, in.Password); err != nil {
		return nil, err
	}
	// Ziel mit Passwort laden.
	t, err := s.E.Target(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	// T liefert hier die Kennung der eingestellten Sprache.
	lang := s.E.T("de", "en")
	var buf bytes.Buffer
	// Vorlage ausfüllen. Zuerst in den Speicher, damit bei einem Fehler keine halbe Seite ankommt.
	err = sheet.Execute(&buf, map[string]any{
		"Lang": lang, "Title": s.E.T("StackArche-Notfallblatt", "StackArche emergency sheet"), "Date": time.Now().Format("2006-01-02 15:04"),
		"Host": s.E.Host().Name, "T": t, "Place": place(t), "Local": t.OnHost(), "Out": "/share/Public/stackarche-restore",
	})
	if err != nil {
		return nil, err
	}
	// Als Webseite senden. nil bedeutet: Die Antwort ist schon geschrieben.
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err = w.Write(buf.Bytes())
	return nil, err
}
