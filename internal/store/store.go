// Paket store speichert Einstellungen, Ziele, Aufgaben und Läufe in einer SQLite-Datenbank. Einträge können
// Zugangsdaten enthalten und werden deshalb verschlüsselt abgelegt.
package store

// crypto/* für die Verschlüsselung, database/sql für die Datenbank.
import (
	"crypto/aes"    // Verschlüsselung AES
	"crypto/cipher" // Betriebsart der Verschlüsselung
	"crypto/rand"   // sichere Zufallszahlen
	"database/sql"  // Datenbankzugriff
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"fmt"           // Texte zusammensetzen
	"os"            // Dateien, Umgebung, Programmende
	"path/filepath" // Pfade des Betriebssystems

	_ "modernc.org/sqlite" // Datenbanktreiber: Das bloße Einbinden meldet ihn bei database/sql an.

	"github.com/Seven64/stackarche/internal/model" // gemeinsame Datentypen
)

// Namen der Schubladen (bucket), in denen Einträge liegen.
const (
	Targets  = "targets"  // Backup-Ziele
	Jobs     = "jobs"     // Aufgaben
	Settings = "settings" // allgemeine Einstellungen
	Restart  = "restart"  // Container, die noch wieder gestartet werden müssen
)

// Tabellen, die beim ersten Start angelegt werden: docs = verschlüsselte Einträge, runs = Läufe, logs =
// Protokollzeilen. Der Index beschleunigt „neueste Läufe zuerst“.
const schema = `
CREATE TABLE IF NOT EXISTS docs (bucket TEXT, key TEXT, value BLOB NOT NULL, PRIMARY KEY (bucket, key));
CREATE TABLE IF NOT EXISTS runs (id TEXT PRIMARY KEY, created INTEGER NOT NULL, value TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS runs_created ON runs (created);
CREATE TABLE IF NOT EXISTS logs (run TEXT, seq INTEGER, value TEXT NOT NULL, PRIMARY KEY (run, seq));
`

// Store ist die Datenbank einer StackArche-Installation.
type Store struct {
	db   *sql.DB     // Verbindung zur Datenbank
	aead cipher.AEAD // Ver- und Entschlüsselung
}

// Open öffnet die Datenbank und die Schlüsseldatei im Ordner dir oder legt beides an.
func Open(dir string) (*Store, error) {
	// Ordner nur für den eigenen Benutzer zugänglich machen (0700).
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// Schlüssel laden oder beim ersten Start erzeugen.
	key, err := loadKey(filepath.Join(dir, "secret.key"))
	if err != nil {
		return nil, err
	}
	// AES-256 im GCM-Modus: verschlüsselt und erkennt zugleich jede Veränderung.
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// Datenbankdatei öffnen: bis zu 5 Sekunden warten, wenn sie belegt ist, und WAL benutzen, damit ein
	// Absturz nichts beschädigt.
	db, err := sql.Open("sqlite", filepath.Join(dir, "stackarche.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	// Nur eine Verbindung, denn SQLite erlaubt immer nur einen Schreiber.
	db.SetMaxOpenConns(1)
	// Fehlende Tabellen anlegen.
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	return &Store{db: db, aead: aead}, nil
}

// loadKey liest die Schlüsseldatei. Fehlt sie, entsteht ein zufälliger Schlüssel mit 32 Byte.
func loadKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		// Nur für den eigenen Benutzer lesbar speichern (0600).
		return key, os.WriteFile(path, key, 0o600)
	}
	if err != nil {
		return nil, err
	}
	// Eine falsche Länge heißt: Die Datei ist kaputt. Dann lieber abbrechen, als mit falschem Schlüssel zu
	// schreiben.
	if len(key) != 32 {
		return nil, fmt.Errorf("%s is damaged", path)
	}
	return key, nil
}

// Close schließt die Datenbank.
func (s *Store) Close() error { return s.db.Close() }

// seal verschlüsselt einen Eintrag.
func (s *Store) seal(bucket, key string, plain []byte) ([]byte, error) {
	// Jede Verschlüsselung braucht eine neue Zufallszahl (nonce).
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	// Ergebnis: Zufallszahl, dann die verschlüsselten Daten. Schublade und Name fließen in die Prüfung ein,
	// damit niemand Einträge untereinander vertauschen kann.
	return s.aead.Seal(nonce, nonce, plain, []byte(bucket+"/"+key)), nil
}

// open entschlüsselt einen Eintrag und prüft dabei, ob er unverändert ist.
func (s *Store) open(bucket, key string, box []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	// Zu kurz, um überhaupt eine Zufallszahl zu enthalten.
	if len(box) < n {
		return nil, errors.New("stored entry is damaged")
	}
	return s.aead.Open(nil, box[:n], box[n:], []byte(bucket+"/"+key))
}

// Put speichert v verschlüsselt. Gibt es den Eintrag schon, wird er ersetzt.
func (s *Store) Put(bucket, key string, v any) error {
	// In JSON umwandeln, verschlüsseln, schreiben.
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	box, err := s.seal(bucket, key, raw)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO docs VALUES (?,?,?) ON CONFLICT (bucket,key) DO UPDATE SET value=excluded.value`, bucket, key, box)
	return err
}

// Get lädt einen Eintrag nach v. ok ist false, wenn es ihn nicht gibt.
func (s *Store) Get(bucket, key string, v any) (ok bool, err error) {
	var box []byte
	err = s.db.QueryRow(`SELECT value FROM docs WHERE bucket=? AND key=?`, bucket, key).Scan(&box)
	// Kein Treffer ist kein Fehler.
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Entschlüsseln und das JSON in v einlesen.
	raw, err := s.open(bucket, key, box)
	if err != nil {
		return false, fmt.Errorf("decrypt %s/%s: %w", bucket, key, err)
	}
	return true, json.Unmarshal(raw, v)
}

// Delete entfernt einen Eintrag.
func (s *Store) Delete(bucket, key string) error {
	_, err := s.db.Exec(`DELETE FROM docs WHERE bucket=? AND key=?`, bucket, key)
	return err
}

// List lädt alle Einträge einer Schublade, nach Namen sortiert. T ist der Datentyp der Einträge, zum Beispiel
// model.Job.
func List[T any](s *Store, bucket string) ([]T, error) {
	rows, err := s.db.Query(`SELECT key, value FROM docs WHERE bucket=? ORDER BY key`, bucket)
	if err != nil {
		return nil, err
	}
	// Abfrage am Ende immer freigeben.
	defer rows.Close()
	// Leere Liste statt nil, damit in der API [] und nicht null steht.
	out := []T{}
	// Zeile für Zeile lesen, entschlüsseln und anhängen.
	for rows.Next() {
		var key string
		var box []byte
		if err := rows.Scan(&key, &box); err != nil {
			return nil, err
		}
		raw, err := s.open(bucket, key, box)
		if err != nil {
			return nil, fmt.Errorf("decrypt %s/%s: %w", bucket, key, err)
		}
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	// rows.Err meldet Fehler, die während des Lesens auftraten.
	return out, rows.Err()
}

// GetSettings liefert die gespeicherten Einstellungen. Fehlende Werte behalten ihre Vorgabe.
func (s *Store) GetSettings() (model.Settings, error) {
	v := model.DefaultSettings()
	_, err := s.Get(Settings, "global", &v)
	return v, err
}

// SaveRun speichert einen Lauf oder aktualisiert ihn. Läufe enthalten keine Zugangsdaten und stehen
// unverschlüsselt da.
func (s *Store) SaveRun(r model.Run) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO runs VALUES (?,?,?) ON CONFLICT (id) DO UPDATE SET value=excluded.value`, r.ID, r.CreatedAt.UnixNano(), string(raw))
	return err
}

// Runs liefert die neuesten Läufe zuerst, höchstens limit Stück.
func (s *Store) Runs(limit int) ([]model.Run, error) {
	rows, err := s.db.Query(`SELECT value FROM runs ORDER BY created DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Run{}
	// Jede Zeile enthält einen Lauf als JSON.
	for rows.Next() {
		var raw string
		var r model.Run
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Run liefert einen einzelnen Lauf. ok ist false, wenn es ihn nicht gibt.
func (s *Store) Run(id string) (r model.Run, ok bool, err error) {
	var raw string
	err = s.db.QueryRow(`SELECT value FROM runs WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	return r, true, json.Unmarshal([]byte(raw), &r)
}

// PruneRuns behält nur die neuesten keep Läufe und löscht ältere samt Protokoll.
func (s *Store) PruneRuns(keep int) error {
	if _, err := s.db.Exec(`DELETE FROM runs WHERE id NOT IN (SELECT id FROM runs ORDER BY created DESC LIMIT ?)`, keep); err != nil {
		return err
	}
	// Protokollzeilen ohne zugehörigen Lauf entfernen.
	_, err := s.db.Exec(`DELETE FROM logs WHERE run NOT IN (SELECT id FROM runs)`)
	return err
}

// AddLog hängt eine Zeile an das Protokoll eines Laufs an.
func (s *Store) AddLog(run string, l model.LogLine) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO logs VALUES (?,?,?)`, run, l.Seq, string(raw))
	return err
}

// Logs liefert die Protokollzeilen eines Laufs, die nach der Nummer after kamen. So muss die Oberfläche nur
// Neues nachladen.
func (s *Store) Logs(run string, after int) ([]model.LogLine, error) {
	rows, err := s.db.Query(`SELECT value FROM logs WHERE run=? AND seq>? ORDER BY seq`, run, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.LogLine{}
	// Jede Zeile enthält eine Protokollzeile als JSON.
	for rows.Next() {
		var raw string
		var l model.LogLine
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
