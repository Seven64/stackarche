package engine

// archive/tar packt Dateien so, wie die Docker-API sie erwartet.
import (
	"archive/tar" // tar-Archive
	"bytes"       // Daten im Arbeitsspeicher
	"context"     // Abbruch und Fristen weitergeben
	"errors"      // Fehler erkennen und verbinden
	"fmt"         // Texte zusammensetzen
	"io"          // Datenströme
	"os"          // Dateien, Umgebung, Programmende
	"path"        // Pfade mit /
	"sort"        // Listen sortieren
	"strings"     // Texte durchsuchen und zerlegen
	"time"        // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
)

const (
	helperLabel = "io.stackarche.helper-of" // Kennzeichen der Hilfscontainer, Wert: Kennung der Installation
	cacheVolume = "stackarche-cache"        // Volume für den Zwischenspeicher von restic
	secretDir   = "/run/stackarche"         // Ordner für Passwörter im Hilfscontainer
)

// mount bindet ein Volume oder einen Ordner in einen Hilfscontainer ein.
type mount struct {
	Type     string `json:"Type"`     // bind oder volume
	Source   string `json:"Source"`   // Pfad auf dem Host oder Name des Volumes
	Target   string `json:"Target"`   // Ort im Hilfscontainer
	ReadOnly bool   `json:"ReadOnly"` // nur lesen
}

// helper beschreibt einen kurzlebigen Container, der nur die Ordner sieht, die er braucht.
type helper struct {
	Entrypoint []string                                   // Programm
	Cmd        []string                                   // dessen Argumente
	Env        []string                                   // Umgebungsvariablen
	Mounts     []mount                                    // die Quelle muss es schon geben
	Binds      []string                                   // die Quelle wird angelegt, wenn sie fehlt
	Files      map[string][]byte                          // Geheimnisse, werden vor dem Start hineinkopiert
	Prepare    func(ctx context.Context, id string) error // läuft vor dem Start, z. B. um Dateien hineinzulegen
	Finish     func(ctx context.Context, id string) error // läuft nach Exit-Code 0, z. B. um Dateien herauszuholen
	Stdout     io.Writer                                  // Empfänger der Ausgabe
}

// exitError entsteht, wenn ein Hilfscontainer mit einem Code ungleich 0 endet.
type exitError struct {
	Code   int    // Exit-Code
	Stderr string // Ende der Fehlerausgabe
}

// Error zeigt die aussagekräftigste Zeile, ersatzweise den Exit-Code.
func (e *exitError) Error() string {
	if msg := lastMessage(e.Stderr); msg != "" {
		return msg
	}
	return fmt.Sprintf("exit code %d", e.Code)
}

// createHelper legt einen Hilfscontainer an, startet ihn aber nicht.
func (e *Engine) createHelper(ctx context.Context, h helper) (string, error) {
	// Er läuft als root, damit er alle Dateien lesen kann. SIGINT beendet restic sauber, und ein Protokoll
	// legt Docker nicht an.
	body := map[string]any{
		"Image": e.image, "Entrypoint": h.Entrypoint, "Cmd": h.Cmd, "Env": h.Env,
		"User": "0:0", "StopSignal": "SIGINT",
		"Labels":      map[string]string{helperLabel: e.id},
		"Healthcheck": map[string]any{"Test": []string{"NONE"}},
		"HostConfig": map[string]any{
			"Mounts": h.Mounts, "Binds": h.Binds, "NetworkMode": "bridge",
			"LogConfig": map[string]any{"Type": "none"},
			// Unter SELinux wären die eingebundenen Ordner sonst gesperrt.
			"SecurityOpt": []string{"label=disable"},
		},
	}
	id, err := e.D.CreateContainer(ctx, "stackarche-helper-"+NewID(), body)
	if err != nil {
		return "", err
	}
	// Geheimnisse als Dateien hineinlegen (nur für root lesbar). Als Umgebungsvariablen wären sie in Docker
	// sichtbar.
	if len(h.Files) > 0 {
		secret := map[string]file{}
		for name, data := range h.Files {
			secret[name] = file{data: data, mode: 0o600}
		}
		if err := e.D.PutArchive(ctx, id, "/", tarFiles(secret)); err != nil {
			e.removeHelper(id)
			return "", err
		}
	}
	return id, nil
}

// removeHelper löscht den Container, auch wenn der eigentliche Vorgang schon abgebrochen ist.
func (e *Engine) removeHelper(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_ = e.D.RemoveContainer(ctx, id, false)
}

// run startet einen Hilfscontainer und wartet auf ihn. Bei einem Abbruch wird er gebeten aufzuhören, damit
// restic seine Sperre entfernen kann.
func (e *Engine) run(ctx context.Context, h helper) error {
	id, err := e.createHelper(ctx, h)
	if err != nil {
		return err
	}
	// Am Ende in jedem Fall löschen.
	defer e.removeHelper(id)
	// Vorbereitung, zum Beispiel Dateien hineinlegen.
	if h.Prepare != nil {
		if err := h.Prepare(ctx, id); err != nil {
			return err
		}
	}
	// Wurde inzwischen abgebrochen? Dann gar nicht erst starten.
	if err := ctx.Err(); err != nil {
		return err
	}
	// Diese Verbindung muss einen Abbruch überleben, damit die letzte Ausgabe noch ankommt.
	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	// Zuerst an die Ausgabe hängen, dann starten.
	out, err := e.D.AttachOutput(bg, id)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := e.D.StartContainer(ctx, id); err != nil {
		return err
	}
	// Nebenher auf einen Abbruch achten. In dem Fall bekommt der Container 30 Sekunden zum Aufhören.
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			_ = e.D.StopContainer(bg, id, 30)
		case <-finished:
		}
	}()
	// Ausgabe bis zum Ende mitlesen, von der Fehlerausgabe die letzten 16 KB behalten.
	tail := &docker.Tail{Max: 16 << 10}
	if err := docker.Demux(out, h.Stdout, tail); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	// Exit-Code abholen. Ein Abbruch geht vor.
	code, err := e.D.WaitContainer(bg, id)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	// Alles außer 0 ist ein Fehler.
	if code != 0 {
		return &exitError{Code: code, Stderr: tail.String()}
	}
	// Nachbereitung, zum Beispiel Dateien herausholen.
	if h.Finish != nil {
		return h.Finish(ctx, id)
	}
	return nil
}

// probe schaut sich einen Pfad des Hosts an, ohne etwas zu starten. Dafür genügt ein angelegter Container.
func (e *Engine) probe(ctx context.Context, hostPath string) (st docker.PathStat, exists bool, err error) {
	id, err := e.createHelper(ctx, helper{Mounts: []mount{{Type: "bind", Source: hostPath, Target: "/probe", ReadOnly: true}}})
	// Docker meldet beim Anlegen, wenn es den Pfad nicht gibt.
	if sourceMissing(err) {
		return st, false, nil
	}
	if err != nil {
		return st, false, err
	}
	defer e.removeHelper(id)
	// Sonst Art und Rechte des Pfads abfragen.
	st, err = e.D.StatPath(ctx, id, "/probe")
	return st, err == nil, err
}

// sourceMissing erkennt Dockers Meldung „Quelle existiert nicht“.
func sourceMissing(err error) bool {
	var a *docker.APIError
	return errors.As(err, &a) && strings.Contains(a.Message, "bind source path does not exist")
}

// splitMode sagt, ob es ein Sonderfall ist (Socket, Gerät, Pipe) und ob es ein Ordner ist.
func splitMode(m os.FileMode) (special, dir bool) {
	return m&(os.ModeSocket|os.ModeDevice|os.ModeNamedPipe|os.ModeCharDevice) != 0, m.IsDir()
}

// --- Hilfen für tar-Archive ---

// file ist eine Datei, die in ein tar-Archiv soll.
type file struct {
	data     []byte // Inhalt
	mode     int64  // Rechte
	uid, gid int    // Besitzer und Gruppe
}

// tarFiles packt Dateien ein. Die Schlüssel sind vollständige Pfade, übergeordnete Ordner kommen automatisch
// dazu.
func tarFiles(files map[string]file) io.Reader {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	// Sortiert packen, damit das Ergebnis immer gleich ist.
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	dirs := map[string]bool{}
	for _, n := range names {
		// Zuerst die Ordner, dann die Datei. Fehler sind beim Schreiben in den Arbeitsspeicher nicht möglich.
		addDirs(w, dirs, path.Dir(n))
		f := files[n]
		_ = w.WriteHeader(&tar.Header{Name: strings.TrimPrefix(n, "/"), Mode: f.mode, Uid: f.uid, Gid: f.gid, Size: int64(len(f.data)), ModTime: time.Now()})
		_, _ = w.Write(f.data)
	}
	_ = w.Close()
	return &buf
}

// addDirs fügt einen Ordner samt übergeordneten Ordnern ein, jeden nur einmal.
func addDirs(w *tar.Writer, done map[string]bool, dir string) {
	if dir == "/" || dir == "." || done[dir] {
		return
	}
	// Erst der übergeordnete Ordner, dann dieser.
	addDirs(w, done, path.Dir(dir))
	done[dir] = true
	_ = w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: strings.TrimPrefix(dir, "/") + "/", Mode: 0o755, ModTime: time.Now()})
}

// emptyDir liefert ein tar-Archiv, das nur den Ordner dir anlegt.
func emptyDir(dir string) io.Reader {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	addDirs(w, map[string]bool{}, dir)
	_ = w.Close()
	return &buf
}

// renameTar benennt Einträge um, während die Daten durchlaufen. Ein leerer neuer Name lässt den Eintrag weg.
// Auch die Ziele harter Verknüpfungen sind Eintragsnamen und werden angepasst.
func renameTar(in io.Reader, name func(string) string) io.ReadCloser {
	// Die Pipe verbindet Schreiber und Leser, ohne alles in den Speicher zu laden.
	pr, pw := io.Pipe()
	go func() {
		r, w := tar.NewReader(in), tar.NewWriter(pw)
		for {
			// Eintrag für Eintrag lesen. Am Ende wird das neue Archiv abgeschlossen.
			h, err := r.Next()
			if errors.Is(err, io.EOF) {
				pw.CloseWithError(w.Close())
				return
			}
			if err != nil {
				pw.CloseWithError(err)
				return
			}
			// Neuen Namen bestimmen, leere überspringen.
			n := name(h.Name)
			if n == "" {
				continue
			}
			h.Name = n
			if h.Typeflag == tar.TypeLink {
				h.Linkname = name(h.Linkname)
			}
			h.Format = tar.FormatUnknown // der neue Name braucht vielleicht ein anderes Format
			if err := w.WriteHeader(h); err != nil {
				pw.CloseWithError(err)
				return
			}
			// Inhalt unverändert durchreichen.
			if _, err := io.Copy(w, r); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
	}()
	return pr
}

// lineWriter ruft fn für jede vollständige Zeile auf.
type lineWriter struct {
	fn  func([]byte) // Empfänger der Zeilen
	buf []byte       // angefangene Zeile
}

// Write sammelt Daten, bis ein Zeilenende kommt.
func (l *lineWriter) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		// Kein vollständiges Zeilenende mehr: auf weitere Daten warten.
		if i < 0 {
			return len(p), nil
		}
		// Leere Zeilen überspringen, sonst weitergeben und aus dem Puffer entfernen.
		if line := bytes.TrimSpace(l.buf[:i]); len(line) > 0 {
			l.fn(line)
		}
		l.buf = l.buf[i+1:]
	}
}
