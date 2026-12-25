// Tests für die Datenbank.
package store

// Benutzte Pakete.
import (
	"bytes"         // Daten im Arbeitsspeicher
	"os"            // Dateien, Umgebung, Programmende
	"path/filepath" // Pfade des Betriebssystems
	"strconv"       // Zahlen und Texte umwandeln
	"testing"       // Testwerkzeug von Go
	"time"          // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/model" // gemeinsame Datentypen
)

// open öffnet eine Datenbank und schließt sie am Ende des Tests.
func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// Geheimnisse stehen nicht im Klartext in der Datei und sind nach erneutem Öffnen lesbar.
func TestSecretsAreEncryptedAndSurviveReopen(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	if err := s.Put(Targets, "a", model.Target{ID: "a", RepoPassword: "sehr-geheim-4711"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// Auch die Nebendateien von SQLite durchsuchen.
	files, _ := filepath.Glob(filepath.Join(dir, "stackarche.db*"))
	if len(files) == 0 {
		t.Fatal("no database written")
	}
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		if bytes.Contains(raw, []byte("sehr-geheim-4711")) {
			t.Fatalf("%s contains the password in plain text", f)
		}
	}
	got, err := List[model.Target](open(t, dir), Targets)
	if err != nil || len(got) != 1 || got[0].RepoPassword != "sehr-geheim-4711" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// Ein Eintrag, den jemand in der Datenbank verschiebt, lässt sich nicht mehr entschlüsseln.
func TestEntryCannotBeMovedToAnotherKey(t *testing.T) {
	s := open(t, t.TempDir())
	if err := s.Put(Settings, "a", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE docs SET key='b'`); err != nil {
		t.Fatal(err)
	}
	var v string
	if _, err := s.Get(Settings, "b", &v); err == nil {
		t.Fatal("a moved entry must not decrypt")
	}
}

// Läufe kommen neueste zuerst, und beim Aufräumen verschwinden alte samt Protokoll.
func TestRunsNewestFirstAndPruned(t *testing.T) {
	s := open(t, t.TempDir())
	// Fünf Läufe mit je einer Protokollzeile anlegen.
	for i := range 5 {
		id := strconv.Itoa(i)
		if err := s.SaveRun(model.Run{ID: id, CreatedAt: time.Unix(int64(i), 0)}); err != nil {
			t.Fatal(err)
		}
		if err := s.AddLog(id, model.LogLine{Seq: 1, Text: id}); err != nil {
			t.Fatal(err)
		}
	}
	// Nur die neuesten zwei behalten und nachsehen.
	if err := s.PruneRuns(2); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(10)
	if err != nil || len(runs) != 2 || runs[0].ID != "4" || runs[1].ID != "3" {
		t.Fatalf("got %+v, %v", runs, err)
	}
	if l, _ := s.Logs("0", 0); len(l) != 0 {
		t.Fatal("logs of deleted runs must go too")
	}
}
