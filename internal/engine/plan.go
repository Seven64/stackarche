package engine

// Benutzte Pakete.
import (
	"encoding/json" // JSON lesen und schreiben
	"path"          // Pfade mit /
	"regexp"        // Textmuster
	"slices"        // Hilfen für Listen
	"sort"          // Listen sortieren
	"strings"       // Texte durchsuchen und zerlegen

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
	"github.com/Seven64/stackarche/internal/model"  // gemeinsame Datentypen
)

// PathMapping leitet wiederhergestellte Ordner an einen anderen Ort um.
type PathMapping struct {
	From string `json:"from"` // alter Pfad
	To   string `json:"to"`   // neuer Pfad
}

// RestoreRequest sagt, was aus einem Snapshot wohin wiederhergestellt wird.
type RestoreRequest struct {
	Target     string        `json:"target"`     // Kennung des Ziels
	Snapshot   string        `json:"snapshot"`   // Kennung des Snapshots
	Config     bool          `json:"config"`     // Compose-Dateien
	Images     bool          `json:"images"`     // Images
	Containers bool          `json:"containers"` // Container
	Data       bool          `json:"data"`       // Volumes und Ordner
	DataKeys   []string      `json:"dataKeys"`   // leer: alle
	Dumps      bool          `json:"dumps"`      // Datenbank-Export einspielen
	NewName    string        `json:"newName"`    // leer: an den alten Ort
	PathMap    []PathMapping `json:"pathMap"`    // umgeleitete Ordner
	Safety     bool          `json:"safety"`     // vorher Sicherheits-Snapshot anlegen
	Start      bool          `json:"start"`      // Container danach starten
}

// planData ist ein Volume oder Ordner mit seinem neuen Ort.
type planData struct {
	model.Data
	Dest string // Name des Volumes oder Pfad auf dem Host
}

// planFiles sind Konfigurationsdateien mit ihrem neuen Ordner.
type planFiles struct {
	model.Files
	Dest string // Zielordner
}

// restorePlan ist die Beschreibung aus dem Snapshot, übersetzt in die Namen und Pfade, die angelegt werden.
type restorePlan struct {
	project    string           // Projektkennung nach der Wiederherstellung
	containers []planContainer  // Container in Startreihenfolge
	networks   []docker.Network // Netzwerke
	volumes    []docker.Volume  // Volumes
	data       []planData       // Daten
	files      []planFiles      // Konfigurationsdateien
	renamed    bool             // true: unter neuem Namen
}

// planContainer ist ein Container samt fertiger Anfrage an Docker.
type planContainer struct {
	model.Container
	oldName string                    // Name im Snapshot
	body    map[string]any            // Anfrage zum Anlegen
	extra   map[string]map[string]any // Netzwerke, die nach dem Anlegen verbunden werden
	binds   []string                  // Ordner des Hosts, die der Container braucht
}

var (
	validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`) // erlaubte neue Projektnamen
	anonymous = regexp.MustCompile(`^[0-9a-f]{64}$`)             // Volume ohne eigenen Namen (64 Zeichen)
)

// planner enthält die Umbenennungsregeln einer Wiederherstellung.
type planner struct {
	m          model.Manifest    // Beschreibung aus dem Snapshot
	req        RestoreRequest    // Wunsch des Benutzers
	rules      []PathMapping     // Pfadregeln, die genauesten zuerst
	names      map[string]string // Container: alter Name → neuer Name
	volumes    map[string]string // dasselbe für Volumes
	networks   map[string]string // dasselbe für Netzwerke
	noStaticIP map[string]bool   // Netzwerke, bei denen feste Adressen wegfallen
}

// newPlanner stellt alle Regeln zusammen.
func newPlanner(m model.Manifest, req RestoreRequest) *planner {
	p := &planner{m: m, req: req, names: map[string]string{}, volumes: map[string]string{}, networks: map[string]string{}, noStaticIP: map[string]bool{}}
	// Umleitungen des Benutzers übernehmen.
	for _, r := range req.PathMap {
		if r.From != "" && r.To != "" {
			p.rules = append(p.rules, PathMapping{path.Clean(r.From), path.Clean(r.To)})
		}
	}
	// Unter neuem Namen: Compose-Ordner bekommen den Namen angehängt.
	if req.NewName != "" {
		for _, f := range m.Files {
			p.rules = append(p.rules, PathMapping{f.Dir, f.Dir + "-" + req.NewName})
		}
	}
	// Längere Pfade zuerst, damit die genauere Regel gewinnt.
	sort.SliceStable(p.rules, func(i, j int) bool { return len(p.rules[i].From) > len(p.rules[j].From) })
	// Neue Namen für Container und Volumes festlegen.
	for _, c := range m.Containers {
		p.names[c.Name] = p.rename(c.Name)
	}
	for _, v := range m.Volumes {
		p.volumes[v.Name] = p.rename(v.Name)
	}
	// Netzwerke behalten ihren Namen. Nur die eigenen Netzwerke des Projekts werden umbenannt, und ihr
	// Adressbereich ist noch vom Original belegt.
	for _, n := range m.Networks {
		p.networks[n.Name] = n.Name
		if req.NewName != "" && m.Compose && n.Labels[labelProject] == m.Project {
			p.networks[n.Name] = p.rename(n.Name)
			p.noStaticIP[n.Name] = true
		}
	}
	return p
}

// rename bildet den neuen Namen eines Containers, Volumes oder Netzwerks.
func (p *planner) rename(name string) string {
	n := p.req.NewName
	if n == "" {
		return name
	}
	// Heißt es genau wie das Projekt, bekommt es den neuen Projektnamen.
	if name == p.m.Project {
		return n
	}
	// Beginnt es mit dem Projektnamen, wird nur dieser Teil ersetzt: nextcloud_db → test_db.
	for _, sep := range []string{"-", "_"} {
		if rest, ok := strings.CutPrefix(name, p.m.Project+sep); ok {
			return n + sep + rest
		}
	}
	// Volumes ohne Namen bekommen den Projektnamen und die ersten 12 Zeichen.
	if anonymous.MatchString(name) {
		return n + "_" + name[:12]
	}
	// Alles andere bekommt den Projektnamen vorangestellt.
	return n + "-" + name
}

// path übersetzt einen Pfad des Hosts.
func (p *planner) path(s string) string {
	// Systempfade bleiben immer gleich.
	if s == "" || systemPath(s) {
		return s
	}
	s = path.Clean(s)
	// Erste passende Regel anwenden, für den Ordner selbst oder alles darunter.
	for _, r := range p.rules {
		if s == r.From {
			return r.To
		}
		if rest, ok := strings.CutPrefix(s, strings.TrimSuffix(r.From, "/")+"/"); ok {
			return path.Join(r.To, rest)
		}
	}
	// Ohne Regel, aber mit neuem Namen: Namen anhängen, damit das Original unberührt bleibt.
	if p.req.NewName != "" {
		return s + "-" + p.req.NewName
	}
	return s
}

// source übersetzt je nach Art den Namen eines Volumes oder einen Pfad.
func (p *planner) source(kind, s string) string {
	if kind == "volume" {
		if n := p.volumes[s]; n != "" {
			return n
		}
		return s
	}
	return p.path(s)
}

// containerRef übersetzt einen Verweis wie „/db:alias“ und lässt den Teil nach dem Doppelpunkt stehen.
func (p *planner) containerRef(s string) string {
	name, rest, _ := strings.Cut(strings.TrimPrefix(s, "/"), ":")
	if n := p.names[name]; n != "" {
		name = n
	}
	if rest != "" {
		return name + ":" + rest
	}
	return name
}

// makePlan macht aus Beschreibung und Wunsch den vollständigen Plan.
func makePlan(m model.Manifest, req RestoreRequest) (restorePlan, error) {
	p := newPlanner(m, req)
	out := restorePlan{project: m.ProjectID, renamed: req.NewName != ""}
	// Neue Projektkennung, zum Beispiel compose:test.
	if out.renamed {
		kind, _, _ := strings.Cut(m.ProjectID, ":")
		out.project = kind + ":" + req.NewName
	}
	// Nur ausgewählte Daten übernehmen.
	for _, d := range m.Data {
		if len(req.DataKeys) == 0 || slices.Contains(req.DataKeys, d.Key) {
			out.data = append(out.data, planData{d, p.source(d.Type, d.Source)})
		}
	}
	for _, f := range m.Files {
		out.files = append(out.files, planFiles{f, p.path(f.Dir)})
	}
	// Volumes und Netzwerke mit neuen Namen und Zusatzangaben.
	for _, v := range m.Volumes {
		v.Name = p.volumes[v.Name]
		v.Labels = p.labels(v.Labels)
		out.volumes = append(out.volumes, v)
	}
	for _, n := range m.Networks {
		if p.noStaticIP[n.Name] {
			n.IPAM = nil // diesen Adressbereich benutzt noch das Original
		}
		n.Name = p.networks[n.Name]
		n.Labels = p.labels(n.Labels)
		out.networks = append(out.networks, n)
	}
	// Anfragen für alle Container bauen.
	for _, c := range m.Containers {
		pc, err := p.container(c)
		if err != nil {
			return out, err
		}
		out.containers = append(out.containers, pc)
	}
	return out, nil
}

// labels trägt den neuen Projektnamen in die Zusatzangaben ein, damit Compose das Projekt erkennt.
func (p *planner) labels(in map[string]string) map[string]string {
	if p.req.NewName == "" || in[labelProject] != p.m.Project || !p.m.Compose {
		return in
	}
	// Mit einer Kopie arbeiten, das Original bleibt unverändert.
	out := map[string]string{}
	for k, v := range in {
		out[k] = v
	}
	out[labelProject] = p.req.NewName
	return out
}

// strs macht aus einem unbestimmten JSON-Wert eine Liste von Texten.
func strs(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// container baut die Anfrage, mit der ein Container wieder angelegt wird.
func (p *planner) container(c model.Container) (planContainer, error) {
	out := planContainer{Container: c, oldName: c.Name, extra: map[string]map[string]any{}}
	out.Name = p.names[c.Name]
	// Gespeicherte Einstellungen einlesen.
	cfg, err := decodeObject(c.Config)
	if err != nil {
		return out, err
	}
	host, err := decodeObject(c.HostConfig)
	if err != nil {
		return out, err
	}
	// fresh: unter neuem Namen neben dem Original.
	fresh := p.req.NewName != ""

	// Docker benutzt die kurze ID als Rechnernamen, wenn keiner angegeben war. Dann weglassen, damit der neue
	// Container seinen eigenen bekommt.
	short := c.ID
	if len(short) > 12 {
		short = short[:12]
	}
	if cfg["Hostname"] == short {
		delete(cfg, "Hostname")
	}
	// Image aus dem Backup benutzen.
	if p.req.Images && c.SavedImage != "" {
		cfg["Image"] = c.SavedImage
	}
	// Zusatzangaben von Compose an neuen Namen und neue Pfade anpassen.
	if labels, ok := cfg["Labels"].(map[string]any); ok {
		if fresh && p.m.Compose {
			labels[labelProject] = p.req.NewName
		}
		if s, ok := labels[labelDir].(string); ok {
			labels[labelDir] = p.path(s)
		}
		if s, ok := labels[labelFiles].(string); ok {
			files := strings.Split(s, ",")
			for i := range files {
				files[i] = p.path(files[i])
			}
			labels[labelFiles] = strings.Join(files, ",")
		}
	}

	// Eingebundene Volumes und Ordner. Volumes ohne Namen werden über ihren gespeicherten Namen verbunden.
	attached := map[string]bool{}
	var binds []string
	// Kurzform „quelle:ziel:optionen“ zerlegen und die Quelle übersetzen. Ein Schrägstrich am Anfang bedeutet
	// Ordner.
	for _, b := range strs(host["Binds"]) {
		src, rest, _ := strings.Cut(b, ":")
		dst, _, _ := strings.Cut(rest, ":")
		attached[path.Clean(dst)] = true
		kind := "volume"
		if strings.HasPrefix(src, "/") {
			kind = "bind"
		}
		src = p.source(kind, src)
		if kind == "bind" {
			out.binds = append(out.binds, src)
		}
		binds = append(binds, src+":"+rest)
	}
	// Ausführliche Form mit einzelnen Feldern.
	mounts, _ := host["Mounts"].([]any)
	for _, x := range mounts {
		mt, ok := x.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := mt["Type"].(string)
		dst, _ := mt["Target"].(string)
		src, _ := mt["Source"].(string)
		attached[path.Clean(dst)] = true
		// Volume ohne Namen: den Namen beim gesicherten Container nachschlagen.
		if kind == "volume" && src == "" {
			for _, a := range c.Mounts {
				if a.Type == "volume" && path.Clean(a.Destination) == path.Clean(dst) {
					src = a.Name
				}
			}
		}
		if kind != "volume" && kind != "bind" {
			continue
		}
		src = p.source(kind, src)
		mt["Source"] = src
		if kind == "bind" {
			out.binds = append(out.binds, src)
		}
	}
	// Übrige Volumes, die nur über das Image entstanden sind, ausdrücklich verbinden.
	for _, a := range c.Mounts {
		if a.Type != "volume" || a.Name == "" || attached[path.Clean(a.Destination)] {
			continue
		}
		if len(strs(host["VolumesFrom"])) > 0 && !anonymous.MatchString(a.Name) {
			continue // kommt mit dem anderen Container
		}
		b := p.source("volume", a.Name) + ":" + a.Destination
		if !a.RW {
			b += ":ro"
		}
		binds = append(binds, b)
	}
	if binds != nil {
		host["Binds"] = binds
	}

	// Verweise auf andere Container.
	for _, k := range []string{"NetworkMode", "PidMode", "IpcMode"} {
		if s, ok := host[k].(string); ok {
			if ref, ok := strings.CutPrefix(s, "container:"); ok {
				host[k] = "container:" + p.containerRef(ref)
			}
		}
	}
	for _, k := range []string{"VolumesFrom", "Links"} {
		if list := strs(host[k]); list != nil {
			for i := range list {
				list[i] = p.containerRef(list[i])
			}
			host[k] = list
		}
	}
	// Neben dem Original: neue Netzwerkkennung und freie Ports, sonst gäbe es Konflikte.
	if fresh {
		delete(cfg, "MacAddress")
		freePorts(host)
	}

	// Netzwerke. Beim Anlegen darf man nicht in jeder Docker-Version mehr als eines angeben.
	mode, _ := host["NetworkMode"].(string)
	if n := p.networks[mode]; n != "" {
		host["NetworkMode"] = n
	}
	// first ist das Hauptnetzwerk, alle anderen kommen nach out.extra.
	first := map[string]any{}
	// Ohne eigenes Netzwerk (host, none, geteilt) gibt es nichts zu verbinden.
	if !strings.HasPrefix(mode, "container:") && mode != "host" && mode != "none" {
		for _, n := range sortedKeys(c.Networks) {
			ep, err := p.endpoint(n, c.Networks[n], short)
			if err != nil {
				return out, err
			}
			// Hauptnetzwerk des Containers.
			if n == mode {
				first[host["NetworkMode"].(string)] = ep
				// Weitere Netzwerke. Das Standardnetzwerk bridge kommt nur dazu, wenn es nicht ohnehin schon
				// gilt.
			} else if n != "bridge" || (mode != "" && mode != "default" && mode != "bridge") {
				name := n
				if x := p.networks[n]; x != "" {
					name = x
				}
				out.extra[name] = ep
			}
		}
	}
	// Alles zur fertigen Anfrage zusammensetzen.
	out.body = cfg
	out.body["HostConfig"] = host
	if len(first) > 0 {
		out.body["NetworkingConfig"] = map[string]any{"EndpointsConfig": first}
	}
	return out, nil
}

// freePorts lässt Docker freie Ports aussuchen, weil das Original seine behält.
func freePorts(host map[string]any) {
	ports, _ := host["PortBindings"].(map[string]any)
	for _, v := range ports {
		list, _ := v.([]any)
		for _, b := range list {
			if m, ok := b.(map[string]any); ok {
				// Ein leerer Port bedeutet: Docker wählt.
				m["HostPort"] = ""
			}
		}
	}
}

// endpoint übernimmt die Netzwerkeinstellungen eines Containers.
func (p *planner) endpoint(network string, raw json.RawMessage, shortID string) (map[string]any, error) {
	in, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	// Zweitnamen im Netzwerk. Die alte kurze ID fällt weg, umbenannte Container werden angepasst.
	var aliases []string
	for _, a := range strs(in["Aliases"]) {
		if a == shortID {
			continue
		}
		if n := p.names[a]; n != "" {
			a = n
		}
		aliases = append(aliases, a)
	}
	if aliases != nil {
		out["Aliases"] = aliases
	}
	// Verknüpfungen und Treiberoptionen unverändert übernehmen.
	for _, k := range []string{"Links", "DriverOpts"} {
		if in[k] != nil {
			out[k] = in[k]
		}
	}
	// Eine feste Adresse gilt nur am alten Ort und im alten Adressbereich.
	if in["IPAMConfig"] != nil && p.req.NewName == "" && !p.noStaticIP[network] {
		out["IPAMConfig"] = in["IPAMConfig"]
	}
	return out, nil
}
