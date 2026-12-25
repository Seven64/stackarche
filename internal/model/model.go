// Paket model enthält die Datentypen, die Kern, Datenbank und Webserver gemeinsam benutzen. Die Angaben in
// `json:"..."` legen fest, wie ein Feld in der API und in gespeicherten Dateien heißt. omitempty lässt leere
// Felder weg.
package model

// encoding/json für unverändertes JSON, time für Zeitpunkte, docker für dessen Datentypen.
import (
	"encoding/json" // JSON lesen und schreiben
	"time"          // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
)

// Arten von Backup-Zielen.
const (
	TargetLocal  = "local"  // Ordner auf dem Host
	TargetUSB    = "usb"    // USB-Festplatte
	TargetSMB    = "smb"    // Windows-/NAS-Freigabe
	TargetWebDAV = "webdav" // z. B. Nextcloud
	TargetSFTP   = "sftp"   // Server oder andere NAS über SSH
)

// Target ist ein Ort, an den gesichert wird. Die drei geheimen Felder am Ende verlassen den Server nie, siehe
// Public.
type Target struct {
	ID        string    `json:"id"`                // zufällige Kennung
	Name      string    `json:"name"`              // Anzeigename
	Type      string    `json:"type"`              // eine der Arten oben
	Path      string    `json:"path"`              // Ordner auf dem Host oder Unterordner in Freigabe, URL oder Login
	Host      string    `json:"host,omitempty"`    // SMB, SFTP
	Port      int       `json:"port,omitempty"`    // SMB, SFTP
	Share     string    `json:"share,omitempty"`   // SMB: Name der Freigabe
	Domain    string    `json:"domain,omitempty"`  // SMB: Windows-Domäne
	URL       string    `json:"url,omitempty"`     // WebDAV
	User      string    `json:"user,omitempty"`    // SMB, WebDAV, SFTP
	HostKey   string    `json:"hostKey,omitempty"` // SFTP: Schlüssel des Servers, beim ersten Verbinden festgehalten
	CheckCron string    `json:"checkCron"`         // Zeitplan der Prüfung, leer: keine regelmäßige Prüfung
	CreatedAt time.Time `json:"createdAt"`         // angelegt am

	LastCheckAt *time.Time `json:"lastCheckAt,omitempty"` // letzte Prüfung, nil: noch nie
	LastCheckOK bool       `json:"lastCheckOk"`           // war sie in Ordnung?

	Password     string `json:"password,omitempty"`     // geheim: Passwort des Zugangs
	PrivateKey   string `json:"privateKey,omitempty"`   // geheim: SSH-Schlüssel
	RepoPassword string `json:"repoPassword,omitempty"` // geheim: Backup-Passwort, verschlüsselt die Snapshots
}

// OnHost sagt, ob das Ziel ein Ordner auf dem Host selbst ist.
func (t Target) OnHost() bool { return t.Type == TargetLocal || t.Type == TargetUSB }

// Public gibt das Ziel ohne geheime Felder zurück. t ist eine Kopie, das Original bleibt unverändert.
func (t Target) Public() Target {
	t.Password, t.PrivateKey, t.RepoPassword = "", "", ""
	return t
}

// Selection legt fest, welche Teile eines Projekts gesichert werden.
type Selection struct {
	Config        bool     `json:"config"`                  // Compose-Datei, .env und Ähnliches
	Images        bool     `json:"images"`                  // „Container“ in der Oberfläche: Images samt Änderungen
	Data          bool     `json:"data"`                    // Volumes und Ordner
	Dumps         bool     `json:"dumps"`                   // SQL-Export von Datenbanken
	ExcludeMounts []string `json:"excludeMounts,omitempty"` // einzelne Volumes oder Ordner, die ausgelassen werden
}

// Any sagt, ob überhaupt etwas ausgewählt ist.
func (s Selection) Any() bool { return s.Config || s.Images || s.Data || s.Dumps }

// Was mit den Containern passiert, während ihre Daten gelesen werden.
const (
	ModeLive  = "live"  // laufen weiter
	ModePause = "pause" // werden eingefroren
	ModeStop  = "stop"  // werden kurz gestoppt
)

// JobProject ist ein Projekt innerhalb einer Aufgabe.
type JobProject struct {
	ID        string    `json:"id"`        // z. B. compose:nextcloud
	Selection Selection `json:"selection"` // was davon gesichert wird
}

// Retention legt fest, wie viele Snapshots bleiben. Alles 0: nichts wird gelöscht.
type Retention struct {
	Last    int `json:"last"`    // die letzten n
	Daily   int `json:"daily"`   // je Tag einer, für n Tage
	Weekly  int `json:"weekly"`  // je Woche einer
	Monthly int `json:"monthly"` // je Monat einer
	Yearly  int `json:"yearly"`  // je Jahr einer
}

// Empty sagt, ob nie etwas gelöscht würde.
func (r Retention) Empty() bool { return r == Retention{} }

// Job ist eine gespeicherte Aufgabe.
type Job struct {
	ID           string       `json:"id"`                // zufällige Kennung
	Name         string       `json:"name"`              // Anzeigename
	Enabled      bool         `json:"enabled"`           // Zeitplan an oder aus
	AllProjects  bool         `json:"allProjects"`       // alle Projekte, auch künftige
	AllSelection Selection    `json:"allSelection"`      // Teile, die bei „alle Projekte“ gelten
	Projects     []JobProject `json:"projects"`          // sonst: ausgewählte Projekte
	Targets      []string     `json:"targets"`           // Kennungen der Ziele
	Cron         string       `json:"cron"`              // Zeitplan, leer: nur von Hand
	Mode         string       `json:"mode"`              // laufen lassen, pausieren oder stoppen
	Retention    Retention    `json:"retention"`         // Aufbewahrung
	NextRun      *time.Time   `json:"nextRun,omitempty"` // nächster Start, nur für die Anzeige
}

// Zustände eines Laufs.
const (
	StatusQueued   = "queued"   // wartet
	StatusRunning  = "running"  // läuft
	StatusSuccess  = "success"  // erfolgreich
	StatusWarning  = "warning"  // mit Warnungen
	StatusFailed   = "failed"   // fehlgeschlagen
	StatusCanceled = "canceled" // abgebrochen
)

// RunItem ist das Ergebnis für ein Projekt auf einem Ziel.
type RunItem struct {
	Name       string `json:"name"`                 // Projekt
	Target     string `json:"target,omitempty"`     // Ziel
	Status     string `json:"status"`               // Zustand
	Message    string `json:"message,omitempty"`    // Fehlertext oder Hinweis
	SnapshotID string `json:"snapshotId,omitempty"` // entstandener Snapshot
}

// Run ist ein Durchlauf von allem, was länger dauert.
type Run struct {
	ID         string     `json:"id"`                   // zufällige Kennung
	Kind       string     `json:"kind"`                 // backup, restore, full-restore, check oder delete
	Title      string     `json:"title"`                // Überschrift
	JobID      string     `json:"jobId,omitempty"`      // zugehörige Aufgabe, falls vorhanden
	Trigger    string     `json:"trigger"`              // manual (von Hand) oder schedule (Zeitplan)
	Status     string     `json:"status"`               // Zustand, siehe oben
	CreatedAt  time.Time  `json:"createdAt"`            // eingereiht
	StartedAt  *time.Time `json:"startedAt,omitempty"`  // begonnen
	FinishedAt *time.Time `json:"finishedAt,omitempty"` // beendet
	Phase      string     `json:"phase,omitempty"`      // aktueller Schritt als Text
	Percent    float64    `json:"percent"`              // Fortschritt des Schritts von 0 bis 1
	BytesTotal int64      `json:"bytesTotal"`           // gelesene Datenmenge
	BytesAdded int64      `json:"bytesAdded"`           // davon neu gespeichert
	Message    string     `json:"message,omitempty"`    // Gesamtergebnis als Text
	Items      []RunItem  `json:"items"`                // Ergebnis je Projekt
}

// Done sagt, ob der Lauf beendet ist.
func (r Run) Done() bool { return r.Status != StatusQueued && r.Status != StatusRunning }

// LogLine ist eine Zeile im Protokoll eines Laufs.
type LogLine struct {
	Seq   int       `json:"seq"`   // laufende Nummer
	Time  time.Time `json:"time"`  // Zeitpunkt
	Level string    `json:"level"` // info, warn oder error
	Text  string    `json:"text"`  // Text
}

// Settings sind die allgemeinen Einstellungen.
type Settings struct {
	Language     string `json:"language"`               // de oder en
	NotifyOn     string `json:"notifyOn"`               // never (nie), problems (bei Problemen), always (immer)
	WebhookURL   string `json:"webhookUrl"`             // Adresse für Webhook-Meldungen
	SMTPHost     string `json:"smtpHost"`               // Mailserver
	SMTPPort     int    `json:"smtpPort"`               // dessen Port
	SMTPUser     string `json:"smtpUser"`               // Benutzer
	SMTPPassword string `json:"smtpPassword,omitempty"` // Passwort
	SMTPFrom     string `json:"smtpFrom"`               // Absender
	SMTPTo       string `json:"smtpTo"`                 // Empfänger, mehrere durch Komma getrennt
	StopTimeout  int    `json:"stopTimeout"`            // Sekunden, die ein Container zum Beenden bekommt
	KeepRuns     int    `json:"keepRuns"`               // so viele Läufe bleiben im Protokoll
}

// DefaultSettings liefert die Einstellungen einer frischen Installation.
func DefaultSettings() Settings {
	return Settings{Language: "de", NotifyOn: "problems", SMTPPort: 587, StopTimeout: 60, KeepRuns: 200}
}

// --- Inhalt eines Snapshots ---

// ManifestVersion ist die Formatnummer von Manifest. Sie steigt, wenn sich der Aufbau ändert.
const ManifestVersion = 1

// Manifest beschreibt alles, was nötig ist, um ein Projekt aus einem Snapshot wieder aufzubauen.
type Manifest struct {
	Version    int              `json:"version"`    // Formatnummer
	CreatedAt  time.Time        `json:"createdAt"`  // Zeitpunkt der Sicherung
	Host       string           `json:"host"`       // Rechnername
	Docker     string           `json:"docker"`     // Docker-Version
	Arch       string           `json:"arch"`       // Prozessorart, wichtig beim Wechsel auf andere Hardware
	ProjectID  string           `json:"projectId"`  // z. B. compose:nextcloud
	Project    string           `json:"project"`    // Projektname
	Compose    bool             `json:"compose"`    // Compose-Projekt (true) oder einzelner Container
	Mode       string           `json:"mode"`       // laufen lassen, pausieren oder stoppen
	Selection  Selection        `json:"selection"`  // was gesichert wurde
	Containers []Container      `json:"containers"` // Container in Startreihenfolge
	Networks   []docker.Network `json:"networks"`   // eigene Netzwerke
	Volumes    []docker.Volume  `json:"volumes"`    // Volumes mit Treiber und Zusatzangaben
	Data       []Data           `json:"data"`       // gesicherte Volumes und Ordner
	Files      []Files          `json:"files"`      // gesicherte Konfigurationsdateien
	Dumps      []Dump           `json:"dumps"`      // Datenbank-Exporte
	Warnings   []string         `json:"warnings"`   // Hinweise, die beim Sichern auftraten
}

// Container ist ein gesicherter Container.
type Container struct {
	ID         string                     `json:"id"`                   // ID zum Zeitpunkt der Sicherung
	Name       string                     `json:"name"`                 // Name
	Image      string                     `json:"image"`                // Image-Name
	Digest     string                     `json:"digest,omitempty"`     // Prüfsumme des Images aus der Registry
	SavedImage string                     `json:"savedImage,omitempty"` // Name im gesicherten Image-Archiv
	Running    bool                       `json:"running"`              // lief er? Dann startet er nach der Wiederherstellung wieder
	Config     json.RawMessage            `json:"config"`               // Einstellungen des Containers, unverändert
	HostConfig json.RawMessage            `json:"hostConfig"`           // Einstellungen zum Host, unverändert
	Networks   map[string]json.RawMessage `json:"networks"`             // Netzwerke mit Adressen
	Mounts     []docker.MountPoint        `json:"mounts"`               // eingebundene Ordner und Volumes
}

// Data ist ein gesichertes Volume, ein Ordner oder eine Datei unter /backup/data/<Key>/content.
type Data struct {
	Key        string   `json:"key"`        // Ordnername im Snapshot
	Type       string   `json:"type"`       // volume oder bind (Ordner des Hosts)
	Source     string   `json:"source"`     // Name des Volumes oder Pfad auf dem Host
	File       bool     `json:"file"`       // einzelne Datei statt Ordner
	Containers []string `json:"containers"` // Container, die darauf zugreifen
}

// Files sind die Konfigurationsdateien eines Ordners unter /backup/meta/compose/<Index>.
type Files struct {
	Index int      `json:"index"` // laufende Nummer
	Dir   string   `json:"dir"`   // ursprünglicher Ordner
	Names []string `json:"names"` // Dateinamen darin
}

// Dump ist ein Datenbank-Export unter /backup/meta/dumps/<File>.
type Dump struct {
	Container string `json:"container"` // Datenbank-Container
	Engine    string `json:"engine"`    // mysql (auch MariaDB) oder postgres
	File      string `json:"file"`      // Dateiname
}

// Snapshot ist ein Eintrag in der Snapshot-Liste eines Ziels.
type Snapshot struct {
	ID        string    `json:"id"`              // Kennung von restic
	Time      time.Time `json:"time"`            // Zeitpunkt
	Host      string    `json:"host"`            // Rechnername
	ProjectID string    `json:"projectId"`       // Projekt
	RunID     string    `json:"runId"`           // Lauf, in dem er entstand
	JobID     string    `json:"jobId,omitempty"` // zugehörige Aufgabe
	Safety    bool      `json:"safety"`          // Sicherheits-Snapshot vor einer Wiederherstellung
	Size      int64     `json:"size"`            // Größe
	Added     int64     `json:"added"`           // davon neu gespeichert
}
