// Paket helpercmd enthält die kleinen Befehle, die innerhalb der Hilfscontainer laufen. Nur dort sind die
// Ordner des Hosts eingebunden.
package helpercmd

// yaml.v3 liest Compose-Dateien, alles andere gehört zur Standardbibliothek.
import (
	"errors"        // Fehler erkennen und verbinden
	"fmt"           // Texte zusammensetzen
	"io"            // Datenströme
	"io/fs"         // Dateisystem allgemein
	"os"            // Dateien, Umgebung, Programmende
	"os/exec"       // andere Programme starten
	"path/filepath" // Pfade des Betriebssystems
	"sort"          // Listen sortieren
	"strings"       // Texte durchsuchen und zerlegen
	"syscall"       // Aufrufe des Betriebssystems

	"gopkg.in/yaml.v3" // Compose-Dateien lesen
)

// Marker ist die Datei, an der ein Zielordner erkannt wird. Sie beweist, dass die richtige Festplatte
// eingebunden ist, und verhindert, dass Backups in Backups landen.
const Marker = ".stackarche-target"

// ExitNoMarker ist der Exit-Code, wenn diese Datei fehlt oder zu einem anderen Ziel gehört.
const ExitNoMarker = 90

// Konfigurationsdateien über 1 MB (1 << 20 Byte) werden nicht mitgenommen.
const maxConfigFile = 1 << 20

// Run führt `stackarche internal <Argumente>` aus und gibt den Exit-Code zurück.
func Run(args []string) int {
	// Ohne Befehl gibt es nichts zu tun.
	if len(args) == 0 {
		return fail(errors.New("missing command"))
	}
	var err error
	// Befehl abtrennen und zugleich prüfen, ob die Anzahl der Argumente stimmt.
	switch cmd, rest := args[0], args[1:]; {
	// guard: erst die Kennung prüfen, dann ein anderes Programm starten.
	case cmd == "guard" && len(rest) >= 2:
		return guard(rest[0], rest[1], rest[2:])
	// mark: einen Zielordner kennzeichnen und die gültige Kennung ausgeben.
	case cmd == "mark" && len(rest) == 2:
		var id string
		if id, err = Mark(rest[0], rest[1]); err == nil {
			fmt.Println(id)
		}
	// find: den Ordner mit einer bestimmten Kennung suchen.
	case cmd == "find" && len(rest) == 2:
		var dir string
		if dir, err = Find(rest[0], rest[1]); err == nil {
			fmt.Println(dir)
		}
	// collect: Konfigurationsdateien eines Compose-Ordners kopieren.
	case cmd == "collect" && len(rest) >= 2:
		err = Collect(rest[0], rest[1], rest[2:])
	// markers: Ordner melden, in denen ein Backup-Ziel liegt.
	case cmd == "markers" && len(rest) == 1:
		err = Markers(rest[0], func(entry string) { fmt.Println(entry) })
	// restore-file: eine einzelne Datei zurückholen.
	case cmd == "restore-file" && len(rest) == 3:
		err = restoreFile(rest[0], rest[1], rest[2])
	default:
		err = fmt.Errorf("unknown internal command %q", args)
	}
	// Fehler ausgeben und Exit-Code 1 zurückgeben, sonst 0.
	if err != nil {
		return fail(err)
	}
	return 0
}

// fail schreibt den Fehler in die Fehlerausgabe. StackArche liest sie von außen mit.
func fail(err error) int {
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// guard startet das angegebene Programm erst, wenn im Ordner dir die richtige Kennung liegt.
func guard(dir, id string, argv []string) int {
	// Kennung lesen und vergleichen.
	raw, err := os.ReadFile(filepath.Join(dir, Marker))
	if err != nil || strings.TrimSpace(string(raw)) != id {
		fmt.Fprintln(os.Stderr, "target marker missing or different")
		return ExitNoMarker
	}
	// Kein Programm angegeben: Es ging nur um die Prüfung.
	if len(argv) == 0 {
		return 0
	}
	// Programm im Suchpfad finden.
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return fail(err)
	}
	// Der Hilfsbefehl ersetzt sich selbst durch das Programm. So bekommt es Signale direkt. Zurück kommt man
	// hier nur bei einem Fehler.
	return fail(syscall.Exec(path, argv, os.Environ()))
}

// Mark schreibt die Kennung, falls der Ordner noch keine hat, und gibt die gültige zurück.
func Mark(dir, id string) (string, error) {
	path := filepath.Join(dir, Marker)
	raw, err := os.ReadFile(path)
	// Schon gekennzeichnet: Die alte Kennung gilt weiter.
	if err == nil && strings.TrimSpace(string(raw)) != "" {
		return strings.TrimSpace(string(raw)), nil
	}
	// „Datei fehlt“ ist in Ordnung, jeder andere Lesefehler nicht.
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	// Neue Kennung schreiben.
	return id, os.WriteFile(path, []byte(id+"\n"), 0o644)
}

// Find sucht den Ordner mit der angegebenen Kennung, höchstens drei Ebenen tief.
func Find(root, id string) (string, error) {
	// Ebene für Ebene suchen, die oberste zuerst.
	for _, pattern := range []string{"*", "*/*", "*/*/*"} {
		hits, _ := filepath.Glob(filepath.Join(root, pattern, Marker))
		for _, h := range hits {
			// Stimmt die Kennung, wird der Pfad relativ zum Startordner zurückgegeben.
			if raw, err := os.ReadFile(h); err == nil && strings.TrimSpace(string(raw)) == id {
				rel, err := filepath.Rel(root, filepath.Dir(h))
				return filepath.ToSlash(rel), err
			}
		}
	}
	return "", errors.New("no folder with this marker found")
}

// Markers meldet die obersten Einträge von root, unter denen irgendwo ein Backup-Ziel liegt. Eine exakte
// Wiederherstellung würde diese Backups löschen.
func Markers(root string, report func(entry string)) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		// Jeden Eintrag vollständig durchsuchen.
		err := filepath.WalkDir(filepath.Join(root, e.Name()), func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err // niemals unter einem Ordner löschen, der sich nicht prüfen lässt
			}
			// Gefunden: melden und mit dem nächsten Eintrag weitermachen.
			if d.Name() == Marker {
				report(e.Name())
				return filepath.SkipAll
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Collect kopiert die Konfigurationsdateien eines Compose-Ordners: alle kleinen Dateien der obersten Ebene
// und alles, worauf die Compose-Dateien verweisen.
func Collect(src, dst string, composeFiles []string) error {
	// want sammelt die gewünschten Dateien, jede nur einmal.
	want := map[string]bool{}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	// Alle normalen Dateien bis 1 MB aus der obersten Ebene.
	for _, e := range entries {
		if i, err := e.Info(); err == nil && i.Mode().IsRegular() && i.Size() <= maxConfigFile {
			want[e.Name()] = true
		}
	}
	// Dazu die Compose-Dateien selbst und die Dateien, die darin genannt sind.
	for _, f := range composeFiles {
		want[filepath.Clean(f)] = true
		raw, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			// Nicht lesbar: Die Datei bleibt vorgemerkt, ihre Verweise fehlen dann.
			continue
		}
		for _, ref := range References(raw) {
			want[filepath.Join(filepath.Dir(f), ref)] = true
		}
	}
	// Nur Pfade innerhalb des Ordners behalten, also nichts mit „..“ am Anfang.
	names := make([]string, 0, len(want))
	for n := range want {
		if filepath.IsLocal(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	root, err := os.OpenRoot(src) // Verknüpfungen dürfen nicht aus dem Ordner hinausführen
	if err != nil {
		return err
	}
	defer root.Close()
	// Kopieren. Was nicht geht, wird gemeldet und übersprungen.
	for _, n := range names {
		if err := copyFrom(root, n, filepath.Join(dst, n)); err != nil {
			fmt.Fprintf(os.Stderr, "skipped %s: %v\n", n, err)
			continue
		}
		// Jeden kopierten Namen ausgeben, daraus entsteht die Liste im Snapshot.
		fmt.Println(filepath.ToSlash(n))
	}
	return nil
}

// copyFrom kopiert eine Datei aus dem abgesicherten Ordner root nach dst.
func copyFrom(root *os.Root, name, dst string) error {
	in, err := root.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	// Noch einmal an der geöffneten Datei prüfen: normale Datei und nicht zu groß.
	if !info.Mode().IsRegular() || info.Size() > maxConfigFile {
		return errors.New("not a small regular file")
	}
	// Unterordner anlegen, falls nötig.
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return write(in, dst, info, false)
}

// write kopiert Inhalt, Rechte, Besitzer und Zeit einer Datei. Mit strict sind Fehler bei Rechten und
// Besitzer echte Fehler.
func write(in io.Reader, dst string, info fs.FileInfo, strict bool) error {
	// Zieldatei anlegen oder leeren.
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	// Inhalt kopieren.
	_, err = io.Copy(out, in)
	// Auch das Schließen kann fehlschlagen, zum Beispiel bei voller Platte.
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	// Besitzer, Rechte und Änderungszeit übernehmen.
	meta := errors.Join(chown(dst, info), os.Chmod(dst, info.Mode().Perm()), os.Chtimes(dst, info.ModTime(), info.ModTime()))
	if strict {
		return meta
	}
	return nil
}

// References liefert die relativen Pfade, die unter env_file, configs und secrets stehen.
func References(compose []byte) []string {
	// Nur diese Teile der Compose-Datei interessieren. env_file bleibt roh, weil es verschiedene
	// Schreibweisen gibt.
	var doc struct {
		Services map[string]struct {
			EnvFile yaml.Node `yaml:"env_file"`
		} `yaml:"services"`
		Configs map[string]struct {
			File string `yaml:"file"`
		} `yaml:"configs"`
		Secrets map[string]struct {
			File string `yaml:"file"`
		} `yaml:"secrets"`
	}
	// Ungültiges YAML: einfach keine Verweise.
	if yaml.Unmarshal(compose, &doc) != nil {
		return nil
	}
	var out []string
	// add nimmt nur relative Pfade ohne Variablen ($). Absolute Pfade liegen außerhalb des Ordners.
	add := func(s string) {
		if s != "" && !filepath.IsAbs(s) && !strings.HasPrefix(s, "/") && !strings.Contains(s, "$") {
			out = append(out, filepath.Clean(s))
		}
	}
	// envFile versteht beide Schreibweisen: nur den Namen oder ein Objekt mit path.
	envFile := func(n yaml.Node) {
		var one string
		var obj struct {
			Path string `yaml:"path"`
		}
		if n.Decode(&one) == nil {
			add(one)
		} else if n.Decode(&obj) == nil {
			add(obj.Path)
		}
	}
	// env_file kann eine Liste oder ein einzelner Eintrag sein.
	for _, s := range doc.Services {
		if s.EnvFile.Kind == yaml.SequenceNode {
			for _, n := range s.EnvFile.Content {
				envFile(*n)
			}
		} else if s.EnvFile.Kind != 0 {
			envFile(s.EnvFile)
		}
	}
	// Dateien aus configs und secrets.
	for _, c := range doc.Configs {
		add(c.File)
	}
	for _, c := range doc.Secrets {
		add(c.File)
	}
	// Sortieren, damit das Ergebnis immer gleich aussieht.
	sort.Strings(out)
	return out
}

// restoreFile stellt eine einzeln eingebundene Datei wieder her. Eingebunden ist ihr Elternordner als
// /parent, weil es die Datei selbst vielleicht noch nicht gibt.
func restoreFile(snapshot, key, name string) error {
	// Zuerst in einen Zwischenordner im Hilfscontainer zurückholen.
	const tmp = "/tmp/restore"
	// Ort der Datei im Snapshot.
	inside := "/backup/data/" + key + "/content"
	// restic starten. Ziel und Passwort stehen in Umgebungsvariablen.
	cmd := exec.Command("restic", "restore", snapshot, "--target", tmp, "--include", inside)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		// Den Exit-Code von restic weiterreichen, damit StackArche den Fehler deuten kann.
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		return err
	}
	// Zurückgeholte Datei öffnen und an ihren Platz schreiben, mit Rechten und Besitzer.
	in, err := os.Open(tmp + inside)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	return write(in, filepath.Join("/parent", filepath.Base(name)), info, true)
}
