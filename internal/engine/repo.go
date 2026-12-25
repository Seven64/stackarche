package engine

// ssh und knownhosts werden für den Schlüssel von SFTP-Servern gebraucht.
import (
	"bytes"         // Daten im Arbeitsspeicher
	"context"       // Abbruch und Fristen weitergeben
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"fmt"           // Texte zusammensetzen
	"io"            // Datenströme
	"net"           // Netzwerkverbindungen
	"net/url"       // Webadressen
	"os/exec"       // andere Programme starten
	"path"          // Pfade mit /
	"sort"          // Listen sortieren
	"strconv"       // Zahlen und Texte umwandeln
	"strings"       // Texte durchsuchen und zerlegen
	"time"          // Uhrzeit und Dauer

	"golang.org/x/crypto/ssh"            // SSH-Verbindungen
	"golang.org/x/crypto/ssh/knownhosts" // Schlüssel bekannter SSH-Server

	"github.com/Seven64/stackarche/internal/helpercmd" // Befehle im Hilfscontainer
	"github.com/Seven64/stackarche/internal/model"     // gemeinsame Datentypen
	"github.com/Seven64/stackarche/internal/store"     // Datenbank
)

// So lange darf ein Ziel für eine Antwort brauchen.
const probeTimeout = 90 * time.Second

// usbRoot ist der Ordner, in dem QNAP externe Festplatten einbindet.
const usbRoot = "/share/external"

// Fehler, bei denen der Benutzer selbst etwas tun kann.
var (
	ErrNoRepo        = errors.New("no backup repository")  // am Ziel liegt noch kein Backup
	ErrWrongPassword = errors.New("wrong backup password") // Backup-Passwort passt nicht
)

// access beschreibt, wie ein Hilfscontainer an ein Backup-Ziel kommt.
type access struct {
	repo   string            // Adresse für restic
	pass   string            // Pfad der Passwortdatei im Hilfscontainer
	mounts []mount           // einzubindende Ordner
	guard  []string          // vorangestellter Befehl, der die Festplatte prüft
	rclone string            // Abschnitt für rclone.conf
	files  map[string][]byte // geheime Dateien
}

// obscure verschleiert ein Passwort so, wie es rclone.conf erwartet. Das ist keine Verschlüsselung.
var obscure = func(s string) (string, error) {
	cmd := exec.Command("rclone", "obscure", "-")
	// Das Passwort kommt über die Eingabe und steht so in keiner Befehlszeile.
	cmd.Stdin = strings.NewReader(s)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// repoAccess stellt den Zugang zusammen. slot hält zwei Ziele auseinander, wenn ein Hilfscontainer beide
// braucht.
func repoAccess(t model.Target, slot string) (access, error) {
	// Backup-Passwort als Datei.
	a := access{pass: secretDir + "/pass-" + slot, files: map[string][]byte{}}
	a.files[a.pass] = []byte(t.RepoPassword)
	// Zeilenumbrüche könnten fremde Einstellungen in die Konfiguration schmuggeln.
	for _, v := range []string{t.Host, t.Share, t.Domain, t.URL, t.User, t.Path} {
		if strings.ContainsAny(v, "\r\n\x00") {
			return a, errors.New("line breaks are not allowed in target settings")
		}
	}
	// Ordner oder USB: direkt einbinden und die Kennung prüfen lassen.
	if t.OnHost() {
		dir := "/repo/" + slot
		a.repo = dir
		a.mounts = []mount{{Type: "bind", Source: t.Path, Target: dir}}
		a.guard = []string{"stackarche", "internal", "guard", dir, t.ID}
		return a, nil
	}
	// Alles andere läuft über rclone. Dafür entsteht ein Abschnitt mit eigenem Namen.
	name := "sa" + slot
	conf := []string{"[" + name + "]"}
	// set fügt eine Einstellung hinzu, wenn sie nicht leer ist.
	set := func(k, v string) {
		if v != "" {
			conf = append(conf, k+" = "+v)
		}
	}
	remote := strings.Trim(t.Path, "/")
	port := ""
	if t.Port > 0 {
		port = strconv.Itoa(t.Port)
	}
	switch t.Type {
	// SMB: Die Freigabe ist der erste Teil des Pfads.
	case model.TargetSMB:
		set("type", "smb")
		set("host", t.Host)
		set("port", port)
		set("domain", t.Domain)
		remote = path.Join(strings.Trim(t.Share, "/"), remote)
	// WebDAV: allgemeine Einstellung, passt für die meisten Server.
	case model.TargetWebDAV:
		set("type", "webdav")
		set("url", t.URL)
		set("vendor", "other")
	// SFTP: ohne Shell-Befehle auf dem Server.
	case model.TargetSFTP:
		set("type", "sftp")
		set("host", t.Host)
		set("port", port)
		set("shell_type", "none")
		// Ohne bekannten Serverschlüssel keine Verbindung, sonst könnte sich ein fremder Server ausgeben.
		if t.HostKey == "" {
			return a, errors.New("the SFTP server's key is unknown")
		}
		hosts := secretDir + "/known_hosts-" + slot
		a.files[hosts] = []byte(t.HostKey + "\n")
		set("known_hosts_file", hosts)
		// SSH-Schlüssel statt Passwort. Windows-Zeilenenden werden entfernt.
		if t.PrivateKey != "" {
			key := secretDir + "/key-" + slot
			a.files[key] = []byte(strings.TrimSpace(strings.ReplaceAll(t.PrivateKey, "\r", "")) + "\n")
			set("key_file", key)
		}
		// Ein Pfad mit / am Anfang gilt ab der Wurzel des Servers, sonst ab dem Benutzerordner.
		if strings.HasPrefix(t.Path, "/") {
			remote = "/" + remote
		}
	default:
		return a, fmt.Errorf("unknown target type %q", t.Type)
	}
	// Benutzer und verschleiertes Passwort.
	set("user", t.User)
	if t.Password != "" {
		p, err := obscure(t.Password)
		if err != nil {
			return a, fmt.Errorf("rclone: %w", err)
		}
		set("pass", p)
	}
	// Fertiger Konfigurationsabschnitt und Adresse für restic.
	a.rclone = strings.Join(conf, "\n") + "\n"
	a.repo = "rclone:" + name + ":" + remote
	return a, nil
}

// restic startet restic für ein Ziel im Hilfscontainer h. Ein zweiter Zugang dient bei `restic copy` als
// Quelle.
func (e *Engine) restic(ctx context.Context, h helper, a access, from *access, args ...string) error {
	// Ist das Ziel gerade gesperrt, bis zu 2 Minuten lang erneut versuchen.
	argv := append([]string{"restic", "-r", a.repo, "--password-file", a.pass, "--retry-lock", "2m"}, args...)
	all := []access{a}
	if from != nil {
		argv = append(argv, "--from-repo", from.repo, "--from-password-file", from.pass)
		all = append(all, *from)
	}
	files := map[string][]byte{}
	conf := ""
	// Prüfbefehle voranstellen, Ordner, Konfiguration und Dateien zusammenführen.
	for _, x := range all {
		argv = append(append([]string{}, x.guard...), argv...)
		h.Mounts = append(h.Mounts, x.mounts...)
		conf += x.rclone
		for k, v := range x.files {
			files[k] = v
		}
	}
	files[secretDir+"/rclone.conf"] = []byte(conf)
	h.Files = files
	// Gemeinsamer Zwischenspeicher beschleunigt spätere Läufe.
	h.Mounts = append(h.Mounts, mount{Type: "volume", Source: cacheVolume, Target: "/cache"})
	// Einstellungen: Zwischenspeicher, rclone-Konfiguration, Zeitgrenze, eine Fortschrittsmeldung pro
	// Sekunde, sparsamer Umgang mit Arbeitsspeicher.
	h.Env = append(h.Env, "RESTIC_CACHE_DIR=/cache", "RCLONE_CONFIG="+secretDir+"/rclone.conf",
		"RCLONE_CONTIMEOUT=20s", "RESTIC_PROGRESS_FPS=1", "GOGC=50", "HOME=/root")
	// Erstes Wort ist das Programm, der Rest sind Argumente.
	h.Entrypoint, h.Cmd = argv[:1], argv[1:]
	return e.explain(e.run(ctx, h))
}

// onTarget ist die Kurzform für den üblichen Fall mit einem Ziel.
func (e *Engine) onTarget(ctx context.Context, t model.Target, h helper, args ...string) error {
	a, err := repoAccess(t, "a")
	if err != nil {
		return err
	}
	return e.restic(ctx, h, a, nil, args...)
}

// output sammelt die Ausgabe eines restic-Befehls ein.
func (e *Engine) output(ctx context.Context, t model.Target, args ...string) ([]byte, error) {
	var buf bytes.Buffer
	err := e.onTarget(ctx, t, helper{Stdout: &buf}, args...)
	return buf.Bytes(), err
}

// explain macht aus technischen Fehlern Meldungen, mit denen man etwas anfangen kann.
func (e *Engine) explain(err error) error {
	// Kein Fehler oder ein Abbruch: unverändert lassen.
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	if sourceMissing(err) {
		return e.errorf("Der Zielordner ist nicht da. Ist die Festplatte angeschlossen? (%w)", "The target folder is missing. Is the disk connected? (%w)", err)
	}
	// Alles Weitere betrifft nur Fehler aus dem Hilfscontainer.
	var x *exitError
	if !errors.As(err, &x) {
		return err
	}
	low := strings.ToLower(x.Stderr)
	// Bekannte Exit-Codes von restic: 10 kein Backup vorhanden, 11 gesperrt, 12 falsches Passwort.
	switch {
	case x.Code == helpercmd.ExitNoMarker:
		return e.errorf("Am Zielordner fehlt die StackArche-Kennung. Vermutlich ist die Festplatte nicht oder eine andere angeschlossen.",
			"The target folder does not carry StackArche's marker. The disk is probably not connected, or it is a different one.")
	case x.Code == 10:
		return fmt.Errorf("%s: %w", e.T("Hier liegt noch kein StackArche-Backup", "There is no StackArche backup here yet"), ErrNoRepo)
	case x.Code == 12:
		return fmt.Errorf("%s: %w", e.T("Das Backup-Passwort ist falsch", "The backup password is wrong"), ErrWrongPassword)
	case x.Code == 11:
		return e.errorf("Das Backup-Ziel ist gerade gesperrt. Läuft dort ein anderes Backup? (%w)", "The backup target is locked. Is another backup using it? (%w)", err)
	// Volle Ziele melden sich je nach Art unterschiedlich.
	case strings.Contains(low, "no space left") || strings.Contains(low, "disk full") || strings.Contains(low, "quota exceeded"):
		return e.errorf("Das Backup-Ziel ist voll (%w)", "The backup target is full (%w)", err)
	}
	return err
}

// lastMessage sucht die nützlichste Zeile in der Fehlerausgabe von restic.
func lastMessage(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	last := ""
	// Von hinten nach vorn suchen.
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		// restic meldet sich teils als JSON. Dann den Text herausholen.
		if strings.HasPrefix(l, "{") {
			var m struct {
				Message string `json:"message"`
				Error   struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(l), &m) == nil {
				l = strings.TrimSpace(m.Message)
				if l == "" {
					l = m.Error.Message
				}
			}
		}
		// Eine Zeile mit „Fatal:“ ist immer die beste. Sonst gilt die letzte nicht leere Zeile.
		if strings.HasPrefix(l, "Fatal:") {
			return strings.TrimSpace(strings.TrimPrefix(l, "Fatal:"))
		}
		if last == "" {
			last = l
		}
	}
	return last
}

// checkRepo prüft, ob das Ziel erreichbar ist und sich öffnen lässt.
func (e *Engine) checkRepo(ctx context.Context, t model.Target) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	// Die Konfiguration des Backups lesen. Das klappt nur mit richtigem Passwort.
	_, err := e.output(ctx, t, "cat", "config", "--no-lock")
	if errors.Is(err, context.DeadlineExceeded) {
		return e.errorf("Das Ziel antwortet nicht", "The target does not answer")
	}
	return err
}

// ready liefert das Ziel so, wie es jetzt benutzbar ist. Eine USB-Festplatte, die unter anderem Gerätenamen
// auftaucht, wird an ihrer Kennung gefunden.
func (e *Engine) ready(ctx context.Context, t model.Target) (model.Target, error) {
	err := e.checkRepo(ctx, t)
	// Alles in Ordnung oder keine USB-Festplatte: fertig.
	if err == nil || t.Type != model.TargetUSB || !strings.HasPrefix(t.Path, usbRoot+"/") {
		return t, err
	}
	// Bei falschem Passwort oder fehlendem Backup hilft Suchen nicht.
	var x *exitError
	if errors.Is(err, ErrWrongPassword) || errors.Is(err, ErrNoRepo) || (errors.As(err, &x) && x.Code != helpercmd.ExitNoMarker) {
		return t, err
	}
	// Alle externen Festplatten nach der Kennung durchsuchen.
	var out bytes.Buffer
	h := helper{
		Entrypoint: []string{"stackarche"}, Cmd: []string{"internal", "find", "/scan", t.ID}, Stdout: &out,
		Mounts: []mount{{Type: "bind", Source: usbRoot, Target: "/scan", ReadOnly: true}},
	}
	if e.run(ctx, h) != nil {
		return t, err // hilfreich ist die erste Meldung
	}
	// Neuen Pfad benutzen und erneut prüfen.
	t.Path = path.Join(usbRoot, strings.TrimSpace(out.String()))
	return t, e.checkRepo(ctx, t)
}

// SaveTarget prüft ein neues oder geändertes Ziel und speichert es. Mit create wird ein fehlendes Backup
// angelegt.
func (e *Engine) SaveTarget(ctx context.Context, t model.Target, create bool) (model.Target, error) {
	if err := e.validateTarget(&t); err != nil {
		return t, err
	}
	// Neues Ziel: Kennung und Zeitpunkt vergeben.
	if t.ID == "" {
		t.ID, t.CreatedAt = NewID(), time.Now()
	}
	// SFTP: Serverschlüssel beim ersten Mal abfragen und festhalten.
	if t.Type == model.TargetSFTP && t.HostKey == "" {
		key, err := scanHostKey(ctx, t)
		if err != nil {
			return t, e.errorf("SFTP-Server nicht erreichbar: %w", "SFTP server not reachable: %w", err)
		}
		t.HostKey = key
	}
	// Ordner und USB: Ordner vorbereiten und kennzeichnen.
	if t.OnHost() {
		if err := e.prepareFolder(ctx, &t, create); err != nil {
			return t, err
		}
	}
	// Zugang prüfen. Gibt es dort noch kein Backup, wird es mit „restic init“ angelegt.
	err := e.checkRepo(ctx, t)
	if errors.Is(err, ErrNoRepo) && create {
		ictx, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()
		if _, err = e.output(ictx, t, "init"); err == nil {
			err = e.checkRepo(ctx, t)
		}
	}
	if err != nil {
		return t, err
	}
	// Erst speichern, wenn alles geklappt hat.
	e.forgetSnapshots(t.ID)
	return t, e.S.Put(store.Targets, t.ID, t)
}

// validateTarget prüft die Eingaben und sammelt alle Fehler auf einmal.
func (e *Engine) validateTarget(t *model.Target) error {
	// need verlangt ein ausgefülltes Feld.
	need := func(v, de, en string) error {
		if strings.TrimSpace(v) == "" {
			return e.errorf("Bitte ausfüllen: "+de, "Please fill in: "+en)
		}
		return nil
	}
	errs := []error{need(t.Name, "Name", "name"), need(t.RepoPassword, "Backup-Passwort", "backup password")}
	switch t.Type {
	// Ordner: vollständiger Pfad, nicht das ganze System. Ein Doppelpunkt würde die Angabe für Docker
	// zerreißen.
	case model.TargetLocal, model.TargetUSB:
		t.Path = path.Clean(t.Path)
		if !path.IsAbs(t.Path) || t.Path == "/" || strings.Contains(t.Path, ":") {
			errs = append(errs, e.errorf("Der Ordner muss mit / beginnen, z. B. /share/Backup/stackarche", "The folder must start with /, for example /share/Backup/stackarche"))
		}
	case model.TargetSMB:
		errs = append(errs, need(t.Host, "Server", "server"), need(t.Share, "Freigabe", "share"))
	// WebDAV: gültige Adresse ohne eingebettetes Passwort.
	case model.TargetWebDAV:
		u, err := url.Parse(t.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, e.errorf("Die WebDAV-Adresse muss mit http:// oder https:// beginnen", "The WebDAV address must start with http:// or https://"))
		} else if u.User != nil {
			errs = append(errs, e.errorf("Benutzer und Passwort bitte in die eigenen Felder eintragen, nicht in die Adresse", "Please enter user and password in their own fields, not in the address"))
		}
	case model.TargetSFTP:
		errs = append(errs, need(t.Host, "Server", "server"), need(t.User, "Benutzer", "user"))
	default:
		errs = append(errs, e.errorf("Unbekannte Zielart", "Unknown target type"))
	}
	return errors.Join(errs...)
}

// prepareFolder stellt sicher, dass der Ordner auf einem echten Laufwerk liegt, legt ihn auf Wunsch an und
// kennzeichnet ihn. Ein schon gekennzeichneter Ordner behält seine Kennung.
func (e *Engine) prepareFolder(ctx context.Context, t *model.Target, create bool) error {
	if root, ok, err := e.volumeRoot(ctx, t.Path); err != nil {
		return err
	} else if !ok {
		return e.errorf("%s gibt es auf dieser NAS nicht. Ist die Festplatte angeschlossen?", "%s does not exist on this NAS. Is the disk connected?", root)
	}
	// Der Hilfsbefehl mark schreibt oder liest die Kennung.
	h := helper{Entrypoint: []string{"stackarche"}, Cmd: []string{"internal", "mark", "/repo", t.ID}}
	// Binds legt einen fehlenden Ordner an, Mounts nicht.
	if create {
		h.Binds = []string{t.Path + ":/repo"}
	} else {
		h.Mounts = []mount{{Type: "bind", Source: t.Path, Target: "/repo"}}
	}
	var out bytes.Buffer
	h.Stdout = &out
	if err := e.explain(e.run(ctx, h)); err != nil {
		return err
	}
	id := strings.TrimSpace(out.String())
	// Neue Kennung geschrieben: fertig.
	if id == t.ID {
		return nil
	}
	// Der Ordner hatte schon eine Kennung. Gehört sie zu einem bekannten Ziel, wäre es doppelt.
	var known model.Target
	if ok, err := e.S.Get(store.Targets, id, &known); err != nil {
		return err
	} else if ok {
		return e.errorf("Dieser Ordner gehört schon zum Ziel „%s“", "This folder already belongs to target “%s”", known.Name)
	}
	t.ID = id // nach einer Neuinstallation wieder verbunden
	return nil
}

// volumeRoot liefert den oberen Teil eines Pfads, den es schon geben muss, zum Beispiel
// /share/CACHEDEV1_DATA. Sonst würde Docker den Ordner auf dem kleinen Systemlaufwerk der NAS anlegen.
func (e *Engine) volumeRoot(ctx context.Context, p string) (string, bool, error) {
	root := rootOf(p)
	_, ok, err := e.probe(ctx, root)
	return root, ok, err
}

// rootOf nimmt die ersten zwei Teile eines Pfads, bei USB-Festplatten drei.
func rootOf(p string) string {
	parts := strings.Split(strings.Trim(path.Clean(p), "/"), "/")
	n := min(2, max(1, len(parts)-1))
	if strings.HasPrefix(p, usbRoot+"/") {
		n = min(3, len(parts))
	}
	return "/" + strings.Join(parts[:n], "/")
}

// scanHostKey fragt einen SSH-Server nach seinem Schlüssel, der dann festgehalten wird.
func scanHostKey(ctx context.Context, t model.Target) (string, error) {
	// Standardport von SSH ist 22.
	port := t.Port
	if port == 0 {
		port = 22
	}
	// Verbinden, mit Zeitgrenzen.
	addr := net.JoinHostPort(t.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	line := ""
	// Beim Verbindungsaufbau nennt der Server seinen Schlüssel. Danach wird absichtlich abgebrochen, eine
	// Anmeldung ist nicht nötig.
	_, _, _, err = ssh.NewClientConn(conn, addr, &ssh.ClientConfig{User: "stackarche", HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		line = knownhosts.Line([]string{knownhosts.Normalize(addr)}, k)
		return errors.New("key received")
	}})
	if line == "" {
		return "", err
	}
	return line, nil
}

// Fingerprint liefert den lesbaren Fingerabdruck eines festgehaltenen Schlüssels.
func Fingerprint(line string) string {
	_, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}

// Unlock entfernt Sperren, die ein unterbrochenes Backup hinterlassen hat.
func (e *Engine) Unlock(ctx context.Context, t model.Target) error {
	_, err := e.output(ctx, t, "unlock", "--remove-all")
	return err
}

// --- Snapshots ---

// resticSnapshot ist ein Eintrag, wie ihn restic ausgibt.
type resticSnapshot struct {
	ID       string    `json:"id"`       // Kennung
	Time     time.Time `json:"time"`     // Zeitpunkt
	Hostname string    `json:"hostname"` // Rechnername
	Tags     []string  `json:"tags"`     // Merkmale
	// Mengenangaben, bei älteren Snapshots leer.
	Summary struct {
		Processed int64 `json:"total_bytes_processed"`
		Added     int64 `json:"data_added"`
	} `json:"summary"`
}

// parseSnapshots macht aus der Ausgabe von restic die Liste für StackArche.
func parseSnapshots(raw []byte) ([]model.Snapshot, error) {
	var in []resticSnapshot
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	out := []model.Snapshot{}
	for _, s := range in {
		m := model.Snapshot{ID: s.ID, Time: s.Time, Host: s.Hostname, Size: s.Summary.Processed, Added: s.Summary.Added}
		// Merkmale wie project=… und run=… auswerten.
		for _, tag := range s.Tags {
			k, v, _ := strings.Cut(tag, "=")
			switch k {
			case "project":
				m.ProjectID = v
			case "run":
				m.RunID = v
			case "job":
				m.JobID = v
			case "safety":
				m.Safety = true
			}
		}
		// Snapshots ohne Projekt gehören nicht hierher.
		if m.ProjectID != "" {
			out = append(out, m)
		}
	}
	// Neueste zuerst.
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// Snapshots listet die Projekt-Snapshots eines Ziels auf, die neuesten zuerst.
func (e *Engine) Snapshots(ctx context.Context, t model.Target, fresh bool) ([]model.Snapshot, error) {
	// Eine höchstens 5 Minuten alte Liste genügt, außer fresh verlangt eine neue.
	e.mu.Lock()
	c, ok := e.snaps[t.ID]
	e.mu.Unlock()
	if ok && !fresh && time.Since(c.at) < 5*time.Minute {
		return c.list, nil
	}
	// Sonst restic fragen und das Ergebnis merken.
	raw, err := e.output(ctx, t, "snapshots", "--json", "--no-lock", "--tag", "stackarche")
	if err != nil {
		return nil, err
	}
	list, err := parseSnapshots(raw)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.snaps[t.ID] = cachedSnapshots{time.Now(), list}
	e.mu.Unlock()
	return list, nil
}

// forgetSnapshots verwirft die gemerkte Liste.
func (e *Engine) forgetSnapshots(target string) {
	e.mu.Lock()
	delete(e.snaps, target)
	e.mu.Unlock()
}

// Manifest liest die Beschreibung, die im Snapshot liegt.
func (e *Engine) Manifest(ctx context.Context, t model.Target, snapshot string) (model.Manifest, error) {
	var m model.Manifest
	raw, err := e.output(ctx, t, "dump", "--no-lock", snapshot, "/backup/meta/manifest.json")
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	// Ein neueres Format könnte falsch verstanden werden, deshalb ablehnen.
	if m.Version > model.ManifestVersion {
		return m, e.errorf("Dieser Snapshot stammt von einer neueren StackArche-Version. Bitte StackArche aktualisieren.", "This snapshot was made by a newer version of StackArche. Please update StackArche.")
	}
	return m, nil
}

// Entry ist eine Datei oder ein Ordner in einem Snapshot.
type Entry struct {
	Name  string    `json:"name"`  // Name
	Type  string    `json:"type"`  // dir, file, symlink …
	Path  string    `json:"path"`  // vollständiger Pfad im Snapshot
	Size  int64     `json:"size"`  // Größe in Byte
	MTime time.Time `json:"mtime"` // zuletzt geändert
}

// Browse listet einen Ordner eines Snapshots auf.
func (e *Engine) Browse(ctx context.Context, t model.Target, snapshot, dir string) ([]Entry, error) {
	out := []Entry{}
	// restic meldet auch den Ordner selbst. Behalten wird nur, was direkt darin liegt.
	h := helper{Stdout: &lineWriter{fn: func(l []byte) {
		var x Entry
		if json.Unmarshal(l, &x) == nil && x.Path != "" && path.Dir(x.Path) == dir {
			out = append(out, x)
		}
	}}}
	err := e.onTarget(ctx, t, h, "ls", "--json", "--no-lock", snapshot, dir)
	// Ordner zuerst, dann nach Namen.
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Type == "dir") != (out[j].Type == "dir") {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, err
}

// Download gibt eine Datei oder einen Ordner (als tar-Archiv) aus einem Snapshot aus.
func (e *Engine) Download(ctx context.Context, t model.Target, snapshot, p string, w io.Writer) error {
	return e.onTarget(ctx, t, helper{Stdout: w}, "dump", "--no-lock", "--archive", "tar", snapshot, p)
}
