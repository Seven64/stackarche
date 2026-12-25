package engine

// archive/tar für Dateipakete an die Docker-API, encoding/json für die Meldungen von restic.
import (
	"archive/tar"   // tar-Archive
	"bytes"         // Daten im Arbeitsspeicher
	"context"       // Abbruch und Fristen weitergeben
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"fmt"           // Texte zusammensetzen
	"io"            // Datenströme
	"log"           // Meldungen ins Container-Protokoll
	"os"            // Dateien, Umgebung, Programmende
	"path"          // Pfade mit /
	"sort"          // Listen sortieren
	"strconv"       // Zahlen und Texte umwandeln
	"strings"       // Texte durchsuchen und zerlegen
	"time"          // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/docker"    // Zugang zu Docker
	"github.com/Seven64/stackarche/internal/helpercmd" // Befehle im Hilfscontainer
	"github.com/Seven64/stackarche/internal/model"     // gemeinsame Datentypen
	"github.com/Seven64/stackarche/internal/store"     // Datenbank
)

// backupRequest ist die Sicherung eines einzelnen Projekts.
type backupRequest struct {
	project   string          // Kennung des Projekts
	selection model.Selection // was gesichert wird
	mode      string          // laufen lassen, pausieren oder stoppen
	targets   []model.Target  // schon geprüft, das erste wird zuerst beschrieben
	jobID     string          // zugehörige Aufgabe
	safety    bool            // Sicherheits-Snapshot vor einer Wiederherstellung
	retention model.Retention // Aufbewahrung
}

// Mit imagePrefix beginnen die Namen der Images, die StackArche aus Containern erzeugt.
const imagePrefix = "stackarche/"

// tarStream verpackt eine große Datei, während sie durchläuft. So muss sie nicht in den Arbeitsspeicher
// passen.
func tarStream(name string, size, mode int64, r io.Reader) io.Reader {
	// Was in pw geschrieben wird, kommt bei pr heraus.
	pr, pw := io.Pipe()
	// Nebenher packen: Kopf, Inhalt, Abschluss. Ein Fehler wird an den Leser weitergereicht.
	go func() {
		w := tar.NewWriter(pw)
		err := w.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: size, ModTime: time.Now()})
		if err == nil {
			_, err = io.Copy(w, r)
		}
		if err == nil {
			err = w.Close()
		}
		pw.CloseWithError(err)
	}()
	return pr
}

// staged sammelt alles, was außer den eingebundenen Daten in den Hilfscontainer kommt.
type staged struct {
	files  map[string]file     // nach vollständigem Pfad
	dumps  map[string]*os.File // Dateiname → geöffnete vorübergehende Datei
	images []string            // Namen der Images
}

// close löscht die vorübergehenden Datenbank-Exporte.
func (s *staged) close() {
	for _, f := range s.dumps {
		dropTemp(f)
	}
}

// backupProject schreibt einen Snapshot eines Projekts auf jedes Ziel.
func (t *task) backupProject(req backupRequest) error {
	e, ctx := t.e, t.ctx
	name := projectName(req.project)
	// Das Projekt suchen. Es könnte seit dem Anlegen der Aufgabe verschwunden sein.
	p, ok, err := e.Project(ctx, req.project)
	if err != nil {
		return err
	}
	if !ok {
		return e.errorf("„%s“ gibt es auf dieser NAS nicht (mehr)", "“%s” does not exist on this NAS (any more)", name)
	}
	t.phase(e.T("Sichere %s", "Backing up %s"), name)

	// Zu jedem Container alle Einzelheiten holen und nach Startreihenfolge sortieren.
	var list []*docker.Container
	for _, c := range p.Containers {
		x, err := e.D.InspectContainer(ctx, c.ID)
		if err != nil {
			return err
		}
		list = append(list, x)
	}
	list = startOrder(list)

	// Beschreibung des Snapshots beginnen.
	m := model.Manifest{
		Version: model.ManifestVersion, CreatedAt: time.Now(), Host: e.info.Name, Docker: e.info.ServerVersion, Arch: e.info.Architecture,
		ProjectID: p.ID, Project: p.Name, Compose: p.Compose, Mode: req.mode, Selection: req.selection,
	}
	// Warnungen landen im Protokoll und zusätzlich im Snapshot.
	warn := func(de, en string, args ...any) {
		m.Warnings = append(m.Warnings, t.warn(de, en, args...))
	}
	// Sammelstelle für Dateien, Exporte und Images. Am Ende wird aufgeräumt.
	st := &staged{files: map[string]file{}, dumps: map[string]*os.File{}}
	defer st.close()

	// Container, Netzwerke und Volumes beschreiben.
	if err := t.describe(&m, list); err != nil {
		return err
	}
	// Teil „Container“: Images auswählen. Die dafür erzeugten Namen werden am Ende wieder entfernt, auch nach
	// einem Fehler.
	if req.selection.Images {
		tags, err := t.pickImages(&m, list, st)
		defer func() {
			for _, tag := range tags {
				e.dropImage(context.WithoutCancel(ctx), tag)
			}
		}()
		if err != nil {
			return err
		}
	}
	// Teil „Konfiguration“: Compose-Dateien einsammeln.
	if req.selection.Config && p.Compose {
		t.collectConfig(&m, list, st, warn)
	}
	// Teil „Datenbank-Export“: jede erkannte Datenbank exportieren.
	if req.selection.Dumps {
		for _, c := range list {
			cfg, _ := decodeBasics(c)
			kind := databaseOf(cfg.Image)
			if kind == "" {
				continue
			}
			// Ein Export geht nur, solange die Datenbank läuft.
			if !c.State.Running || c.State.Paused {
				warn("%s läuft nicht, deshalb kein Datenbank-Export", "%s is not running, so there is no database export", c.Name)
				continue
			}
			t.info("Exportiere Datenbank %s", "Exporting database %s", c.Name)
			f, err := e.dumpDatabase(ctx, c, kind)
			// Misslingt ein Export, geht die Sicherung mit einer Warnung weiter. Nur ein Abbruch beendet sie.
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				warn("Datenbank-Export von %s fehlgeschlagen: %v", "Database export of %s failed: %v", c.Name, err)
				continue
			}
			// Dateiname ohne problematische Zeichen.
			file := unsafeKey.ReplaceAllString(c.Name, "_") + ".sql"
			st.dumps[file] = f
			m.Dumps = append(m.Dumps, model.Dump{Container: c.Name, Engine: kind, File: file})
		}
	}
	// Teil „Daten“: Volumes und Ordner auswählen.
	var mounts []mount
	if req.selection.Data {
		if mounts, err = t.pickData(&m, p, req.selection.ExcludeMounts, warn); err != nil {
			return err
		}
	}

	// first ist das erste Ziel, das geklappt hat, good sind alle erfolgreichen.
	var first model.Target
	var good []model.Target
	id := ""
	// Alle Ziele nacheinander.
	for _, target := range req.targets {
		result := model.RunItem{Name: name, Target: target.Name, Status: model.StatusSuccess}
		if id == "" {
			// Angehalten werden die Container nur für das erste Ziel, das funktioniert.
			if result.SnapshotID, err = t.writeSnapshot(target, req, m, list, mounts, st); err == nil {
				id, first = result.SnapshotID, target
			}
		} else {
			// Alle weiteren Ziele bekommen eine Kopie dieses Snapshots.
			t.phase(e.T("Kopiere %s nach %s", "Copying %s to %s"), name, target.Name)
			result.SnapshotID, err = t.copySnapshot(first, target, id, req)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Ein Fehler betrifft nur dieses Ziel, die anderen kommen trotzdem dran.
		if err != nil {
			t.fail("Sichern auf %s fehlgeschlagen: %v", "Saving to %s failed: %v", target.Name, err)
			result.Status, result.Message = model.StatusFailed, err.Error()
		} else {
			good = append(good, target)
		}
		t.item(result)
	}
	if id == "" && req.safety {
		return err // ohne Sicherheits-Snapshot darf keine Wiederherstellung beginnen
	}
	// Alte Snapshots löschen, aber nur auf Zielen, die gerade erfolgreich waren. Probleme dabei sind nur
	// Warnungen.
	if !req.safety && !req.retention.Empty() {
		for _, x := range good {
			if err := t.applyRetention(x, req); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				t.warn("Alte Snapshots auf %s konnten nicht aufgeräumt werden: %v", "Old snapshots on %s could not be cleaned up: %v", x.Name, err)
			}
		}
	}
	return nil
}

// describe trägt Container, Netzwerke und Volumes in die Beschreibung ein.
func (t *task) describe(m *model.Manifest, list []*docker.Container) error {
	// Zuordnung von ID zu Name, weil IDs nach einer Wiederherstellung andere sind.
	names := map[string]string{}
	for _, c := range list {
		names[c.ID] = c.Name
	}
	// Benutzte Netzwerke und Volumes merken, jedes nur einmal.
	nets, vols := map[string]bool{}, map[string]bool{}
	for _, c := range list {
		cfg, _ := decodeBasics(c)
		host, err := t.nameReferences(c.HostConfig, names)
		if err != nil {
			return err
		}
		// Alles, was zum Wiederanlegen des Containers nötig ist.
		mc := model.Container{
			ID: c.ID, Name: c.Name, Image: cfg.Image, Running: c.State.Running,
			Config: c.Config, HostConfig: host, Networks: c.NetworkSettings.Networks, Mounts: c.Mounts,
		}
		// Prüfsumme des Images merken. Damit lässt sich später genau diese Version herunterladen.
		if img, err := t.e.D.InspectImage(t.ctx, c.Image); err == nil && len(img.RepoDigests) > 0 {
			mc.Digest = img.RepoDigests[0]
		}
		m.Containers = append(m.Containers, mc)
		for n := range c.NetworkSettings.Networks {
			nets[n] = true
		}
		for _, x := range c.Mounts {
			if x.Type == "volume" {
				vols[x.Name] = true
			}
		}
	}
	// bridge, host und none hat jedes Docker von selbst.
	for _, n := range sortedKeys(nets) {
		if n == "bridge" || n == "host" || n == "none" {
			continue
		}
		x, err := t.e.D.InspectNetwork(t.ctx, n)
		// Inzwischen gelöscht: überspringen.
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		m.Networks = append(m.Networks, *x)
	}
	// Einstellungen der Volumes, nicht deren Inhalt.
	for _, v := range sortedKeys(vols) {
		x, err := t.e.D.InspectVolume(t.ctx, v)
		if err != nil {
			return err
		}
		m.Volumes = append(m.Volumes, *x)
	}
	return nil
}

// sortedKeys liefert die Schlüssel einer Zuordnung in fester Reihenfolge. V ist ein beliebiger Datentyp.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// nameReferences ersetzt Container-IDs in Verweisen durch Namen, denn IDs ändern sich beim Neuanlegen.
func (t *task) nameReferences(raw json.RawMessage, names map[string]string) (json.RawMessage, error) {
	host, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	// Diese drei Einstellungen können „container:<ID>“ enthalten.
	for _, k := range []string{"NetworkMode", "PidMode", "IpcMode"} {
		s, _ := host[k].(string)
		id, ok := strings.CutPrefix(s, "container:")
		// Kein solcher Verweis: nichts zu tun.
		if !ok {
			continue
		}
		// Zuerst unter den eigenen Containern nachsehen, sonst Docker fragen.
		name := names[id]
		if name == "" {
			if c, err := t.e.D.InspectContainer(t.ctx, id); err == nil {
				name = c.Name
			}
		}
		if name != "" {
			host[k] = "container:" + name
		}
	}
	return json.Marshal(host)
}

// decodeObject liest JSON, ohne bei großen Zahlen Stellen zu verlieren.
func decodeObject(raw json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return out, d.Decode(&out)
}

// pickImages entscheidet, welche Images gesichert werden. Container mit geänderten Dateien werden als eigenes
// Image festgehalten. Zurück kommen vorübergehende Namen, die am Ende entfernt werden müssen.
func (t *task) pickImages(m *model.Manifest, list []*docker.Container, st *staged) (tags []string, err error) {
	e, ctx := t.e, t.ctx
	// refs sammelt die Namen, jeden nur einmal.
	refs := map[string]bool{}
	for i, c := range list {
		mc := &m.Containers[i]
		// Name für ein eigenes Image: stackarche/<Container>, als Version dient die Kennung des Laufs.
		repo := imagePrefix + strings.ToLower(strings.Trim(unsafeKey.ReplaceAllString(c.Name, "-"), "-_."))
		tag := t.run.ID
		// Gibt es im Container Dateien, die vom Image abweichen?
		changed, err := e.D.HasChanges(ctx, c.ID)
		if err != nil {
			return tags, err
		}
		// Ja: den jetzigen Stand als neues Image festhalten.
		if changed {
			t.info("%s enthält eigene Änderungen und wird als Image gesichert", "%s contains changes of its own and is saved as an image", c.Name)
			if err := e.D.Commit(ctx, c.ID, repo, tag); err != nil {
				return tags, err
			}
			mc.SavedImage = repo + ":" + tag
			tags = append(tags, mc.SavedImage)
		} else {
			// Nein: Zeigt der Image-Name noch auf genau dieses Image, reicht der vorhandene Name.
			cur, err := e.D.InspectImage(ctx, mc.Image)
			if err == nil && cur.ID == c.Image && !strings.HasPrefix(mc.Image, "sha256:") && !strings.Contains(mc.Image, "@") {
				mc.SavedImage = mc.Image
			} else { // der Name gehört inzwischen zu einem neueren Image oder es gibt keinen
				// Dann bekommt das alte Image einen vorübergehenden Namen. Findet Docker es nicht mehr,
				// scheitert die Sicherung dieses Projekts hier mit „No such image“.
				if err := e.D.TagImage(ctx, c.Image, repo, tag); err != nil {
					return tags, err
				}
				mc.SavedImage = repo + ":" + tag
				tags = append(tags, mc.SavedImage)
			}
		}
		refs[mc.SavedImage] = true
	}
	st.images = sortedKeys(refs)
	return tags, nil
}

// dropImage entfernt einen von StackArche erzeugten Image-Namen. Wird das Image noch benutzt, lehnt Docker
// das ab, und es bleibt.
func (e *Engine) dropImage(ctx context.Context, ref string) {
	// Fremde Images niemals anfassen.
	if !strings.HasPrefix(ref, imagePrefix) {
		return
	}
	err := e.D.RemoveImage(ctx, ref)
	var a *docker.APIError
	// „Gibt es nicht“ (404) und „wird benutzt“ (409) sind in Ordnung.
	if err != nil && !(errors.As(err, &a) && (a.Status == 404 || a.Status == 409)) {
		log.Printf("remove image %s: %v", ref, err)
	}
}

// collectConfig liest die Compose-Dateien. Probleme sind nur Warnungen, denn für eine Wiederherstellung
// genügen die Container-Einstellungen.
func (t *task) collectConfig(m *model.Manifest, list []*docker.Container, st *staged, warn func(de, en string, args ...any)) {
	// Ordner → Dateien darin.
	dirs := map[string]map[string]bool{}
	for _, c := range list {
		// Compose schreibt Ordner und Dateipfade als Zusatzangaben an die Container.
		cfg, _ := decodeBasics(c)
		dir := cfg.Labels[labelDir]
		if dir != "" && path.IsAbs(dir) && dirs[dir] == nil {
			dirs[dir] = map[string]bool{}
		}
		for _, f := range strings.Split(cfg.Labels[labelFiles], ",") {
			if !path.IsAbs(f) {
				continue
			}
			// Datei im Projektordner: relativen Pfad merken. Sonst gilt ihr eigener Ordner.
			if rel, ok := strings.CutPrefix(f, strings.TrimSuffix(dir, "/")+"/"); ok && dir != "" {
				dirs[dir][rel] = true
			} else {
				if dirs[path.Dir(f)] == nil {
					dirs[path.Dir(f)] = map[string]bool{}
				}
				dirs[path.Dir(f)][path.Base(f)] = true
			}
		}
	}
	// Jeden Ordner lesen und in der Beschreibung vermerken.
	for i, dir := range sortedKeys(dirs) {
		names, err := t.readConfigDir(dir, i, sortedKeys(dirs[dir]), st)
		if err != nil {
			warn("Compose-Dateien in %s sind nicht lesbar (%v). Die Container-Einstellungen sind trotzdem gesichert.",
				"Compose files in %s are not readable (%v). The container settings are saved anyway.", dir, err)
			continue
		}
		m.Files = append(m.Files, model.Files{Index: i, Dir: dir, Names: names})
	}
}

// readConfigDir liest die Dateien eines Ordners über einen Hilfscontainer ein.
func (t *task) readConfigDir(dir string, index int, files []string, st *staged) ([]string, error) {
	var names []string
	// Der Hilfsbefehl collect kopiert die passenden Dateien nach /out und nennt ihre Namen.
	h := helper{
		Entrypoint: []string{"stackarche"}, Cmd: append([]string{"internal", "collect", "/src", "/out"}, files...),
		// Der Ordner ist nur lesend eingebunden.
		Mounts: []mount{{Type: "bind", Source: dir, Target: "/src", ReadOnly: true}},
		Stdout: &lineWriter{fn: func(l []byte) { names = append(names, string(l)) }},
		// Danach die Dateien als tar-Archiv aus dem Hilfscontainer holen.
		Finish: func(ctx context.Context, id string) error {
			if len(names) == 0 {
				return errors.New("no files")
			}
			r, err := t.e.D.GetArchive(ctx, id, "/out")
			if err != nil {
				return err
			}
			defer r.Close()
			in := tar.NewReader(r)
			// Eintrag für Eintrag auspacken. Nur normale Dateien zählen.
			for {
				h, err := in.Next()
				if errors.Is(err, io.EOF) {
					return nil
				}
				if err != nil {
					return err
				}
				if h.Typeflag != tar.TypeReg {
					continue
				}
				raw, err := io.ReadAll(in)
				if err != nil {
					return err
				}
				// Unter dem späteren Pfad im Snapshot ablegen, mit Rechten und Besitzer.
				st.files[fmt.Sprintf("/backup/meta/compose/%d/%s", index, strings.TrimPrefix(h.Name, "out/"))] = file{raw, h.Mode, h.Uid, h.Gid}
			}
		},
	}
	return names, t.e.run(t.ctx, h)
}

// pickData bindet die ausgewählten Volumes und Ordner nur lesend ein.
func (t *task) pickData(m *model.Manifest, p Project, exclude []string, warn func(de, en string, args ...any)) ([]mount, error) {
	// Abgewählte Teile merken.
	skip := map[string]bool{}
	for _, k := range exclude {
		skip[k] = true
	}
	var out []mount
	for _, x := range p.Mounts {
		// Abgewähltes und Systemordner auslassen.
		if skip[x.Key] || x.System {
			continue
		}
		d := model.Data{Key: x.Key, Type: x.Type, Source: x.Source, Containers: x.Containers}
		// Ordner des Hosts prüfen: Gibt es ihn noch? Ist es eine einzelne Datei?
		if x.Type == "bind" {
			st, ok, err := t.e.probe(t.ctx, x.Source)
			if err != nil {
				return nil, err
			}
			if !ok {
				warn("%s gibt es nicht mehr und fehlt in diesem Backup", "%s no longer exists and is missing from this backup", x.Source)
				continue
			}
			// Sockets und Geräte lassen sich nicht sichern.
			special, dir := splitMode(st.Mode)
			if special {
				continue
			}
			d.File = !dir
		}
		// In die Beschreibung aufnehmen und zum Einbinden vormerken.
		m.Data = append(m.Data, d)
		out = append(out, mount{Type: x.Type, Source: x.Source, Target: dataPath(d.Key), ReadOnly: true})
	}
	return out, nil
}

// dataPath ist der Ort eines Volumes oder Ordners im Snapshot.
func dataPath(key string) string { return "/backup/data/" + key + "/content" }

// repoExcludes hält einen Backup-Ordner, der innerhalb gesicherter Daten liegt, aus dem eigenen Backup
// heraus. Über Umwege erreichbare Ordner erkennt restic an der Kennungsdatei.
func repoExcludes(data []model.Data, targets []model.Target) []string {
	// restic überspringt jeden Ordner, der diese Kennungsdatei enthält.
	out := []string{"--exclude-if-present", helpercmd.Marker}
	for _, d := range data {
		if d.Type != "bind" || d.File {
			continue
		}
		src := strings.TrimSuffix(path.Clean(d.Source), "/")
		// Zusätzlich jedes Ziel ausschließen, das in einem gesicherten Ordner liegt.
		for _, t := range targets {
			if !t.OnHost() {
				continue
			}
			if rel, ok := strings.CutPrefix(path.Clean(t.Path)+"/", src+"/"); ok {
				out = append(out, "--exclude", escapePattern(path.Join(dataPath(d.Key), rel)))
			}
		}
	}
	return out
}

// escapePattern entschärft Sonderzeichen, die restic sonst als Platzhalter versteht.
func escapePattern(p string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(p)
}

// writeSnapshot füllt den Hilfscontainer, hält die Container so kurz wie möglich an und startet restic.
func (t *task) writeSnapshot(target model.Target, req backupRequest, m model.Manifest, list []*docker.Container, mounts []mount, st *staged) (string, error) {
	e := t.e
	// Letzten Snapshot desselben Projekts suchen. Damit erkennt restic unveränderte Dateien schneller.
	parent := ""
	if old, err := e.Snapshots(t.ctx, target, false); err == nil {
		for _, s := range old {
			if s.ProjectID == req.project {
				parent = s.ID
				break
			}
		}
	}
	// Befehl für restic zusammenstellen: den ganzen Ordner /backup sichern und mit Merkmalen versehen.
	args := []string{"backup", "/backup", "--json", "--host", e.info.Name, "--group-by", "host,paths"}
	for _, tag := range snapshotTags(req, t.run.ID) {
		args = append(args, "--tag", tag)
	}
	if parent != "" {
		args = append(args, "--parent", parent)
	}
	args = append(args, repoExcludes(m.Data, req.targets)...)

	// Ergebnis von restic: Kennung, geprüfte Menge, neu gespeicherte Menge.
	var sum struct {
		SnapshotID string `json:"snapshot_id"`
		Total      int64  `json:"total_bytes_processed"`
		Added      int64  `json:"data_added"`
	}
	// resume startet angehaltene Container wieder. Bis etwas angehalten ist, macht es nichts. defer sorgt
	// dafür, dass es auf jedem Weg nach draußen läuft.
	resume := func() {}
	defer func() { resume() }()
	// Hilfscontainer mit den Daten. restic meldet sich zeilenweise als JSON.
	h := helper{
		Mounts: mounts,
		Stdout: &lineWriter{fn: func(l []byte) {
			var x struct {
				Type    string  `json:"message_type"`
				Percent float64 `json:"percent_done"`
			}
			if json.Unmarshal(l, &x) != nil {
				return
			}
			// status enthält den Fortschritt, summary das Endergebnis.
			switch x.Type {
			case "status":
				t.progress(x.Percent)
			case "summary":
				_ = json.Unmarshal(l, &sum)
			}
		}},
		// Vor dem Start: Beschreibung, Compose-Dateien, Exporte und Images in den Hilfscontainer legen.
		Prepare: func(ctx context.Context, id string) error {
			raw, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
			st.files["/backup/meta/manifest.json"] = file{data: raw, mode: 0o600}
			if err := e.D.PutArchive(ctx, id, "/", tarFiles(st.files)); err != nil {
				return err
			}
			// Datenbank-Exporte einzeln hineinkopieren, weil sie groß sein können.
			for _, name := range sortedKeys(st.dumps) {
				f := st.dumps[name]
				info, err := f.Stat()
				if err != nil {
					return err
				}
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return err
				}
				if err := e.D.PutArchive(ctx, id, "/", tarStream("backup/meta/dumps/"+name, info.Size(), 0o600, f)); err != nil {
					return err
				}
			}
			// Images aus Docker lesen und sofort weiterreichen, ohne Zwischenspeicher.
			if len(st.images) > 0 {
				t.info("Sichere Images: %s", "Saving images: %s", strings.Join(st.images, ", "))
				const dir = "/backup/meta/images"
				if err := e.D.PutArchive(ctx, id, "/", emptyDir(dir)); err != nil {
					return err
				}
				r, err := e.D.SaveImages(ctx, st.images)
				if err != nil {
					return err
				}
				defer r.Close()
				if err := e.D.PutArchive(ctx, id, dir, r); err != nil {
					return err
				}
			}
			// Erst jetzt, wenn alles andere fertig ist, die Container anhalten.
			if len(mounts) > 0 {
				resume, err = t.halt(list, req.mode)
			}
			return err
		},
	}
	// restic läuft. Danach starten die Container sofort wieder.
	err := e.onTarget(t.ctx, target, h, args...)
	resume()
	resume = func() {}
	// Die gemerkte Snapshot-Liste ist nun veraltet.
	e.forgetSnapshots(target.ID)
	// Code 3 heißt: Snapshot erstellt, aber einzelne Dateien waren nicht lesbar. Das ist eine Warnung.
	var x *exitError
	if errors.As(err, &x) && x.Code == 3 && sum.SnapshotID != "" {
		t.warn("Einige Dateien waren nicht lesbar und fehlen: %s", "Some files could not be read and are missing: %s", lastMessage(x.Stderr))
		err = nil
	}
	if err != nil {
		return "", err
	}
	// Ohne Kennung ist kein Snapshot entstanden.
	if sum.SnapshotID == "" {
		return "", errors.New("restic did not report a snapshot")
	}
	// Mengen zum Lauf addieren und ins Protokoll schreiben.
	t.addBytes(sum.Total, sum.Added)
	t.info("Snapshot %s: %s geprüft, %s neu gespeichert", "Snapshot %s: %s checked, %s newly stored", sum.SnapshotID[:8], size(sum.Total), size(sum.Added))
	return sum.SnapshotID, nil
}

// snapshotTags liefert die Merkmale eines Snapshots. Daran erkennt StackArche später Projekt, Lauf und
// Aufgabe.
func snapshotTags(req backupRequest, run string) []string {
	tags := []string{"stackarche", "project=" + req.project, "run=" + run}
	if req.jobID != "" {
		tags = append(tags, "job="+req.jobID)
	}
	if req.safety {
		tags = append(tags, "safety")
	}
	return tags
}

// size schreibt eine Datenmenge lesbar, zum Beispiel 1.5 GB.
func size(n int64) string {
	f, u := float64(n), "B"
	// So lange durch 1000 teilen, bis die Zahl klein genug ist.
	for _, next := range []string{"KB", "MB", "GB", "TB"} {
		if f < 1000 {
			break
		}
		f, u = f/1000, next
	}
	if u == "B" {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, u)
}

// copySnapshot kopiert einen fertigen Snapshot auf ein weiteres Ziel.
func (t *task) copySnapshot(from, to model.Target, id string, req backupRequest) (string, error) {
	// Zugang zu Quelle (b) und Ziel (a) vorbereiten.
	src, err := repoAccess(from, "b")
	if err != nil {
		return "", err
	}
	dst, err := repoAccess(to, "a")
	if err != nil {
		return "", err
	}
	if err := t.e.restic(t.ctx, helper{}, dst, &src, "copy", id); err != nil {
		return "", err
	}
	// Die Kopie hat eine neue Kennung. Sie wird anhand von Lauf und Projekt gefunden.
	list, err := t.e.Snapshots(t.ctx, to, true)
	if err != nil {
		return "", err
	}
	for _, s := range list {
		if s.RunID == t.run.ID && s.ProjectID == req.project && s.Safety == req.safety {
			return s.ID, nil
		}
	}
	return "", errors.New("the copied snapshot was not found")
}

// applyRetention löscht alte Snapshots, aber nur die dieser Aufgabe und dieses Projekts.
func (t *task) applyRetention(target model.Target, req backupRequest) error {
	// --prune gibt den Speicherplatz sofort frei.
	r := req.retention
	args := []string{"forget", "--tag", "stackarche,project=" + req.project + ",job=" + req.jobID, "--group-by", "", "--prune"}
	// Aufbewahrungsregeln übergeben. Mindestens der neueste Snapshot bleibt immer.
	for _, k := range []struct {
		flag string
		n    int
	}{{"--keep-last", max(r.Last, 1)}, {"--keep-daily", r.Daily}, {"--keep-weekly", r.Weekly}, {"--keep-monthly", r.Monthly}, {"--keep-yearly", r.Yearly}} {
		if k.n > 0 {
			args = append(args, k.flag, strconv.Itoa(k.n))
		}
	}
	defer t.e.forgetSnapshots(target.ID)
	_, err := t.e.output(t.ctx, target, args...)
	return err
}

// --- Container anhalten und wieder starten ---

// restartNote merkt sich einen angehaltenen Container über einen Absturz von StackArche hinweg.
type restartNote struct {
	ID     string `json:"id"`     // ID
	Name   string `json:"name"`   // Name
	Paused bool   `json:"paused"` // true: pausiert, false: gestoppt
	Order  int    `json:"order"`  // Stelle in der Startreihenfolge
}

// halt stoppt oder pausiert die laufenden Container. Die zurückgegebene Funktion bringt sie wieder in Gang
// und darf mehrfach aufgerufen werden.
func (t *task) halt(list []*docker.Container, mode string) (func(), error) {
	// „Weiterlaufen lassen“: nichts tun.
	if mode != model.ModeStop && mode != model.ModePause {
		return func() {}, nil
	}
	e := t.e
	set, err := e.S.GetSettings()
	if err != nil {
		return func() {}, err
	}
	var notes []restartNote
	// Zurückbringen in umgekehrter Reihenfolge des Anhaltens.
	resume := func() {
		for i := len(notes) - 1; i >= 0; i-- { // angehalten wurde rückwärts
			t.bringBack(notes[i])
		}
		notes = nil
	}
	// Rückwärts anhalten: zuerst die Anwendung, zuletzt ihre Datenbank.
	for i := len(list) - 1; i >= 0; i-- {
		c := list[i]
		// Nur laufende Container und niemals sich selbst.
		if !c.State.Running || c.State.Paused || c.ID == e.selfID {
			continue
		}
		// Erst in der Datenbank vormerken, dann anhalten. So geht nach einem Absturz keiner verloren.
		n := restartNote{ID: c.ID, Name: c.Name, Paused: mode == model.ModePause, Order: i}
		if err := e.S.Put(store.Restart, n.ID, n); err != nil {
			return resume, err
		}
		notes = append(notes, n)
		if n.Paused {
			t.info("Pausiere %s", "Pausing %s", c.Name)
			err = e.D.PauseContainer(t.ctx, c.ID)
		} else {
			t.info("Stoppe %s", "Stopping %s", c.Name)
			err = e.D.StopContainer(t.ctx, c.ID, set.StopTimeout)
		}
		// Bei einem Fehler wird resume mitgegeben, damit schon angehaltene wieder starten.
		if err != nil {
			return resume, err
		}
	}
	return resume, nil
}

// bringBack bringt einen angehaltenen Container wieder in Gang, absichtlich auch nach einem Abbruch.
func (t *task) bringBack(n restartNote) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.ctx), 2*time.Minute)
	defer cancel()
	if err := t.e.bringBack(ctx, n); err != nil {
		t.fail("%s konnte nicht wieder gestartet werden: %v", "%s could not be started again: %v", n.Name, err)
		return
	}
	t.info("%s läuft wieder", "%s is running again", n.Name)
}

// Dasselbe ohne Protokoll, wird auch beim Programmstart benutzt.
func (e *Engine) bringBack(ctx context.Context, n restartNote) error {
	c, err := e.D.InspectContainer(ctx, n.ID)
	// Container gibt es nicht mehr: Vormerkung löschen.
	if docker.IsNotFound(err) {
		return e.S.Delete(store.Restart, n.ID)
	}
	if err != nil {
		return err
	}
	// Je nach Zustand weiterlaufen lassen oder starten. Läuft er schon, ist nichts zu tun.
	switch {
	case c.State.Paused:
		err = e.D.UnpauseContainer(ctx, n.ID)
	case !c.State.Running:
		err = e.D.StartContainer(ctx, n.ID)
	}
	if err != nil {
		return err
	}
	// Geschafft: Vormerkung löschen.
	return e.S.Delete(store.Restart, n.ID)
}
