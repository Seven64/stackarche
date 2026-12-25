// Paket engine ist der Kern: Es findet Docker-Projekte, sichert sie und stellt sie wieder her.
package engine

// cron für Zeitpläne, docker, model und store sind eigene Pakete.
import (
	"context"      // Abbruch und Fristen weitergeben
	"crypto/rand"  // sichere Zufallszahlen
	"encoding/hex" // Daten als 0–9 und a–f schreiben
	"errors"       // Fehler erkennen und verbinden
	"fmt"          // Texte zusammensetzen
	"os"           // Dateien, Umgebung, Programmende
	"regexp"       // Textmuster
	"sync"         // gleichzeitige Zugriffe absichern
	"sync/atomic"  // Zähler und Schalter für gleichzeitige Zugriffe
	"time"         // Uhrzeit und Dauer

	"github.com/robfig/cron/v3" // Zeitpläne

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
	"github.com/Seven64/stackarche/internal/model"  // gemeinsame Datentypen
	"github.com/Seven64/stackarche/internal/store"  // Datenbank
)

// Engine führt alle Sicherungen und Wiederherstellungen einer Installation aus.
type Engine struct {
	D *docker.Client // Zugang zu Docker
	S *store.Store   // Datenbank

	image  string       // Image, aus dem die Hilfscontainer starten
	id     string       // Kennung dieser Installation
	selfID string       // ID des eigenen Containers
	info   docker.Info  // Angaben zum Rechner
	lang   atomic.Value // eingestellte Sprache, darf gleichzeitig gelesen werden

	mu      sync.Mutex                 // schützt die folgenden Felder
	active  map[string]*task           // wartende und laufende Vorgänge
	queue   chan *task                 // Warteschlange
	cron    *cron.Cron                 // Zeitplaner
	entries map[string]cron.EntryID    // eingetragene Zeitpläne
	snaps   map[string]cachedSnapshots // kurz gemerkte Snapshot-Listen je Ziel
}

// cachedSnapshots ist eine gemerkte Liste mit dem Zeitpunkt, zu dem sie geladen wurde.
type cachedSnapshots struct {
	at   time.Time
	list []model.Snapshot
}

// New verbindet sich mit Docker und bereitet alles vor. Die Arbeit beginnt erst mit Start.
func New(ctx context.Context, d *docker.Client, s *store.Store) (*Engine, error) {
	// Leere Listen anlegen. In der Warteschlange ist Platz für 500 Vorgänge.
	e := &Engine{
		D: d, S: s,
		active:  map[string]*task{},
		queue:   make(chan *task, 500),
		cron:    cron.New(),
		entries: map[string]cron.EntryID{},
		snaps:   map[string]cachedSnapshots{},
	}
	// Kennung dieser Installation laden oder beim ersten Start erzeugen.
	if ok, err := s.Get(store.Settings, "installation", &e.id); err != nil {
		return nil, err
	} else if !ok {
		e.id = NewID()
		if err := s.Put(store.Settings, "installation", e.id); err != nil {
			return nil, err
		}
	}
	// Sprache aus den Einstellungen übernehmen.
	set, err := s.GetSettings()
	if err != nil {
		return nil, err
	}
	e.SetLanguage(set.Language)
	// Angaben zum Rechner abfragen. Ohne Docker geht es nicht weiter.
	if e.info, err = d.Info(ctx); err != nil {
		return nil, err
	}
	// Den eigenen Container finden: Seine ID wird von Sicherungen ausgenommen, sein Image dient den
	// Hilfscontainern.
	if self, err := d.InspectContainer(ctx, ownContainerID()); err == nil {
		e.selfID, e.image = self.ID, self.Image
	}
	// Beim Entwickeln läuft StackArche nicht im Container. Dann nennt diese Variable das Image.
	if v := os.Getenv("STACKARCHE_IMAGE"); v != "" {
		e.image = v
	}
	// Ohne Image lassen sich keine Hilfscontainer starten.
	if e.image == "" {
		return nil, errors.New("cannot find StackArche's own container; set STACKARCHE_IMAGE to its image name")
	}
	return e, nil
}

// Container-ID (64 Zeichen) in einem Pfad erkennen.
var containerPath = regexp.MustCompile(`/containers/([0-9a-f]{64})/`)

// ownContainerID findet die ID des Containers, in dem dieses Programm läuft. Das klappt auch mit eigenem
// Hostnamen und im Host-Netzwerk.
func ownContainerID() string {
	// In der Liste der eingebundenen Dateisysteme kommt die eigene ID vor.
	if raw, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if m := containerPath.FindSubmatch(raw); m != nil {
			return string(m[1])
		}
	}
	// Notlösung: Docker benutzt die kurze ID normalerweise als Rechnername.
	h, _ := os.Hostname()
	return h
}

// SetLanguage stellt die Sprache für Protokoll und Meldungen um.
func (e *Engine) SetLanguage(l string) { e.lang.Store(l) }

// T wählt den deutschen oder englischen Text.
func (e *Engine) T(de, en string) string {
	if l, _ := e.lang.Load().(string); l == "en" {
		return en
	}
	return de
}

// errorf erzeugt einen Fehler in der eingestellten Sprache.
func (e *Engine) errorf(de, en string, args ...any) error {
	return fmt.Errorf(e.T(de, en), args...)
}

// Host liefert Angaben zum Rechner.
func (e *Engine) Host() docker.Info { return e.info }

// NewID erzeugt eine kurze Zufallskennung aus 12 Zeichen.
func NewID() string {
	b := make([]byte, 6)
	// Ohne Zufallszahlen ist kein sicherer Betrieb möglich, deshalb sofort abbrechen.
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Target lädt ein Ziel mit seinen geheimen Feldern.
func (e *Engine) Target(id string) (model.Target, error) {
	var t model.Target
	ok, err := e.S.Get(store.Targets, id, &t)
	if err == nil && !ok {
		err = e.errorf("Das Backup-Ziel gibt es nicht mehr", "This backup target no longer exists")
	}
	return t, err
}
