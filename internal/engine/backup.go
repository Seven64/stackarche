package engine

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Seven64/stackarche/internal/docker"
	"github.com/Seven64/stackarche/internal/helpercmd"
	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/store"
)

// backupRequest is the backup of one project.
type backupRequest struct {
	project   string
	selection model.Selection
	mode      string
	targets   []model.Target // already checked, first one is written first
	jobID     string
	safety    bool
	retention model.Retention
}

// imagePrefix starts the names of images StackArche makes from containers.
const imagePrefix = "stackarche/"

// tarStream packs one large file while streaming.
func tarStream(name string, size, mode int64, r io.Reader) io.Reader {
	pr, pw := io.Pipe()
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

// staged is what goes into the helper besides mounted data.
type staged struct {
	files  map[string]file     // by absolute path
	dumps  map[string]*os.File // file name → open temp file
	images []string
}

func (s *staged) close() {
	for _, f := range s.dumps {
		dropTemp(f)
	}
}

// backupProject writes one snapshot of a project to every target.
func (t *task) backupProject(req backupRequest) error {
	e, ctx := t.e, t.ctx
	name := projectName(req.project)
	p, ok, err := e.Project(ctx, req.project)
	if err != nil {
		return err
	}
	if !ok {
		return e.errorf("„%s“ gibt es auf dieser NAS nicht (mehr)", "“%s” does not exist on this NAS (any more)", name)
	}
	t.phase(e.T("Sichere %s", "Backing up %s"), name)

	var list []*docker.Container
	for _, c := range p.Containers {
		x, err := e.D.InspectContainer(ctx, c.ID)
		if err != nil {
			return err
		}
		list = append(list, x)
	}
	list = startOrder(list)

	m := model.Manifest{
		Version: model.ManifestVersion, CreatedAt: time.Now(), Host: e.info.Name, Docker: e.info.ServerVersion, Arch: e.info.Architecture,
		ProjectID: p.ID, Project: p.Name, Compose: p.Compose, Mode: req.mode, Selection: req.selection,
	}
	warn := func(de, en string, args ...any) {
		m.Warnings = append(m.Warnings, t.warn(de, en, args...))
	}
	st := &staged{files: map[string]file{}, dumps: map[string]*os.File{}}
	defer st.close()

	if err := t.describe(&m, list); err != nil {
		return err
	}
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
	if req.selection.Config && p.Compose {
		t.collectConfig(&m, list, st, warn)
	}
	if req.selection.Dumps {
		for _, c := range list {
			cfg, _ := decodeBasics(c)
			kind := databaseOf(cfg.Image)
			if kind == "" {
				continue
			}
			if !c.State.Running || c.State.Paused {
				warn("%s läuft nicht, deshalb kein Datenbank-Export", "%s is not running, so there is no database export", c.Name)
				continue
			}
			t.info("Exportiere Datenbank %s", "Exporting database %s", c.Name)
			f, err := e.dumpDatabase(ctx, c, kind)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				warn("Datenbank-Export von %s fehlgeschlagen: %v", "Database export of %s failed: %v", c.Name, err)
				continue
			}
			file := unsafeKey.ReplaceAllString(c.Name, "_") + ".sql"
			st.dumps[file] = f
			m.Dumps = append(m.Dumps, model.Dump{Container: c.Name, Engine: kind, File: file})
		}
	}
	var mounts []mount
	if req.selection.Data {
		if mounts, err = t.pickData(&m, p, req.selection.ExcludeMounts, warn); err != nil {
			return err
		}
	}

	var first model.Target
	var good []model.Target
	id := ""
	for _, target := range req.targets {
		result := model.RunItem{Name: name, Target: target.Name, Status: model.StatusSuccess}
		if id == "" {
			// The containers are only halted for the first target that works.
			if result.SnapshotID, err = t.writeSnapshot(target, req, m, list, mounts, st); err == nil {
				id, first = result.SnapshotID, target
			}
		} else {
			t.phase(e.T("Kopiere %s nach %s", "Copying %s to %s"), name, target.Name)
			result.SnapshotID, err = t.copySnapshot(first, target, id, req)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			t.fail("Sichern auf %s fehlgeschlagen: %v", "Saving to %s failed: %v", target.Name, err)
			result.Status, result.Message = model.StatusFailed, err.Error()
		} else {
			good = append(good, target)
		}
		t.item(result)
	}
	if id == "" && req.safety {
		return err // a restore must not go on without its safety snapshot
	}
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

// describe fills containers, networks and volumes of the manifest.
func (t *task) describe(m *model.Manifest, list []*docker.Container) error {
	names := map[string]string{}
	for _, c := range list {
		names[c.ID] = c.Name
	}
	nets, vols := map[string]bool{}, map[string]bool{}
	for _, c := range list {
		cfg, _ := decodeBasics(c)
		host, err := t.nameReferences(c.HostConfig, names)
		if err != nil {
			return err
		}
		mc := model.Container{
			ID: c.ID, Name: c.Name, Image: cfg.Image, Running: c.State.Running,
			Config: c.Config, HostConfig: host, Networks: c.NetworkSettings.Networks, Mounts: c.Mounts,
		}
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
	for _, n := range sortedKeys(nets) {
		if n == "bridge" || n == "host" || n == "none" {
			continue
		}
		x, err := t.e.D.InspectNetwork(t.ctx, n)
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		m.Networks = append(m.Networks, *x)
	}
	for _, v := range sortedKeys(vols) {
		x, err := t.e.D.InspectVolume(t.ctx, v)
		if err != nil {
			return err
		}
		m.Volumes = append(m.Volumes, *x)
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// nameReferences replaces container IDs in namespace settings by names, because
// IDs change when containers are created again.
func (t *task) nameReferences(raw json.RawMessage, names map[string]string) (json.RawMessage, error) {
	host, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	for _, k := range []string{"NetworkMode", "PidMode", "IpcMode"} {
		s, _ := host[k].(string)
		id, ok := strings.CutPrefix(s, "container:")
		if !ok {
			continue
		}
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

// decodeObject reads JSON without losing precision of large numbers.
func decodeObject(raw json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return out, d.Decode(&out)
}

// pickImages decides which image names to save. Containers with changed files
// are stored as an image of their own. It returns temporary tags to remove.
func (t *task) pickImages(m *model.Manifest, list []*docker.Container, st *staged) (tags []string, err error) {
	e, ctx := t.e, t.ctx
	refs := map[string]bool{}
	for i, c := range list {
		mc := &m.Containers[i]
		repo := imagePrefix + strings.ToLower(strings.Trim(unsafeKey.ReplaceAllString(c.Name, "-"), "-_."))
		tag := t.run.ID
		changed, err := e.D.HasChanges(ctx, c.ID)
		if err != nil {
			return tags, err
		}
		if changed {
			t.info("%s enthält eigene Änderungen und wird als Image gesichert", "%s contains changes of its own and is saved as an image", c.Name)
			if err := e.D.Commit(ctx, c.ID, repo, tag); err != nil {
				return tags, err
			}
			mc.SavedImage = repo + ":" + tag
			tags = append(tags, mc.SavedImage)
		} else {
			cur, err := e.D.InspectImage(ctx, mc.Image)
			if err == nil && cur.ID == c.Image && !strings.HasPrefix(mc.Image, "sha256:") && !strings.Contains(mc.Image, "@") {
				mc.SavedImage = mc.Image
			} else { // the name now belongs to a newer image, or there is none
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

// dropImage removes an image name made by StackArche. An image that is still in
// use stays; Docker refuses to remove it.
func (e *Engine) dropImage(ctx context.Context, ref string) {
	if !strings.HasPrefix(ref, imagePrefix) {
		return
	}
	err := e.D.RemoveImage(ctx, ref)
	var a *docker.APIError
	if err != nil && !(errors.As(err, &a) && (a.Status == 404 || a.Status == 409)) {
		log.Printf("remove image %s: %v", ref, err)
	}
}

// collectConfig reads compose files. Problems are only warnings, because the
// container settings alone are enough for a restore.
func (t *task) collectConfig(m *model.Manifest, list []*docker.Container, st *staged, warn func(de, en string, args ...any)) {
	dirs := map[string]map[string]bool{}
	for _, c := range list {
		cfg, _ := decodeBasics(c)
		dir := cfg.Labels[labelDir]
		if dir != "" && path.IsAbs(dir) && dirs[dir] == nil {
			dirs[dir] = map[string]bool{}
		}
		for _, f := range strings.Split(cfg.Labels[labelFiles], ",") {
			if !path.IsAbs(f) {
				continue
			}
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

func (t *task) readConfigDir(dir string, index int, files []string, st *staged) ([]string, error) {
	var names []string
	h := helper{
		Entrypoint: []string{"stackarche"}, Cmd: append([]string{"internal", "collect", "/src", "/out"}, files...),
		Mounts: []mount{{Type: "bind", Source: dir, Target: "/src", ReadOnly: true}},
		Stdout: &lineWriter{fn: func(l []byte) { names = append(names, string(l)) }},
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
				st.files[fmt.Sprintf("/backup/meta/compose/%d/%s", index, strings.TrimPrefix(h.Name, "out/"))] = file{raw, h.Mode, h.Uid, h.Gid}
			}
		},
	}
	return names, t.e.run(t.ctx, h)
}

// pickData mounts the selected volumes and folders read-only.
func (t *task) pickData(m *model.Manifest, p Project, exclude []string, warn func(de, en string, args ...any)) ([]mount, error) {
	skip := map[string]bool{}
	for _, k := range exclude {
		skip[k] = true
	}
	var out []mount
	for _, x := range p.Mounts {
		if skip[x.Key] || x.System {
			continue
		}
		d := model.Data{Key: x.Key, Type: x.Type, Source: x.Source, Containers: x.Containers}
		if x.Type == "bind" {
			st, ok, err := t.e.probe(t.ctx, x.Source)
			if err != nil {
				return nil, err
			}
			if !ok {
				warn("%s gibt es nicht mehr und fehlt in diesem Backup", "%s no longer exists and is missing from this backup", x.Source)
				continue
			}
			special, dir := splitMode(st.Mode)
			if special {
				continue
			}
			d.File = !dir
		}
		m.Data = append(m.Data, d)
		out = append(out, mount{Type: x.Type, Source: x.Source, Target: dataPath(d.Key), ReadOnly: true})
	}
	return out, nil
}

func dataPath(key string) string { return "/backup/data/" + key + "/content" }

// repoExcludes keeps a backup folder inside saved data out of its own backup.
// Folders reached under another name are caught by the marker file.
func repoExcludes(data []model.Data, targets []model.Target) []string {
	out := []string{"--exclude-if-present", helpercmd.Marker}
	for _, d := range data {
		if d.Type != "bind" || d.File {
			continue
		}
		src := strings.TrimSuffix(path.Clean(d.Source), "/")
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

func escapePattern(p string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(p)
}

// writeSnapshot fills the helper, halts containers as short as possible and
// runs restic.
func (t *task) writeSnapshot(target model.Target, req backupRequest, m model.Manifest, list []*docker.Container, mounts []mount, st *staged) (string, error) {
	e := t.e
	parent := ""
	if old, err := e.Snapshots(t.ctx, target, false); err == nil {
		for _, s := range old {
			if s.ProjectID == req.project {
				parent = s.ID
				break
			}
		}
	}
	args := []string{"backup", "/backup", "--json", "--host", e.info.Name, "--group-by", "host,paths"}
	for _, tag := range snapshotTags(req, t.run.ID) {
		args = append(args, "--tag", tag)
	}
	if parent != "" {
		args = append(args, "--parent", parent)
	}
	args = append(args, repoExcludes(m.Data, req.targets)...)

	var sum struct {
		SnapshotID string `json:"snapshot_id"`
		Total      int64  `json:"total_bytes_processed"`
		Added      int64  `json:"data_added"`
	}
	resume := func() {}
	defer func() { resume() }()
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
			switch x.Type {
			case "status":
				t.progress(x.Percent)
			case "summary":
				_ = json.Unmarshal(l, &sum)
			}
		}},
		Prepare: func(ctx context.Context, id string) error {
			raw, err := json.MarshalIndent(m, "", "  ")
			if err != nil {
				return err
			}
			st.files["/backup/meta/manifest.json"] = file{data: raw, mode: 0o600}
			if err := e.D.PutArchive(ctx, id, "/", tarFiles(st.files)); err != nil {
				return err
			}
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
			if len(mounts) > 0 {
				resume, err = t.halt(list, req.mode)
			}
			return err
		},
	}
	err := e.onTarget(t.ctx, target, h, args...)
	resume()
	resume = func() {}
	e.forgetSnapshots(target.ID)
	var x *exitError
	if errors.As(err, &x) && x.Code == 3 && sum.SnapshotID != "" {
		t.warn("Einige Dateien waren nicht lesbar und fehlen: %s", "Some files could not be read and are missing: %s", lastMessage(x.Stderr))
		err = nil
	}
	if err != nil {
		return "", err
	}
	if sum.SnapshotID == "" {
		return "", errors.New("restic did not report a snapshot")
	}
	t.addBytes(sum.Total, sum.Added)
	t.info("Snapshot %s: %s geprüft, %s neu gespeichert", "Snapshot %s: %s checked, %s newly stored", sum.SnapshotID[:8], size(sum.Total), size(sum.Added))
	return sum.SnapshotID, nil
}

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

func size(n int64) string {
	f, u := float64(n), "B"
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

// copySnapshot copies a finished snapshot to another target.
func (t *task) copySnapshot(from, to model.Target, id string, req backupRequest) (string, error) {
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

// applyRetention removes old snapshots of this job and project only.
func (t *task) applyRetention(target model.Target, req backupRequest) error {
	r := req.retention
	args := []string{"forget", "--tag", "stackarche,project=" + req.project + ",job=" + req.jobID, "--group-by", "", "--prune"}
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

// --- stopping and starting containers ---

// restartNote remembers a halted container across a crash of StackArche.
type restartNote struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Paused bool   `json:"paused"`
	Order  int    `json:"order"`
}

// halt stops or pauses the running containers. The returned function brings
// them back and may be called more than once.
func (t *task) halt(list []*docker.Container, mode string) (func(), error) {
	if mode != model.ModeStop && mode != model.ModePause {
		return func() {}, nil
	}
	e := t.e
	set, err := e.S.GetSettings()
	if err != nil {
		return func() {}, err
	}
	var notes []restartNote
	resume := func() {
		for i := len(notes) - 1; i >= 0; i-- { // halted in reverse order
			t.bringBack(notes[i])
		}
		notes = nil
	}
	for i := len(list) - 1; i >= 0; i-- {
		c := list[i]
		if !c.State.Running || c.State.Paused || c.ID == e.selfID {
			continue
		}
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
		if err != nil {
			return resume, err
		}
	}
	return resume, nil
}

// bringBack starts one halted container. It ignores cancellation on purpose.
func (t *task) bringBack(n restartNote) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.ctx), 2*time.Minute)
	defer cancel()
	if err := t.e.bringBack(ctx, n); err != nil {
		t.fail("%s konnte nicht wieder gestartet werden: %v", "%s could not be started again: %v", n.Name, err)
		return
	}
	t.info("%s läuft wieder", "%s is running again", n.Name)
}

func (e *Engine) bringBack(ctx context.Context, n restartNote) error {
	c, err := e.D.InspectContainer(ctx, n.ID)
	if docker.IsNotFound(err) {
		return e.S.Delete(store.Restart, n.ID)
	}
	if err != nil {
		return err
	}
	switch {
	case c.State.Paused:
		err = e.D.UnpauseContainer(ctx, n.ID)
	case !c.State.Running:
		err = e.D.StartContainer(ctx, n.ID)
	}
	if err != nil {
		return err
	}
	return e.S.Delete(store.Restart, n.ID)
}
