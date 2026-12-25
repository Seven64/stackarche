package engine

// sha256 bildet kurze, eindeutige Schlüssel aus Pfaden.
import (
	"context"       // Abbruch und Fristen weitergeben
	"crypto/sha256" // Prüfsummen
	"encoding/hex"  // Daten als 0–9 und a–f schreiben
	"encoding/json" // JSON lesen und schreiben
	"path"          // Pfade mit /
	"regexp"        // Textmuster
	"sort"          // Listen sortieren
	"strings"       // Texte durchsuchen und zerlegen

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
)

// Zusatzangaben (Labels), die Docker Compose an jeden Container schreibt.
const (
	labelProject = "com.docker.compose.project"              // Projektname
	labelDir     = "com.docker.compose.project.working_dir"  // Ordner des Projekts
	labelFiles   = "com.docker.compose.project.config_files" // Pfade der Compose-Dateien
	labelDepends = "com.docker.compose.depends_on"           // Dienste, die vorher laufen müssen
	labelService = "com.docker.compose.service"              // Name des Dienstes
	labelOneoff  = "com.docker.compose.oneoff"               // einmaliger Lauf mit „docker compose run“
)

// Project ist ein Compose-Projekt oder ein einzelner Container.
type Project struct {
	ID         string             `json:"id"`         // compose:<Name> oder container:<Name>
	Name       string             `json:"name"`       // Anzeigename
	Compose    bool               `json:"compose"`    // true: Compose-Projekt
	Containers []ProjectContainer `json:"containers"` // zugehörige Container
	Mounts     []ProjectMount     `json:"mounts"`     // Volumes und Ordner
}

// ProjectContainer ist ein Container eines Projekts.
type ProjectContainer struct {
	ID       string `json:"id"`                 // ID
	Name     string `json:"name"`               // Name
	Image    string `json:"image"`              // Image
	State    string `json:"state"`              // running, exited …
	Status   string `json:"status"`             // Text wie „Up 5 minutes“
	Database string `json:"database,omitempty"` // mysql oder postgres, falls es eine Datenbank ist
}

// ProjectMount ist ein Volume oder Ordner eines Projekts.
type ProjectMount struct {
	Key        string   `json:"key"`        // Ordnername im Snapshot
	Type       string   `json:"type"`       // volume oder bind
	Source     string   `json:"source"`     // Name des Volumes oder Pfad
	Containers []string `json:"containers"` // Container, die darauf zugreifen
	System     bool     `json:"system"`     // gehört zum System und wird nie gesichert
}

// Alles, was in Dateinamen Ärger machen kann.
var unsafeKey = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// mountKey bestimmt den Ordnernamen eines Volumes oder Ordners im Snapshot.
func mountKey(m docker.MountPoint) string {
	// Volume: „vol-“ und der Name.
	if m.Type == "volume" {
		return "vol-" + unsafeKey.ReplaceAllString(m.Name, "_")
	}
	// Ordner: „dir-“, letzter Teil des Pfads und eine kurze Prüfsumme des ganzen Pfads. So bleiben zwei
	// Ordner namens „config“ unterscheidbar.
	sum := sha256.Sum256([]byte(m.Source))
	return "dir-" + unsafeKey.ReplaceAllString(path.Base(m.Source), "_") + "-" + hex.EncodeToString(sum[:4])
}

// mountSource liefert den Namen des Volumes oder den Pfad des Ordners.
func mountSource(m docker.MountPoint) string {
	if m.Type == "volume" {
		return m.Name
	}
	return m.Source
}

// systemPath erkennt Pfade, die zum System und nicht zu einem Projekt gehören.
func systemPath(p string) bool {
	p = path.Clean(p)
	// Ganze Laufwerke und Sockets, zum Beispiel der von Docker.
	if p == "/" || p == "/share" || strings.HasSuffix(p, ".sock") {
		return true
	}
	// Feste Systemordner samt allem darunter.
	for _, s := range []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/var/lib/docker", "/lib/modules", "/etc/localtime", "/etc/timezone", "/etc/hosts", "/etc/resolv.conf", "/etc/machine-id"} {
		if p == s || strings.HasPrefix(p, s+"/") {
			return true
		}
	}
	return false
}

// Projects listet alles auf, was gesichert werden kann. StackArche selbst und seine Hilfscontainer fehlen,
// damit es sich nie selbst anhält.
func (e *Engine) Projects(ctx context.Context) ([]Project, error) {
	list, err := e.D.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	return group(list, e.selfID), nil
}

// group fasst Container zu Projekten zusammen.
func group(list []docker.ContainerSummary, selfID string) []Project {
	byID := map[string]*Project{}
	for _, c := range list {
		// Überspringen: sich selbst, Hilfscontainer und einmalige Compose-Läufe.
		if c.ID == selfID || c.Labels[helperLabel] != "" || strings.EqualFold(c.Labels[labelOneoff], "true") {
			continue
		}
		// Der Projektname kommt von Compose. Ohne Compose ist jeder Container ein eigenes Projekt.
		name := c.Labels[labelProject]
		id := "compose:" + name
		if name == "" {
			name = c.Name()
			id = "container:" + name
		}
		// Projekt beim ersten Container anlegen.
		p := byID[id]
		if p == nil {
			p = &Project{ID: id, Name: name, Compose: c.Labels[labelProject] != ""}
			byID[id] = p
		}
		// Container eintragen und dabei Datenbanken erkennen.
		p.Containers = append(p.Containers, ProjectContainer{
			ID: c.ID, Name: c.Name(), Image: c.Image, State: c.State, Status: c.Status, Database: databaseOf(c.Image),
		})
		// Nur Volumes und Ordner des Hosts lassen sich sichern.
		for _, m := range c.Mounts {
			if m.Type != "volume" && m.Type != "bind" {
				continue
			}
			addMount(p, m, c.Name())
		}
	}
	// Alles sortieren, damit die Anzeige nicht bei jedem Laden springt.
	out := make([]Project, 0, len(byID))
	for _, p := range byID {
		sort.Slice(p.Containers, func(i, j int) bool { return p.Containers[i].Name < p.Containers[j].Name })
		sort.Slice(p.Mounts, func(i, j int) bool { return p.Mounts[i].Key < p.Mounts[j].Key })
		// Leere Liste statt nil, damit in der API [] steht.
		if p.Mounts == nil {
			p.Mounts = []ProjectMount{}
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// addMount trägt ein Volume oder einen Ordner beim Projekt ein.
func addMount(p *Project, m docker.MountPoint, container string) {
	key := mountKey(m)
	// Schon bekannt: nur den weiteren Container ergänzen.
	for i := range p.Mounts {
		if p.Mounts[i].Key == key {
			p.Mounts[i].Containers = append(p.Mounts[i].Containers, container)
			return
		}
	}
	// Neu: mit Art, Herkunft und Systemkennzeichen aufnehmen.
	p.Mounts = append(p.Mounts, ProjectMount{
		Key: key, Type: m.Type, Source: mountSource(m), Containers: []string{container},
		System: m.Type == "bind" && systemPath(m.Source),
	})
}

// Project sucht ein Projekt anhand seiner Kennung.
func (e *Engine) Project(ctx context.Context, id string) (Project, bool, error) {
	all, err := e.Projects(ctx)
	if err != nil {
		return Project{}, false, err
	}
	for _, p := range all {
		if p.ID == id {
			return p, true, nil
		}
	}
	return Project{}, false, nil
}

// projectName entfernt die Art vor dem Doppelpunkt.
func projectName(id string) string {
	_, name, _ := strings.Cut(id, ":")
	return name
}

// basicConfig sind die wenigen Felder aus Config, die StackArche selbst auswertet.
type basicConfig struct {
	Image    string            `json:"Image"`    // Image-Name
	Hostname string            `json:"Hostname"` // Rechnername im Container
	Env      []string          `json:"Env"`      // Umgebungsvariablen
	Labels   map[string]string `json:"Labels"`   // Zusatzangaben
}

// basicHost sind die Felder aus HostConfig, die auf andere Container verweisen.
type basicHost struct {
	NetworkMode string   `json:"NetworkMode"` // Netzwerkart, auch „container:<Name>“
	Links       []string `json:"Links"`       // Verknüpfungen (ältere Technik)
	VolumesFrom []string `json:"VolumesFrom"` // übernimmt Volumes anderer Container
}

// decodeBasics liest beides aus. Unlesbares bleibt leer.
func decodeBasics(c *docker.Container) (cfg basicConfig, host basicHost) {
	_ = json.Unmarshal(c.Config, &cfg)
	_ = json.Unmarshal(c.HostConfig, &host)
	return cfg, host
}

// startOrder sortiert Container so, dass jeder nach denen kommt, die er braucht.
func startOrder(list []*docker.Container) []*docker.Container {
	// Nachschlagen nach ID, Name und Dienstname möglich machen.
	byName := map[string]*docker.Container{}
	for _, c := range list {
		cfg, _ := decodeBasics(c)
		byName[c.ID], byName[c.Name] = c, c
		if s := cfg.Labels[labelService]; s != "" {
			byName["service:"+s] = c
		}
	}
	// deps liefert die Container, von denen c abhängt.
	deps := func(c *docker.Container) []*docker.Container {
		cfg, host := decodeBasics(c)
		var names []string
		// depends_on aus der Compose-Datei, zum Beispiel „db:service_healthy:true“.
		for _, d := range strings.Split(cfg.Labels[labelDepends], ",") {
			if s, _, _ := strings.Cut(d, ":"); s != "" {
				names = append(names, "service:"+s)
			}
		}
		// Teilt sich das Netzwerk mit einem anderen Container.
		if n, ok := strings.CutPrefix(host.NetworkMode, "container:"); ok {
			names = append(names, n)
		}
		// Verknüpfungen und übernommene Volumes.
		for _, l := range host.Links {
			n, _, _ := strings.Cut(l, ":")
			names = append(names, strings.TrimPrefix(n, "/"))
		}
		for _, v := range host.VolumesFrom {
			n, _, _ := strings.Cut(v, ":")
			names = append(names, n)
		}
		// Nur Namen behalten, die es in dieser Liste wirklich gibt.
		var out []*docker.Container
		for _, n := range names {
			if d := byName[n]; d != nil && d != c {
				out = append(out, d)
			}
		}
		return out
	}
	// Zuerst nach Namen sortieren, damit die Reihenfolge immer gleich ist.
	sorted := append([]*docker.Container(nil), list...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	var out []*docker.Container
	seen := map[string]bool{}
	// visit nimmt zuerst alle Abhängigkeiten auf und dann den Container selbst.
	var visit func(c *docker.Container)
	visit = func(c *docker.Container) {
		if seen[c.ID] {
			return // schon erledigt oder ein Kreis
		}
		seen[c.ID] = true
		for _, d := range deps(c) {
			visit(d)
		}
		out = append(out, c)
	}
	for _, c := range sorted {
		visit(c)
	}
	return out
}
