package docker

// Benutzte Pakete der Go-Standardbibliothek.
import (
	"context"         // Abbruch und Fristen weitergeben
	"encoding/base64" // Daten als Text verpacken
	"encoding/json"   // JSON lesen und schreiben
	"errors"          // Fehler erkennen und verbinden
	"fmt"             // Texte zusammensetzen
	"io"              // Datenströme
	"net/http"        // Webserver und Anfragen
	"net/url"         // Webadressen
	"os"              // Dateien, Umgebung, Programmende
	"strconv"         // Zahlen und Texte umwandeln
	"strings"         // Texte durchsuchen und zerlegen
)

// MountPoint ist ein Eintrag aus der Liste der eingebundenen Ordner und Volumes.
type MountPoint struct {
	Type        string `json:"Type"`           // volume, bind (Ordner des Hosts) oder tmpfs
	Name        string `json:"Name,omitempty"` // Name des Volumes, leer bei Ordnern
	Source      string `json:"Source"`         // Ort auf dem Host
	Destination string `json:"Destination"`    // Ort im Container
	RW          bool   `json:"RW"`             // true: beschreibbar, false: nur lesen
}

// ContainerSummary ist eine Zeile der Container-Liste.
type ContainerSummary struct {
	ID      string            `json:"Id"`      // vollständige ID
	Names   []string          `json:"Names"`   // Namen, jeweils mit führendem Schrägstrich
	Image   string            `json:"Image"`   // Image-Name, wie er beim Start angegeben war
	ImageID string            `json:"ImageID"` // Image-ID
	Labels  map[string]string `json:"Labels"`  // Zusatzangaben, darunter die von Docker Compose
	State   string            `json:"State"`   // running, exited, paused …
	Status  string            `json:"Status"`  // Text wie „Up 5 minutes“
	Mounts  []MountPoint      `json:"Mounts"`  // eingebundene Ordner und Volumes
}

// Name gibt den Container-Namen ohne führenden Schrägstrich zurück.
func (c ContainerSummary) Name() string {
	for _, n := range c.Names {
		n = strings.TrimPrefix(n, "/")
		if !strings.Contains(n, "/") { // alte Zweitnamen durch Verknüpfungen überspringen
			return n
		}
	}
	// Kein brauchbarer Name: die ersten 12 Zeichen der ID nehmen, wie es Docker auch macht.
	if len(c.ID) > 12 {
		return c.ID[:12]
	}
	return c.ID
}

// Container ist der Teil der ausführlichen Auskunft, den StackArche braucht. Config und HostConfig bleiben
// unverändertes JSON.
type Container struct {
	ID    string `json:"Id"`    // ID des Containers
	Name  string `json:"Name"`  // Name ohne Schrägstrich (siehe InspectContainer)
	Image string `json:"Image"` // ID des Images, aus dem er entstanden ist
	// Aktueller Zustand.
	State struct {
		Status  string `json:"Status"`
		Running bool   `json:"Running"`
		Paused  bool   `json:"Paused"`
		// Nur vorhanden, wenn der Container eine Selbstprüfung hat.
		Health *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config     json.RawMessage `json:"Config"`     // Einstellungen, die zum Container selbst gehören (Image, Umgebung, Befehl …)
	HostConfig json.RawMessage `json:"HostConfig"` // Einstellungen zum Host (Ports, Neustart, eingebundene Ordner …)
	Mounts     []MountPoint    `json:"Mounts"`     // eingebundene Ordner und Volumes
	// Netzwerke, an denen der Container hängt, nach Name.
	NetworkSettings struct {
		Networks map[string]json.RawMessage `json:"Networks"`
	} `json:"NetworkSettings"`
}

// Network ist ein Netzwerk, so wie Docker es beschreibt und wie es zum Neuanlegen geschickt wird.
type Network struct {
	ID         string            `json:"Id,omitempty"`   // beim Neuanlegen leer
	Name       string            `json:"Name"`           // Name
	Driver     string            `json:"Driver"`         // Art, meist bridge
	Internal   bool              `json:"Internal"`       // true: kein Zugang nach außen
	Attachable bool              `json:"Attachable"`     // einzelne Container dürfen sich von Hand verbinden
	EnableIPv6 bool              `json:"EnableIPv6"`     // IPv6 an oder aus
	IPAM       json.RawMessage   `json:"IPAM,omitempty"` // Adressbereich
	Options    map[string]string `json:"Options"`        // Optionen des Treibers
	Labels     map[string]string `json:"Labels"`         // Zusatzangaben
}

// Volume ist ein Volume, so wie Docker es beschreibt.
type Volume struct {
	Name    string            `json:"Name"`    // Name
	Driver  string            `json:"Driver"`  // Treiber, meist local
	Options map[string]string `json:"Options"` // Optionen des Treibers
	Labels  map[string]string `json:"Labels"`  // Zusatzangaben
}

// Image ist der Teil der Image-Auskunft, den StackArche braucht.
type Image struct {
	ID          string   `json:"Id"`          // ID
	RepoTags    []string `json:"RepoTags"`    // Namen mit Version, z. B. nginx:alpine
	RepoDigests []string `json:"RepoDigests"` // Prüfsummen aus der Registry
	Size        int64    `json:"Size"`        // Größe in Byte
}

// Info beschreibt den Rechner, auf dem Docker läuft.
type Info struct {
	Name          string `json:"Name"`            // Rechnername
	ServerVersion string `json:"ServerVersion"`   // Docker-Version
	Architecture  string `json:"Architecture"`    // Prozessorart, z. B. x86_64
	OS            string `json:"OperatingSystem"` // Betriebssystem
}

// PathStat beschreibt eine Datei oder einen Ordner im Container.
type PathStat struct {
	Name string      `json:"name"` // Name
	Size int64       `json:"size"` // Größe in Byte
	Mode os.FileMode `json:"mode"` // Art und Rechte
}

// esc macht einen Namen für Adressen sicher, zum Beispiel wird aus / ein %2F.
func esc(s string) string { return url.PathEscape(s) }

// Info fragt Angaben zum Rechner ab.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var i Info
	return i, c.call(ctx, http.MethodGet, "/info", nil, nil, &i)
}

// --- Container ---

// ListContainers listet alle Container auf, auch gestoppte (all=1).
func (c *Client) ListContainers(ctx context.Context) ([]ContainerSummary, error) {
	var out []ContainerSummary
	return out, c.call(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &out)
}

// InspectContainer holt alle Einzelheiten eines Containers.
func (c *Client) InspectContainer(ctx context.Context, id string) (*Container, error) {
	var out Container
	if err := c.call(ctx, http.MethodGet, "/containers/"+esc(id)+"/json", nil, nil, &out); err != nil {
		return nil, err
	}
	// Docker stellt dem Namen einen Schrägstrich voran, der hier stört.
	out.Name = strings.TrimPrefix(out.Name, "/")
	return &out, nil
}

// CreateContainer legt einen Container mit den Einstellungen aus body an, startet ihn aber noch nicht. Zurück
// kommt seine ID.
func (c *Client) CreateContainer(ctx context.Context, name string, body any) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, body, &out)
	return out.ID, err
}

// post ist die Kurzform für Anfragen ohne Inhalt und ohne auszuwertende Antwort.
func (c *Client) post(ctx context.Context, path string, q url.Values) error {
	return c.call(ctx, http.MethodPost, path, q, nil, nil)
}

// StartContainer startet einen Container.
func (c *Client) StartContainer(ctx context.Context, id string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/start", nil)
}

// StopContainer bittet den Container, sich zu beenden, und erzwingt es nach seconds Sekunden.
func (c *Client) StopContainer(ctx context.Context, id string, seconds int) error {
	return c.post(ctx, "/containers/"+esc(id)+"/stop", url.Values{"t": {strconv.Itoa(seconds)}})
}

// PauseContainer friert alle Prozesse ein.
func (c *Client) PauseContainer(ctx context.Context, id string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/pause", nil)
}

// UnpauseContainer lässt sie weiterlaufen.
func (c *Client) UnpauseContainer(ctx context.Context, id string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/unpause", nil)
}

// RenameContainer gibt dem Container einen neuen Namen.
func (c *Client) RenameContainer(ctx context.Context, id, name string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/rename", url.Values{"name": {name}})
}

// RemoveContainer löscht einen Container, auch wenn er läuft (force). Volumes ohne Namen gehen nur auf Wunsch
// mit weg.
func (c *Client) RemoveContainer(ctx context.Context, id string, anonymousVolumes bool) error {
	q := url.Values{"force": {"1"}}
	if anonymousVolumes {
		q.Set("v", "1")
	}
	return c.call(ctx, http.MethodDelete, "/containers/"+esc(id), q, nil, nil)
}

// WaitContainer wartet, bis der Container endet, und gibt seinen Exit-Code zurück.
func (c *Client) WaitContainer(ctx context.Context, id string) (int, error) {
	// Antwort von Docker: Exit-Code und gegebenenfalls eine Fehlermeldung.
	var out struct {
		StatusCode int
		Error      *struct{ Message string }
	}
	if err := c.call(ctx, http.MethodPost, "/containers/"+esc(id)+"/wait", nil, nil, &out); err != nil {
		return -1, err
	}
	// Docker selbst meldet ein Problem, das nichts mit dem Exit-Code zu tun hat.
	if out.Error != nil && out.Error.Message != "" {
		return out.StatusCode, errors.New(out.Error.Message)
	}
	return out.StatusCode, nil
}

// HasChanges sagt, ob sich Dateien im Container von seinem Image unterscheiden.
func (c *Client) HasChanges(ctx context.Context, id string) (bool, error) {
	// Docker liefert eine Liste geänderter Pfade. Leer bedeutet unverändert.
	var out []struct{ Path string }
	err := c.call(ctx, http.MethodGet, "/containers/"+esc(id)+"/changes", nil, nil, &out)
	return len(out) > 0, err
}

// Commit hält den jetzigen Dateistand des Containers als Image fest.
func (c *Client) Commit(ctx context.Context, id, repo, tag string) error {
	// pause=1 hält den Container dafür kurz an, damit der Stand in sich stimmig ist.
	q := url.Values{"container": {id}, "repo": {repo}, "tag": {tag}, "pause": {"1"}}
	return c.call(ctx, http.MethodPost, "/commit", q, struct{}{}, nil)
}

// AttachOutput gibt die gemischte Ausgabe eines Containers zurück. Vor StartContainer aufrufen, damit nichts
// verloren geht.
func (c *Client) AttachOutput(ctx context.Context, id string) (io.ReadCloser, error) {
	// Fortlaufend mitlesen, normale Ausgabe und Fehlerausgabe.
	q := url.Values{"stream": {"1"}, "stdout": {"1"}, "stderr": {"1"}}
	res, err := c.request(ctx, http.MethodPost, "/containers/"+esc(id)+"/attach", q, nil, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// PutArchive entpackt einen tar-Datenstrom in einen Ordner des Containers.
func (c *Client) PutArchive(ctx context.Context, id, dir string, tar io.Reader) error {
	res, err := c.request(ctx, http.MethodPut, "/containers/"+esc(id)+"/archive", url.Values{"path": {dir}}, tar, "application/x-tar")
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// GetArchive gibt einen Pfad aus dem Container als tar-Datenstrom zurück.
func (c *Client) GetArchive(ctx context.Context, id, path string) (io.ReadCloser, error) {
	res, err := c.request(ctx, http.MethodGet, "/containers/"+esc(id)+"/archive", url.Values{"path": {path}}, nil, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// StatPath beschreibt einen Pfad im Container. Der Container muss dafür nicht laufen.
func (c *Client) StatPath(ctx context.Context, id, path string) (PathStat, error) {
	var st PathStat
	// HEAD holt nur die Kopfzeilen, nicht den Inhalt.
	res, err := c.request(ctx, http.MethodHead, "/containers/"+esc(id)+"/archive", url.Values{"path": {path}}, nil, "")
	if err != nil {
		return st, err
	}
	defer res.Body.Close()
	// Die Angaben stehen als Base64-kodiertes JSON in einer Kopfzeile.
	raw, err := base64.StdEncoding.DecodeString(res.Header.Get("X-Docker-Container-Path-Stat"))
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(raw, &st)
}

// Exec führt einen Befehl in einem laufenden Container aus, schreibt dessen Ausgabe nach out und gibt den
// Exit-Code und das Ende der Fehlerausgabe zurück.
func (c *Client) Exec(ctx context.Context, id string, cmd, env []string, out io.Writer) (int, string, error) {
	// Schritt 1: den Befehl bei Docker anlegen. Zurück kommt eine ID.
	var created struct {
		ID string `json:"Id"`
	}
	in := map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": cmd, "Env": env}
	if err := c.call(ctx, http.MethodPost, "/containers/"+esc(id)+"/exec", nil, in, &created); err != nil {
		return -1, "", err
	}
	// Schritt 2: starten und die Ausgabe mitlesen.
	res, err := c.request(ctx, http.MethodPost, "/exec/"+esc(created.ID)+"/start", nil, strings.NewReader(`{"Detach":false,"Tty":false}`), "application/json")
	if err != nil {
		return -1, "", err
	}
	defer res.Body.Close()
	// Von der Fehlerausgabe reichen die letzten 8 KB.
	tail := &Tail{Max: 8 << 10}
	if err := Demux(res.Body, out, tail); err != nil {
		return -1, tail.String(), err
	}
	// Schritt 3: nach dem Ende den Exit-Code abfragen.
	var st struct {
		ExitCode int
		Running  bool
	}
	if err := c.call(ctx, http.MethodGet, "/exec/"+esc(created.ID)+"/json", nil, nil, &st); err != nil {
		return -1, tail.String(), err
	}
	return st.ExitCode, tail.String(), nil
}

// --- Netzwerke und Volumes ---

// InspectNetwork beschreibt ein Netzwerk.
func (c *Client) InspectNetwork(ctx context.Context, name string) (*Network, error) {
	var out Network
	if err := c.call(ctx, http.MethodGet, "/networks/"+esc(name), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateNetwork legt ein Netzwerk an. Die alte ID wird entfernt, weil Docker eine neue vergibt.
func (c *Client) CreateNetwork(ctx context.Context, n Network) error {
	n.ID = ""
	return c.call(ctx, http.MethodPost, "/networks/create", nil, n, nil)
}

// ConnectNetwork verbindet einen Container mit einem weiteren Netzwerk.
func (c *Client) ConnectNetwork(ctx context.Context, network, container string, endpoint any) error {
	return c.call(ctx, http.MethodPost, "/networks/"+esc(network)+"/connect", nil,
		map[string]any{"Container": container, "EndpointConfig": endpoint}, nil)
}

// InspectVolume beschreibt ein Volume.
func (c *Client) InspectVolume(ctx context.Context, name string) (*Volume, error) {
	var out Volume
	if err := c.call(ctx, http.MethodGet, "/volumes/"+esc(name), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateVolume legt ein Volume mit gleichem Namen, Treiber und gleichen Zusatzangaben an.
func (c *Client) CreateVolume(ctx context.Context, v Volume) error {
	return c.call(ctx, http.MethodPost, "/volumes/create", nil,
		map[string]any{"Name": v.Name, "Driver": v.Driver, "DriverOpts": v.Options, "Labels": v.Labels}, nil)
}

// --- Images ---

// InspectImage sucht ein Image nach Name oder ID. Fehlt es, meldet Docker „No such image“.
func (c *Client) InspectImage(ctx context.Context, ref string) (*Image, error) {
	var out Image
	if err := c.call(ctx, http.MethodGet, "/images/"+esc(ref)+"/json", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TagImage gibt einem vorhandenen Image einen weiteren Namen.
func (c *Client) TagImage(ctx context.Context, ref, repo, tag string) error {
	return c.post(ctx, "/images/"+esc(ref)+"/tag", url.Values{"repo": {repo}, "tag": {tag}})
}

// RemoveImage entfernt einen Image-Namen und das Image selbst, wenn es keinen anderen mehr hat.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	return c.call(ctx, http.MethodDelete, "/images/"+esc(ref), nil, nil, nil)
}

// SaveImages liefert die genannten Images als ein tar-Archiv.
func (c *Client) SaveImages(ctx context.Context, refs []string) (io.ReadCloser, error) {
	res, err := c.request(ctx, http.MethodGet, "/images/get", url.Values{"names": refs}, nil, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// progress liest Dockers Fortschrittsmeldungen bis zum Ende und gibt den ersten Fehler darin zurück.
func progress(r io.Reader) error {
	d := json.NewDecoder(r)
	for {
		// Von jeder Meldung interessiert nur das Feld error.
		var m struct {
			Error string `json:"error"`
		}
		// Ende des Datenstroms: Alles hat geklappt.
		if err := d.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		// Docker antwortet auch bei einem Fehlschlag mit Status 200. Der Fehler steht dann nur hier im Text.
		if m.Error != "" {
			return errors.New(m.Error)
		}
	}
}

// LoadImages lädt Images aus einem tar-Archiv in Docker.
func (c *Client) LoadImages(ctx context.Context, tar io.Reader) error {
	res, err := c.request(ctx, http.MethodPost, "/images/load", url.Values{"quiet": {"1"}}, tar, "application/x-tar")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return progress(res.Body)
}

// PullImage lädt ein Image aus seiner Registry herunter.
func (c *Client) PullImage(ctx context.Context, ref string) error {
	// Eine reine ID ist kein Name, unter dem man etwas herunterladen kann.
	if strings.HasPrefix(ref, "sha256:") {
		return fmt.Errorf("image %s has no name to download it by", ref)
	}
	// Mit @ ist eine feste Prüfsumme angegeben, dann wird der Name unverändert benutzt.
	q := url.Values{"fromImage": {ref}}
	if !strings.Contains(ref, "@") {
		// Sonst Name und Version am letzten Doppelpunkt trennen. Steht der vor dem letzten Schrägstrich,
		// gehört er zu einem Port.
		if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
			q = url.Values{"fromImage": {ref[:i]}, "tag": {ref[i+1:]}}
		} else {
			// Ohne Version gilt latest, sonst würde Docker alle Versionen laden.
			q.Set("tag", "latest")
		}
	}
	res, err := c.request(ctx, http.MethodPost, "/images/create", q, nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return progress(res.Body)
}
