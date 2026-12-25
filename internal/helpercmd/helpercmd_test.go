// Tests für die Befehle in den Hilfscontainern.
package helpercmd

// Benutzte Pakete.
import (
	"os"            // Dateien, Umgebung, Programmende
	"path/filepath" // Pfade des Betriebssystems
	"reflect"       // beliebige Werte vergleichen
	"testing"       // Testwerkzeug von Go
)

// put schreibt eine Datei und legt fehlende Ordner an.
func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Eine schon gekennzeichnete Festplatte behält ihre Kennung.
func TestMarkKeepsExistingID(t *testing.T) {
	dir := t.TempDir()
	if id, err := Mark(dir, "one"); err != nil || id != "one" {
		t.Fatal(id, err)
	}
	if id, err := Mark(dir, "two"); err != nil || id != "one" {
		t.Fatalf("a known disk must keep its ID, got %q, %v", id, err)
	}
}

// Ein leerer Ordner und eine fremde Festplatte werden abgewiesen, die richtige nicht.
func TestGuardRejectsWrongDisk(t *testing.T) {
	dir := t.TempDir()
	if code := guard(dir, "one", nil); code != ExitNoMarker {
		t.Fatalf("empty folder: exit %d", code)
	}
	if _, err := Mark(dir, "other"); err != nil {
		t.Fatal(err)
	}
	if code := guard(dir, "one", nil); code != ExitNoMarker {
		t.Fatalf("other disk: exit %d", code)
	}
	if code := guard(dir, "other", nil); code != 0 {
		t.Fatalf("right disk: exit %d", code)
	}
}

// Eine Festplatte wird auch unter neuem Gerätenamen gefunden.
func TestFindLocatesDiskUnderNewName(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "DEV3302_1", "stackarche", Marker), "abc\n")
	put(t, filepath.Join(root, "DEV3301_1", "stackarche", Marker), "zzz\n")
	got, err := Find(root, "abc")
	if err != nil || got != "DEV3302_1/stackarche" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := Find(root, "nope"); err == nil {
		t.Fatal("unknown marker must not be found")
	}
}

// Verweise in Compose-Dateien: beide Schreibweisen, aber keine absoluten Pfade und keine Variablen.
func TestReferences(t *testing.T) {
	got := References([]byte(`
services:
  a: {env_file: ./a.env}
  b: {env_file: [b.env, {path: conf/c.env, required: false}, /etc/abs.env, "${X}.env"]}
configs: {x: {file: ./conf/x.conf}}
secrets: {y: {file: secrets/y.txt}, z: {environment: Z}}
`))
	want := []string{"a.env", "b.env", filepath.Join("conf", "c.env"), filepath.Join("conf", "x.conf"), filepath.Join("secrets", "y.txt")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

// Konfigurationsdateien werden kopiert, Daten und Dateien außerhalb des Ordners nicht.
func TestCollectTakesConfigButNotData(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "src"), filepath.Join(t.TempDir(), "dst", "x")
	// Compose-Datei mit zwei Verweisen: einer im Ordner, einer nach außen.
	put(t, filepath.Join(src, "docker-compose.yml"), "services: {a: {env_file: conf/a.env}}\nsecrets: {s: {file: ../outside.txt}}\n")
	put(t, filepath.Join(src, ".env"), "X=1")
	put(t, filepath.Join(src, "conf", "a.env"), "Y=2")
	put(t, filepath.Join(src, "data", "big.db"), "data")
	put(t, filepath.Join(filepath.Dir(src), "outside.txt"), "no")
	if err := Collect(src, dst, []string{"docker-compose.yml"}); err != nil {
		t.Fatal(err)
	}
	// Was muss im Backup sein und was nicht?
	for name, want := range map[string]bool{"docker-compose.yml": true, ".env": true, "conf/a.env": true, "data/big.db": false} {
		_, err := os.Stat(filepath.Join(dst, name))
		if (err == nil) != want {
			t.Errorf("%s: present=%v, want %v", name, err == nil, want)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dst), "outside.txt")); err == nil {
		t.Error("files outside the folder must not be copied")
	}
}

// Ein Backup-Ziel tief in einem Ordner wird gefunden.
func TestMarkersFindsNestedBackup(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "dir-a", "content", "Backup", "stackarche", Marker), "abc")
	put(t, filepath.Join(root, "vol-b", "content", "file"), "x")
	var got []string
	if err := Markers(root, func(s string) { got = append(got, s) }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"dir-a"}) {
		t.Fatalf("got %v", got)
	}
}
