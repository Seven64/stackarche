//go:build e2e

// Paket e2e prüft StackArche an einem echten Docker. Alles, was es anlegt, heißt satest-…, anderes wird nicht
// angefasst. Aufruf auf dem Docker-Rechner:
//
//	docker build -t stackarche:test .
//	go test -tags e2e ./e2e -v -parallel 8
package e2e

// Benutzte Pakete.
import (
	"bytes"              // Daten im Arbeitsspeicher
	"crypto/tls"         // verschlüsselte Verbindungen
	"encoding/json"      // JSON lesen und schreiben
	"fmt"                // Texte zusammensetzen
	"io"                 // Datenströme
	"net/http"           // Webserver und Anfragen
	"net/http/cookiejar" // Cookies merken
	"net/url"            // Webadressen
	"os"                 // Dateien, Umgebung, Programmende
	"os/exec"            // andere Programme starten
	"path/filepath"      // Pfade des Betriebssystems
	"strings"            // Texte durchsuchen und zerlegen
	"testing"            // Testwerkzeug von Go
	"time"               // Uhrzeit und Dauer
)

// Passwörter, die nur in diesen Tests gelten.
const (
	login  = "langes-passwort"      // Anmeldung
	secret = "backup-passwort-4711" // Backup-Passwort
)

// image nennt das Image, das geprüft wird.
func image() string {
	if v := os.Getenv("STACKARCHE_TEST_IMAGE"); v != "" {
		return v
	}
	return "stackarche:test"
}

// box ist ein Testfall mit eigenem StackArche, eigenem Ordner und eigenen Projektnamen.
type box struct {
	t    *testing.T
	name string       // satest-<Testfall>
	dir  string       // Ordner auf dem Docker-Rechner
	url  string       // Adresse von StackArche
	http *http.Client // Browserersatz mit Cookie
}

// Kurzform für JSON-Objekte.
type obj = map[string]any

// try führt einen docker-Befehl aus und liefert Ausgabe und Fehler.
func try(args ...string) (string, error) {
	var out, errs bytes.Buffer
	cmd := exec.Command("docker", args...)
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, errs.String())
	}
	return strings.TrimSpace(out.String()), nil
}

// docker führt einen Befehl aus, der klappen muss. Sonst endet der Test.
func (b *box) docker(args ...string) string {
	b.t.Helper()
	out, err := try(args...)
	if err != nil {
		b.t.Fatal(err)
	}
	return out
}

// newBox bereitet einen Testfall vor.
func newBox(t *testing.T, scenario string) *box {
	t.Helper()
	b := &box{t: t, name: "satest-" + scenario, dir: "/tmp/satest-" + scenario}
	// Reste eines früheren Laufs entfernen.
	b.clean()
	if err := os.MkdirAll(b.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Am Ende aufräumen. Nach einem Fehler vorher die Protokolle zeigen. Mit KEEP=1 bleibt alles stehen.
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := try("logs", "--tail", "40", b.name)
			t.Logf("container log:\n%s", logs)
			b.dumpRuns()
		}
		if os.Getenv("KEEP") == "" {
			b.clean()
		}
	})
	b.install()
	return b
}

// clean entfernt alles, dessen Name mit dem Namen dieses Testfalls beginnt.
func (b *box) clean() {
	// Container, Volumes und Netzwerke nacheinander.
	for _, kind := range [][]string{{"container", "ls", "-a", "--format", "{{.Names}}"}, {"volume", "ls", "--format", "{{.Name}}"}, {"network", "ls", "--format", "{{.Name}}"}} {
		out, _ := try(kind...)
		for _, n := range strings.Fields(out) {
			// Fremdes überspringen.
			if n != b.name && !strings.HasPrefix(n, b.name+"-") && !strings.HasPrefix(n, b.name+"_") {
				continue
			}
			if kind[0] == "container" {
				// Mit einem Container auch seine Volumes ohne Namen löschen. Man erkennt sie an 64 Zeichen.
				unnamed, _ := try("inspect", "-f", "{{range .Mounts}}{{.Name}} {{end}}", n)
				_, _ = try("rm", "-f", n)
				for _, v := range strings.Fields(unnamed) {
					if len(v) == 64 {
						_, _ = try("volume", "rm", v)
					}
				}
			} else {
				_, _ = try(kind[0], "rm", n)
			}
		}
	}
	// Images aus Wiederherstellungen entfernen.
	out, _ := try("images", "--format", "{{.Repository}}:{{.Tag}}", "--filter", "reference=stackarche/"+b.name+"-*")
	for _, i := range strings.Fields(out) {
		_, _ = try("rmi", i)
	}
	// Der Ordner gehört teilweise root, deshalb löscht ihn ein Container.
	_, _ = try("run", "--rm", "-v", "/tmp:/t", "alpine:3.21", "rm", "-rf", "/t/"+filepath.Base(b.dir))
}

// install startet ein frisches StackArche und richtet den Zugang ein.
func (b *box) install(args ...string) {
	b.t.Helper()
	// Nur von diesem Rechner erreichbar, den Port wählt Docker.
	b.docker(append(append([]string{"run", "-d", "--name", b.name, "-p", "127.0.0.1::8787", "-v", "/var/run/docker.sock:/var/run/docker.sock",
		"-v", b.name + "-data:/data"}, args...), image())...)
	b.connect()
	b.post("/api/setup", obj{"user": "admin", "password": login, "language": "de"}, nil)
}

// connect ermittelt die Adresse und wartet auf Antwort.
func (b *box) connect() {
	b.t.Helper()
	jar, _ := cookiejar.New(nil)
	b.http = &http.Client{Jar: jar, Timeout: 3 * time.Minute}
	b.url = "http://" + strings.Fields(b.docker("port", b.name, "8787"))[0]
	b.wait("StackArche answers", 30*time.Second, func() bool {
		res, err := b.http.Get(b.url + "/healthz")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	})
}

// wait prüft alle 250 Millisekunden, ob eine Bedingung erfüllt ist, und bricht nach der Frist ab.
func (b *box) wait(what string, limit time.Duration, ok func() bool) {
	b.t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(250 * time.Millisecond) {
		if ok() {
			return
		}
	}
	b.t.Fatalf("timeout: %s", what)
}

// send schickt eine Anfrage an StackArche und liefert Status und Antwort.
func (b *box) send(method, path string, in any) (int, []byte) {
	b.t.Helper()
	var body io.Reader
	if in != nil {
		raw, _ := json.Marshal(in)
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, b.url+path, body)
	if err != nil {
		b.t.Fatal(err)
	}
	// Ohne diese Kopfzeile lehnt der Server ab.
	req.Header.Set("X-StackArche", "1")
	res, err := b.http.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return res.StatusCode, raw
}

// must verlangt eine erfolgreiche Antwort und liest sie ein.
func (b *box) must(method, path string, in, out any) {
	b.t.Helper()
	code, raw := b.send(method, path, in)
	if code != 200 {
		b.t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			b.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
}

// Kurzformen für POST und GET.
func (b *box) post(path string, in, out any) { b.t.Helper(); b.must("POST", path, in, out) }
func (b *box) get(path string, out any)      { b.t.Helper(); b.must("GET", path, nil, out) }

// refuse erwartet einen Fehler, dessen Text part enthält.
func (b *box) refuse(path string, in any, part string) {
	b.t.Helper()
	code, raw := b.send("POST", path, in)
	if code == 200 || !strings.Contains(string(raw), part) {
		b.t.Fatalf("POST %s: want an error with %q, got %d %s", path, part, code, raw)
	}
}

// run ist ein Lauf, wie ihn die Schnittstelle liefert.
type run struct {
	ID, Kind, Title, Status, Message, Phase string
	Items                                   []struct{ Name, Target, Status, Message, SnapshotID string }
}

// logs holt das Protokoll eines Laufs als Text.
func (b *box) logs(id string) string {
	var out struct {
		Run  run
		Logs []struct{ Level, Text string }
	}
	b.get("/api/runs/"+id, &out)
	var s strings.Builder
	for _, l := range out.Logs {
		fmt.Fprintf(&s, "  %s: %s\n", l.Level, l.Text)
	}
	return s.String()
}

// dumpRuns zeigt nach einem Fehler alle Läufe mit Protokoll.
func (b *box) dumpRuns() {
	res, err := b.http.Get(b.url + "/api/runs")
	if err != nil {
		return
	}
	defer res.Body.Close()
	var list []run
	if json.NewDecoder(res.Body).Decode(&list) != nil {
		return
	}
	for _, r := range list {
		b.t.Logf("%s %q: %s %s\n%s", r.Kind, r.Title, r.Status, r.Message, b.logs(r.ID))
	}
}

// start schickt einen Auftrag und liefert die Kennung des Laufs.
func (b *box) start(path string, in any) string {
	b.t.Helper()
	var r run
	b.post(path, in, &r)
	return r.ID
}

// finish wartet auf das Ende eines Laufs und verlangt ein bestimmtes Ergebnis.
func (b *box) finish(id, want string) run {
	b.t.Helper()
	var out struct{ Run run }
	b.wait("run "+id+" ends", 4*time.Minute, func() bool {
		b.get("/api/runs/"+id, &out)
		return out.Run.Status != "queued" && out.Run.Status != "running"
	})
	if out.Run.Status != want {
		b.t.Fatalf("%s: status %s (%s), want %s\n%s", out.Run.Kind, out.Run.Status, out.Run.Message, want, b.logs(id))
	}
	return out.Run
}

// target legt ein Ziel an oder verbindet ein vorhandenes. Fehlende Angaben werden ergänzt.
func (b *box) target(create bool, t obj) string {
	b.t.Helper()
	if t["name"] == nil {
		t["name"] = "Ziel"
	}
	if t["repoPassword"] == nil {
		t["repoPassword"] = secret
	}
	var out struct{ ID string }
	b.post("/api/targets", obj{"create": create, "target": t}, &out)
	return out.ID
}

// Auswahl „alles sichern“.
var everything = obj{"config": true, "images": true, "data": true, "dumps": true}

// job baut den Auftrag für eine Sicherung.
func job(project, mode string, selection obj, targets ...string) obj {
	return obj{"name": "Test", "mode": mode, "targets": targets, "projects": []obj{{"id": project, "selection": selection}}}
}

// backup sichert einmal und wartet auf das Ergebnis.
func (b *box) backup(want string, j obj) run {
	b.t.Helper()
	return b.finish(b.start("/api/backup", j), want)
}

// snapshot ist ein Snapshot, wie ihn die Schnittstelle liefert.
type snapshot struct {
	ID, ProjectID string
	Safety        bool
}

// snapshots liest die Liste eines Ziels frisch ein.
func (b *box) snapshots(target string) []snapshot {
	b.t.Helper()
	var out []snapshot
	b.get("/api/targets/"+target+"/snapshots?fresh=1", &out)
	return out
}

// write schreibt eine Datei in den Ordner des Testfalls.
func (b *box) write(name, content string) {
	b.t.Helper()
	p := filepath.Join(b.dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		b.t.Fatal(err)
	}
}

// compose führt docker compose in einem Container aus, damit der Rechner es nicht installiert haben muss.
func (b *box) compose(project string, args ...string) string {
	b.t.Helper()
	dir := filepath.Join(b.dir, project)
	return b.docker(append([]string{"run", "--rm", "-v", "/var/run/docker.sock:/var/run/docker.sock", "-v", dir + ":" + dir, "-w", dir,
		"docker:cli", "compose", "-p", project}, args...)...)
}

// root führt einen Befehl als root aus. Der Ordner des Testfalls liegt dabei unter seinem echten Pfad.
func (b *box) root(script string) string {
	b.t.Helper()
	return b.docker("run", "--rm", "-v", b.dir+":"+b.dir, "-w", b.dir, "alpine:3.21", "sh", "-ec", script)
}

// equal vergleicht zwei Texte.
func (b *box) equal(what, got, want string) {
	b.t.Helper()
	if got != want {
		b.t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

// running sagt, ob ein Container läuft und nicht pausiert ist.
func (b *box) running(name string) bool {
	out, _ := try("inspect", "-f", "{{.State.Running}} {{.State.Paused}}", name)
	return out == "true false"
}

// postgres wartet auf die Datenbank und führt einen SQL-Befehl aus.
func (b *box) postgres(container, sql string) string {
	b.t.Helper()
	b.wait("postgres in "+container, time.Minute, func() bool {
		_, err := try("exec", container, "psql", "-h", "127.0.0.1", "-U", "app", "-d", "app", "-c", "select 1")
		return err == nil
	})
	return b.docker("exec", container, "psql", "-U", "app", "-d", "app", "-Atc", sql)
}

// Beispielprojekt als Compose-Datei: Datenbank mit fester Adresse, Webserver mit Ordner, Einzeldatei und
// Volume ohne Namen, dazu ein Container, der sofort endet. SUBNET wird vor dem Schreiben ersetzt.
const blog = `
services:
  db:
    image: postgres:16-alpine
    env_file: conf/db.env
    environment: {POSTGRES_USER: app, POSTGRES_DB: app}
    volumes: ["db:/var/lib/postgresql/data"]
    networks: {default: {ipv4_address: SUBNET.10}}
  web:
    image: nginx:alpine
    depends_on: [db]
    restart: unless-stopped
    volumes: ["./html:/usr/share/nginx/html:ro", "./site.conf:/etc/nginx/conf.d/default.conf:ro", "/cache"]
  idle:
    image: alpine:3.21
    command: ["true"]
volumes: {db: {}}
networks: {default: {ipam: {config: [{subnet: SUBNET.0/24}]}}}
`

// blog legt dieses Projekt an und füllt es mit schwierigen Fällen: Umlaute, Sonderzeichen im Dateinamen,
// Besitzer und Rechte, Verknüpfung, Änderung im Container.
func (b *box) blog(project, subnet string) {
	b.t.Helper()
	b.write(project+"/docker-compose.yml", strings.ReplaceAll(blog, "SUBNET", subnet))
	b.write(project+"/.env", "MARK=1\n")
	b.write(project+"/conf/db.env", "POSTGRES_PASSWORD=pg-geheim\n")
	b.write(project+"/html/index.html", "Hallo Ü\n")
	b.write(project+"/html/sub dir/[x]*.txt", "Sonderzeichen\n")
	b.write(project+"/site.conf", "server { listen 80; root /usr/share/nginx/html; }\n")
	// Besitzer, Rechte und eine Verknüpfung setzen.
	b.root("chown 1234:4321 " + project + "/html/index.html; chmod 744 " + project + "/html/index.html; ln -s index.html " + project + "/html/link; chmod 600 " + project + "/conf/db.env")
	// Projekt starten und Testdaten in Datenbank und Container schreiben.
	b.compose(project, "up", "-d", "--quiet-pull")
	b.page(project)
	b.postgres(project+"-db-1", "create table t(v text); insert into t values ('eins'),('zwei')")
	b.docker("exec", project+"-web-1", "sh", "-c", "echo geaendert > /etc/marker; echo anonym > /cache/x")
}

// checkBlog prüft, ob nach einer Wiederherstellung wirklich alles wieder stimmt.
func (b *box) checkBlog(project, folder string) {
	b.t.Helper()
	// Zeilen in der Datenbank, Seite über die Verknüpfung und Datei mit Sonderzeichen.
	b.equal("rows", b.postgres(project+"-db-1", "select string_agg(v, ',' order by v) from t"), "eins,zwei")
	b.equal("page", b.docker("exec", project+"-web-1", "cat", "/usr/share/nginx/html/link"), "Hallo Ü")
	b.equal("odd file name", b.docker("exec", project+"-web-1", "cat", "/usr/share/nginx/html/sub dir/[x]*.txt"), "Sonderzeichen")
	// Besitzer, Rechte, Änderung im Container und Volume ohne Namen.
	b.equal("owner and mode", b.root("stat -c '%u:%g %a' "+folder+"/html/index.html"), "1234:4321 744")
	b.equal("change inside container", b.docker("exec", project+"-web-1", "cat", "/etc/marker"), "geaendert")
	b.equal("unnamed volume", b.docker("exec", project+"-web-1", "cat", "/cache/x"), "anonym")
	// Der Datenordner muss wieder der Datenbank gehören, die Neustart-Regel muss stimmen.
	b.equal("database folder", b.docker("exec", project+"-db-1", "stat", "-c", "%U %a", "/var/lib/postgresql/data"), "postgres 700")
	b.equal("restart policy", b.docker("inspect", "-f", "{{.HostConfig.RestartPolicy.Name}}", project+"-web-1"), "unless-stopped")
	// .env-Dateien mit Rechten, und der gestoppte Container bleibt gestoppt.
	b.equal("env file", b.root("stat -c %a "+folder+"/conf/db.env; cat "+folder+"/conf/db.env "+folder+"/.env"), "600\nPOSTGRES_PASSWORD=pg-geheim\nMARK=1")
	b.equal("stopped container", b.docker("inspect", "-f", "{{.State.Running}}", project+"-idle-1"), "false")
	b.page(project)
}

// page wartet, bis der Webserver die richtige Seite liefert.
func (b *box) page(project string) {
	b.t.Helper()
	b.wait("the web server answers", 20*time.Second, func() bool {
		out, _ := try("exec", project+"-web-1", "wget", "-qO-", "http://127.0.0.1/")
		return out == "Hallo Ü"
	})
}

// destroy löscht ein Projekt mit allen Daten.
func (b *box) destroy(project string) {
	b.t.Helper()
	b.compose(project, "down", "-v")
	b.root("rm -rf " + project)
}

// preview ist die Antwort einer Vorschau.
type preview struct {
	Project  string
	Blocked  bool
	Warnings []string
	Items    []struct{ Kind, Name, Action, Note string }
}

// TestDisaster verliert das Projekt und StackArche samt Datenbank und holt alles allein aus Ordner und
// Passwort zurück.
func TestDisaster(t *testing.T) {
	// Die Tests laufen gleichzeitig.
	t.Parallel()
	// Projekt, Ziel und eine Aufgabe mit Zeitplan anlegen, dann sichern.
	b := newBox(t, "disaster")
	p := b.name + "-blog"
	b.blog(p, "172.31.241")
	target := b.target(true, obj{"type": "local", "path": b.dir + "/backup", "checkCron": "0 4 * * 0"})
	var saved struct{ ID string }
	j := job("compose:"+p, "stop", everything, target)
	j["cron"], j["enabled"], j["retention"] = "0 3 * * *", true, obj{"daily": 7}
	b.post("/api/jobs", j, &saved)
	b.finish(b.start("/api/jobs/"+saved.ID+"/run", nil), "success")
	// Danach müssen die Container wieder laufen und vorübergehende Images weg sein.
	if !b.running(p+"-web-1") || !b.running(p+"-db-1") {
		t.Fatal("containers must run again after the backup")
	}
	if out := b.docker("images", "-q", "stackarche/"+p+"-web-1"); out != "" {
		t.Fatal("temporary images must be removed")
	}
	// Prüfung des Backups.
	b.finish(b.start("/api/targets/"+target+"/check", nil), "success")

	// Der Notfall: StackArche, seine Datenbank und das Projekt löschen.
	b.docker("rm", "-f", b.name)
	b.docker("volume", "rm", b.name+"-data")
	b.destroy(p)

	// Neu installieren. Falsches Passwort und leerer Ordner müssen abgelehnt werden, der richtige Ordner wird
	// wiedererkannt.
	b.install()
	b.refuse("/api/targets", obj{"target": obj{"name": "x", "type": "local", "path": b.dir + "/backup", "repoPassword": "falsch"}}, "Passwort ist falsch")
	b.refuse("/api/targets", obj{"target": obj{"name": "x", "type": "local", "path": b.dir + "/leer", "repoPassword": secret}}, "nicht da")
	if again := b.target(false, obj{"type": "local", "path": b.dir + "/backup"}); again != target {
		t.Fatalf("the folder must be recognised: %s, want %s", again, target)
	}
	// Aufgaben aus dem Backup übernehmen, sie bekommen wieder einen nächsten Start.
	var counts struct{ Jobs, Targets int }
	b.post("/api/targets/"+target+"/import", nil, &counts)
	var jobs []struct{ ID, NextRun string }
	b.get("/api/jobs", &jobs)
	if counts.Jobs != 1 || len(jobs) != 1 || jobs[0].ID != saved.ID || jobs[0].NextRun == "" {
		t.Fatalf("jobs were not brought back: %+v %+v", counts, jobs)
	}

	// Genau ein Snapshot muss da sein.
	snaps := b.snapshots(target)
	if len(snaps) != 1 || snaps[0].ProjectID != "compose:"+p {
		t.Fatalf("snapshots %+v", snaps)
	}
	// Vollwiederherstellung mit einem absichtlich ungültigen Projekt dazwischen.
	full := obj{"target": target, "safety": true, "start": true, "items": []obj{
		{"project": "compose:kaputt", "snapshot": "0000000000000000"}, {"project": "compose:" + p, "snapshot": snaps[0].ID}}}
	// Die Vorschau erkennt das ungültige Projekt.
	var pre []preview
	b.post("/api/restore/full/preview", full, &pre)
	if len(pre) != 2 || !pre[0].Blocked || pre[1].Blocked || len(pre[1].Items) < 6 {
		t.Fatalf("preview %+v", pre)
	}
	// Das andere Projekt wird trotzdem wiederhergestellt.
	r := b.finish(b.start("/api/restore/full", full), "warning")
	if len(r.Items) != 2 || r.Items[0].Status != "failed" || r.Items[1].Status != "success" {
		t.Fatalf("one broken project must not stop the others: %+v", r.Items)
	}
	// Inhalt, feste Adresse und Zusammenarbeit mit docker compose prüfen. Alte Container dürfen nicht übrig
	// bleiben.
	b.checkBlog(p, p)
	b.equal("fixed address", b.docker("inspect", "-f", `{{(index .NetworkSettings.Networks "`+p+`_default").IPAddress}}`, p+"-db-1"), "172.31.241.10")
	if out := b.compose(p, "ps", "--format", "{{.Name}}"); !strings.Contains(out, p+"-web-1") {
		t.Fatalf("docker compose does not recognise the project: %q", out)
	}
	if out := b.docker("ps", "-a", "--format", "{{.Names}}"); strings.Contains(out, b.name+"-blog-web-1-sa-old") {
		t.Fatal("old containers must be gone")
	}
}

// TestRename stellt neben dem Original wieder her, dazu einzelne Dateien, Datenbank-Exporte und den
// Sicherheits-Snapshot.
func TestRename(t *testing.T) {
	t.Parallel()
	// Projekt anlegen und im Modus „pausieren“ sichern.
	b := newBox(t, "rename")
	p, q := b.name+"-orig", b.name+"-copy"
	b.blog(p, "172.31.242")
	target := b.target(true, obj{"type": "local", "path": b.dir + "/backup"})
	b.backup("success", job("compose:"+p, "pause", everything, target))
	snap := b.snapshots(target)[0].ID
	// Gemeinsame Angaben. with ergänzt sie für den einzelnen Fall.
	base := obj{"target": target, "snapshot": snap, "start": true}
	with := func(more obj) obj {
		out := obj{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}

	// Neben dem Original: Die Kopie ist vollständig, und Änderungen an ihr erreichen das Original nicht.
	b.finish(b.start("/api/restore", with(obj{"newName": q, "config": true, "images": true, "containers": true, "data": true})), "success")
	b.checkBlog(q, p+"-"+q)
	b.postgres(q+"-db-1", "insert into t values ('nur kopie')")
	b.checkBlog(p, p)

	// Nur die Daten, genau wie vorher: Überzählige Dateien verschwinden, der Container bleibt derselbe.
	before := b.docker("inspect", "-f", "{{.Id}}", p+"-web-1")
	b.root("echo kaputt > " + p + "/html/index.html; echo neu > " + p + "/html/surplus")
	b.finish(b.start("/api/restore", with(obj{"data": true, "dataKeys": b.keys(target, snap, "html")})), "success")
	b.equal("page", b.root("cat "+p+"/html/index.html; ls "+p+"/html | wc -l"), "Hallo Ü\n3")
	b.equal("container", b.docker("inspect", "-f", "{{.Id}}", p+"-web-1"), before)

	// Eine einzelne Datei: durchsuchen, herunterladen, zurücklegen. Andere Dateien bleiben unberührt.
	key := b.keys(target, snap, "html")[0]
	at := "/api/targets/" + target + "/snapshots/" + snap
	var entries []struct{ Name, Type, Path string }
	b.get(at+"/browse?path="+url.QueryEscape("/backup/data/"+key+"/content/sub dir"), &entries)
	if len(entries) != 1 || entries[0].Name != "[x]*.txt" {
		t.Fatalf("entries %+v", entries)
	}
	_, raw := b.send("GET", at+"/download?path="+url.QueryEscape(entries[0].Path), nil)
	b.equal("download", string(raw), "Sonderzeichen\n")
	b.root("rm '" + p + "/html/sub dir/[x]*.txt'; echo bleibt > " + p + "/html/other")
	b.finish(b.start("/api/restore/path", obj{"target": target, "snapshot": snap, "path": entries[0].Path}), "success")
	b.equal("single file", b.root("cat '"+p+"/html/sub dir/[x]*.txt' "+p+"/html/other"), "Sonderzeichen\nbleibt")

	// Die Datenbank aus ihrem Export.
	b.postgres(p+"-db-1", "delete from t")
	b.finish(b.start("/api/restore", with(obj{"dumps": true})), "success")
	b.equal("rows", b.postgres(p+"-db-1", "select string_agg(v, ',' order by v) from t"), "eins,zwei")

	// Das ganze Projekt über das laufende, mit Sicherheits-Snapshot.
	b.postgres(p+"-db-1", "insert into t values ('spaeter')")
	b.root("rm " + p + "/html/other")
	b.finish(b.start("/api/restore", with(obj{"safety": true, "config": true, "images": true, "containers": true, "data": true})), "success")
	b.checkBlog(p, p)
	// Es darf nur das benutzte Image übrig bleiben und genau einen Sicherheits-Snapshot geben.
	if n := len(strings.Fields(b.docker("images", "-q", "stackarche/"+p+"-web-1"))); n != 1 {
		t.Fatalf("only the image in use may stay, got %d", n)
	}
	safe := 0
	for _, s := range b.snapshots(target) {
		if s.Safety {
			safe++
		}
	}
	if safe != 1 {
		t.Fatalf("want one safety snapshot, got %d", safe)
	}
}

// keys sucht in der Beschreibung eines Snapshots die Kennungen der Daten, die part enthalten.
func (b *box) keys(target, snap, part string) []string {
	b.t.Helper()
	var m struct{ Data []struct{ Key string } }
	b.get("/api/targets/"+target+"/snapshots/"+snap+"/manifest", &m)
	var out []string
	for _, d := range m.Data {
		if strings.Contains(d.Key, part) {
			out = append(out, d.Key)
		}
	}
	if len(out) == 0 {
		b.t.Fatalf("no data %q in %+v", part, m)
	}
	return out
}

// TestFailures prüft, dass nichts verloren geht, wenn etwas schiefläuft.
func TestFailures(t *testing.T) {
	t.Parallel()
	b := newBox(t, "failures")
	c := b.name + "-app"
	// Container mit zwei Ordnern und 150 MB Zufallsdaten, damit eine Sicherung lange genug dauert.
	b.write("app/keep.txt", "wichtig\n")
	b.write("gone/x", "x")
	b.docker("run", "-d", "--name", c, "-v", b.dir+"/app:/app", "-v", b.dir+"/gone:/gone", "-v", b.name+"-vol:/vol", "alpine:3.21",
		"sh", "-c", "trap 'exit 0' TERM; dd if=/dev/urandom of=/vol/big bs=1M count=150 2>/dev/null; touch /vol/ready; while :; do sleep 0.2; done")
	b.wait("test data", time.Minute, func() bool { _, err := try("exec", c, "test", "-e", "/vol/ready"); return err == nil })
	data := obj{"data": true}
	project := "container:" + c

	// Die Festplatte ist abgezogen und hinterlässt einen leeren Ordner. Dort darf nichts geschrieben werden.
	usb := b.target(true, obj{"type": "usb", "path": b.dir + "/usb/sa"})
	b.root("mv usb usb-weg; mkdir -p usb/sa")
	r := b.backup("failed", job(project, "stop", data, usb))
	if !strings.Contains(r.Message, "Kennung") {
		t.Fatalf("message %q", r.Message)
	}
	b.equal("empty folder", b.root("ls -A usb/sa | wc -l"), "0")
	// Ein zweites Ziel bekommt trotzdem sein Backup.
	inside := b.target(true, obj{"name": "innen", "type": "local", "path": b.dir + "/app/backup"})
	b.backup("warning", job(project, "live", data, usb, inside))
	b.root("rm -rf usb; mv usb-weg usb")

	// Das Ziel liegt im gesicherten Ordner: Weder Sicherung noch Wiederherstellung dürfen es anfassen. Ein
	// fehlender Ordner ist nur eine Warnung.
	b.root("rm -rf gone; echo zuviel > app/neu.txt")
	b.backup("warning", job(project, "live", data, inside))
	snap := b.snapshots(inside)[0].ID
	b.finish(b.start("/api/restore", obj{"target": inside, "snapshot": snap, "data": true, "dataKeys": b.keys(inside, snap, "dir-app")}), "warning")
	if n := len(b.snapshots(inside)); n != 2 {
		t.Fatalf("the restore damaged the backups: %d snapshots left", n)
	}
	b.finish(b.start("/api/targets/"+inside+"/check", nil), "success")

	// Abbrechen startet den Container wieder.
	id := b.start("/api/backup", job(project, "stop", data, usb))
	b.wait("container is stopped", time.Minute, func() bool { return !b.running(c) })
	b.post("/api/runs/"+id+"/cancel", nil, nil)
	b.finish(id, "canceled")
	if !b.running(c) {
		t.Fatal("container must run after canceling")
	}

	// Das Ziel ist voll: Ein 30 MB kleines Laufwerk im Arbeitsspeicher spielt die volle Platte.
	small := b.name + "-small"
	b.docker("volume", "create", "--opt", "type=tmpfs", "--opt", "device=tmpfs", "--opt", "o=size=30m", small)
	b.docker("run", "-d", "--name", b.name+"-hold", "-v", small+":/x", "alpine:3.21", "sleep", "600")
	full := b.target(true, obj{"name": "klein", "type": "local", "path": b.docker("volume", "inspect", "-f", "{{.Mountpoint}}", small) + "/sa"})
	r = b.backup("failed", job(project, "stop", data, full))
	if !strings.Contains(fmt.Sprint(r.Items, r.Message), "voll") {
		t.Fatalf("message %q %+v", r.Message, r.Items)
	}
	// Auch dann muss der Container wieder laufen.
	if !b.running(c) {
		t.Fatal("container must run after a failed backup")
	}

	// StackArche wird mittendrin hart beendet und bringt beim nächsten Start alles in Ordnung.
	b.docker("exec", c, "sh", "-c", "dd if=/dev/urandom of=/vol/big bs=1M count=150 2>/dev/null")
	b.start("/api/backup", job(project, "stop", data, usb))
	b.wait("container is stopped", time.Minute, func() bool { return !b.running(c) })
	b.docker("kill", b.name)
	if b.running(c) {
		t.Fatal("test is pointless, the container already runs")
	}
	b.docker("start", b.name)
	b.connect()
	b.wait("container is started again", 40*time.Second, func() bool { return b.running(c) })
	b.post("/api/login", obj{"user": "admin", "password": login}, nil)
	b.backup("success", job(project, "live", data, usb)) // Docker hat den fehlenden Ordner wieder angelegt
	// Es dürfen keine Hilfscontainer übrig bleiben.
	if out := b.docker("ps", "-a", "--filter", "label=io.stackarche.helper-of", "--format", "{{.Names}} {{.Mounts}}"); strings.Contains(out, b.dir) {
		t.Fatalf("helpers left behind: %s", out)
	}
}

// remote sichert auf einen Server, kopiert auf ein zweites Ziel und stellt von beiden wieder her.
func remote(t *testing.T, scenario string, serve func(b *box) obj) {
	b := newBox(t, scenario)
	// Container mit Testdaten, dazu ihre Prüfsummen.
	c := b.name + "-app"
	b.docker("run", "-d", "--name", c, "-v", b.name+"-vol:/vol", "alpine:3.21", "sh", "-c", "trap 'exit 0' TERM; while :; do sleep 0.2; done")
	b.docker("exec", c, "sh", "-c", "echo eins > /vol/a; dd if=/dev/urandom of=/vol/b bs=1M count=20 2>/dev/null")
	sum := b.docker("exec", c, "sha256sum", "/vol/a", "/vol/b")
	// Server starten und zusätzlich ein Ziel auf diesem Rechner anlegen.
	conf := serve(b)
	conf["path"] = "ordner/stackarche"
	far := b.target(true, conf)
	near := b.target(true, obj{"name": "lokal", "type": "local", "path": b.dir + "/backup"})
	r := b.backup("success", job("container:"+c, "stop", everything, far, near))
	if len(r.Items) != 2 {
		t.Fatalf("items %+v", r.Items)
	}
	// Aus beiden Zielen zurückholen: Inhalt gleich, überzählige Dateien weg.
	for _, target := range []string{far, near} {
		b.docker("exec", c, "sh", "-c", "rm /vol/a; echo x > /vol/b; echo y > /vol/c")
		list := b.snapshots(target)
		if len(list) != 1 {
			t.Fatalf("snapshots %+v", list)
		}
		b.finish(b.start("/api/restore", obj{"target": target, "snapshot": list[0].ID, "data": true, "containers": true, "images": true, "start": true}), "success")
		b.equal("content", b.docker("exec", c, "sha256sum", "/vol/a", "/vol/b"), sum)
		b.equal("files", b.docker("exec", c, "ls", "/vol"), "a\nb")
	}
	// Ein falsches Passwort muss abgelehnt werden.
	conf["name"], conf["password"] = "falsch", "falsches-passwort"
	if code, _ := b.send("POST", "/api/targets", obj{"target": conf, "create": true}); code == 200 {
		t.Fatal("a wrong server password must be refused")
	}
}

// server startet einen Testserver und liefert seine Adresse.
func (b *box) server(args ...string) string {
	b.t.Helper()
	name := b.name + "-server"
	b.docker(append([]string{"run", "-d", "--name", name}, args...)...)
	time.Sleep(2 * time.Second)
	return b.docker("inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", name)
}

// TestWebDAV: Ziel auf einem WebDAV-Server, den rclone bereitstellt.
func TestWebDAV(t *testing.T) {
	t.Parallel()
	remote(t, "webdav", func(b *box) obj {
		ip := b.server("--entrypoint", "rclone", image(), "serve", "webdav", "/srv", "--addr", ":80", "--user", "u", "--pass", "pw-1234")
		return obj{"type": "webdav", "url": "http://" + ip, "user": "u", "password": "pw-1234"}
	})
}

// TestSFTP: Ziel auf einem SFTP-Server, den rclone bereitstellt.
func TestSFTP(t *testing.T) {
	t.Parallel()
	remote(t, "sftp", func(b *box) obj {
		ip := b.server("--entrypoint", "rclone", image(), "serve", "sftp", "/srv", "--addr", ":2022", "--user", "u", "--pass", "pw-1234")
		return obj{"type": "sftp", "host": ip, "port": 2022, "user": "u", "password": "pw-1234"}
	})
}

// TestSMB: Ziel auf einer Windows-Freigabe, die Samba bereitstellt.
func TestSMB(t *testing.T) {
	t.Parallel()
	remote(t, "smb", func(b *box) obj {
		ip := b.server("alpine:3.21", "sh", "-ec", `apk add -q samba; mkdir -p /srv; chmod 777 /srv; adduser -D u; printf 'pw-1234\npw-1234\n' | smbpasswd -s -a u
printf '[global]\nserver min protocol = SMB2\n[Backup]\npath=/srv\nwritable=yes\nvalid users=u\n' > /etc/samba/smb.conf; exec smbd -F --no-process-group`)
		b.wait("samba answers", time.Minute, func() bool {
			_, err := try("exec", b.name+"-server", "sh", "-c", "nc -z 127.0.0.1 445")
			return err == nil
		})
		return obj{"type": "smb", "host": ip, "share": "Backup", "user": "u", "password": "pw-1234"}
	})
}

// TestMariaDB prüft die zweite Art von Datenbank-Export, mit Sonderzeichen im Passwort.
func TestMariaDB(t *testing.T) {
	t.Parallel()
	b := newBox(t, "mariadb")
	c := b.name + "-db"
	b.docker("run", "-d", "--name", c, "-e", "MARIADB_ROOT_PASSWORD=ma'ria $x", "-e", "MARIADB_DATABASE=app", "-v", b.name+"-vol:/var/lib/mysql", "mariadb:11")
	// sql wartet auf die Datenbank und führt einen Befehl aus.
	sql := func(q string) string {
		b.t.Helper()
		b.wait("mariadb", 90*time.Second, func() bool {
			_, err := try("exec", "-e", "MYSQL_PWD=ma'ria $x", c, "mariadb", "-h127.0.0.1", "-uroot", "-e", "select 1")
			return err == nil
		})
		return b.docker("exec", "-e", "MYSQL_PWD=ma'ria $x", c, "mariadb", "-uroot", "app", "-Ne", q)
	}
	// Daten anlegen, exportieren, löschen und zurückholen.
	sql("create table t(v text); insert into t values ('Größe')")
	target := b.target(true, obj{"type": "local", "path": b.dir + "/backup"})
	b.backup("success", job("container:"+c, "live", obj{"dumps": true, "config": true}, target))
	sql("delete from t")
	b.finish(b.start("/api/restore", obj{"target": target, "snapshot": b.snapshots(target)[0].ID, "dumps": true}), "success")
	b.equal("rows", sql("select v from t"), "Größe")
	// Das Passwort darf nicht im Protokoll stehen.
	if strings.Contains(b.logs(b.lastRun()), "ma'ria") {
		t.Fatal("the log contains a password")
	}

	// Die Aufbewahrung löscht nur Snapshots der eigenen Aufgabe.
	var saved struct{ ID string }
	j := job("container:"+c, "live", obj{"config": true}, target)
	j["retention"] = obj{"last": 1}
	b.post("/api/jobs", j, &saved)
	b.finish(b.start("/api/jobs/"+saved.ID+"/run", nil), "success")
	b.finish(b.start("/api/jobs/"+saved.ID+"/run", nil), "success")
	if n := len(b.snapshots(target)); n != 2 {
		t.Fatalf("want one snapshot by hand and one of the job, got %d", n)
	}
}

// TestAccess prüft ein vergessenes Passwort und HTTPS.
func TestAccess(t *testing.T) {
	t.Parallel()
	b := newBox(t, "access")
	// Neues Passwort erzeugen. Das alte gilt nicht mehr, das neue schon.
	out := strings.Fields(b.docker("exec", b.name, "stackarche", "reset-password"))
	b.refuse("/api/login", obj{"user": "admin", "password": login}, "falsch")
	b.post("/api/login", obj{"user": "admin", "password": out[len(out)-1]}, nil)

	// Mit HTTPS und anderem Port neu starten.
	b.docker("rm", "-f", b.name)
	b.docker("run", "-d", "--name", b.name, "-e", "STACKARCHE_HTTPS=true", "-e", "STACKARCHE_PORT=9443", "-p", "127.0.0.1::9443",
		"-v", "/var/run/docker.sock:/var/run/docker.sock", "-v", b.name+"-data:/data", image())
	c := http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 5 * time.Second} // das Zertifikat ist absichtlich selbst ausgestellt
	// Die Einstellungen sind noch da, deshalb ist setup false.
	b.wait("HTTPS answers", 30*time.Second, func() bool {
		res, err := c.Get("https://" + strings.Fields(b.docker("port", b.name, "9443"))[0] + "/api/status")
		if err != nil {
			return false
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return strings.Contains(string(raw), `"https":true`) && strings.Contains(string(raw), `"setup":false`)
	})
	// Die Selbstprüfung muss auch mit HTTPS funktionieren.
	b.docker("exec", b.name, "stackarche", "healthcheck")
}

// TestUSB zieht eine Festplatte ab, die unter anderem Gerätenamen zurückkommt. Dafür ist der Ordner
// /share/external einer QNAP nötig, deshalb läuft der Test nur mit Erlaubnis.
func TestUSB(t *testing.T) {
	if os.Getenv("SATEST_SHARE") == "" {
		t.Skip("set SATEST_SHARE=1 to allow creating /share/external on this machine")
	}
	t.Parallel()
	b := newBox(t, "usb")
	// disk führt einen Befehl im Ordner der externen Platten aus.
	disk := func(script string) {
		b.docker("run", "--rm", "-v", "/share:/share", "alpine:3.21", "sh", "-ec", "cd /share/external; "+script)
	}
	// Ordner anlegen, der die Festplatte spielt, und am Ende entfernen.
	b.docker("run", "--rm", "-v", "/share:/share", "alpine:3.21", "mkdir", "-p", "/share/external/SATEST1_1")
	t.Cleanup(func() { disk("rm -rf SATEST1_1 SATEST2_1") })
	c := b.name + "-app"
	b.docker("run", "-d", "--name", c, "alpine:3.21", "sleep", "600")
	// Eine nicht vorhandene Platte wird abgelehnt.
	b.refuse("/api/targets", obj{"create": true, "target": obj{"name": "x", "type": "usb", "path": "/share/external/SATEST9_1/sa", "repoPassword": secret}}, "SATEST9_1")
	target := b.target(true, obj{"type": "usb", "path": "/share/external/SATEST1_1/sa"})
	// Umbenennen spielt das neue Anstecken nach. Das Backup muss die Platte trotzdem finden.
	disk("mv SATEST1_1 SATEST2_1")
	b.backup("success", job("container:"+c, "live", obj{"config": true}, target))
	disk("test ! -e SATEST1_1")
}

// lastRun liefert die Kennung des neuesten Laufs.
func (b *box) lastRun() string {
	b.t.Helper()
	var list []run
	b.get("/api/runs", &list)
	return list[0].ID
}
