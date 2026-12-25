package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Seven64/stackarche/internal/docker"
	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/store"
)

const (
	oldMark     = "-sa-old-"
	bucketUndo  = "undo"
	imageFolder = "/backup/meta/images"
)

// PreviewItem is one change a restore would make.
type PreviewItem struct {
	Kind   string `json:"kind"`   // container, volume, folder, file, network, image, config, database
	Name   string `json:"name"`   // what is created or changed
	Action string `json:"action"` // create, replace, overwrite, keep, blocked
	Note   string `json:"note,omitempty"`
}

// Preview shows what a restore would do.
type Preview struct {
	Project  string         `json:"project"`
	Manifest model.Manifest `json:"manifest"`
	Items    []PreviewItem  `json:"items"`
	Warnings []string       `json:"warnings"`
	Blocked  bool           `json:"blocked"`
}

// prepare loads a snapshot's manifest and translates it.
func (e *Engine) prepare(ctx context.Context, target model.Target, req *RestoreRequest) (model.Manifest, restorePlan, []string, error) {
	var warnings []string
	if req.NewName != "" && !validName.MatchString(req.NewName) {
		return model.Manifest{}, restorePlan{}, nil, e.errorf("Der neue Name darf nur Kleinbuchstaben, Ziffern, - und _ enthalten", "The new name may only contain lower-case letters, digits, - and _")
	}
	m, err := e.Manifest(ctx, target, req.Snapshot)
	if err != nil {
		return m, restorePlan{}, nil, err
	}
	if req.NewName == m.Project {
		return m, restorePlan{}, nil, e.errorf("Der neue Name ist derselbe wie der alte", "The new name is the same as the old one")
	}
	if req.Images && !m.Selection.Images {
		req.Images = false
	}
	if req.Images && m.Arch != "" && m.Arch != e.info.Architecture {
		req.Images = false
		warnings = append(warnings, fmt.Sprintf(e.T(
			"Das Backup stammt von einer anderen Prozessorart (%s statt %s). Die Images werden neu heruntergeladen, Änderungen im Container gehen dabei verloren.",
			"The backup is from another processor type (%s instead of %s). Images are downloaded again; changes inside containers are lost."), m.Arch, e.info.Architecture))
	}
	if req.Data && len(m.Data) == 0 {
		req.Data = false
	}
	plan, err := makePlan(m, *req)
	return m, plan, warnings, err
}

// Preview checks a restore without changing anything.
func (e *Engine) Preview(ctx context.Context, target model.Target, req RestoreRequest) (Preview, error) {
	m, plan, warnings, err := e.prepare(ctx, target, &req)
	if err != nil {
		return Preview{}, err
	}
	out := Preview{Project: plan.project, Manifest: m, Warnings: append(warnings, m.Warnings...), Items: []PreviewItem{}}
	add := func(kind, name, action, note string) {
		out.Items = append(out.Items, PreviewItem{kind, name, action, note})
		out.Blocked = out.Blocked || action == "blocked"
	}
	folder := func(kind, p string) error {
		_, exists, err := e.probe(ctx, p)
		if err != nil {
			return err
		}
		if exists {
			add(kind, p, "overwrite", "")
			return nil
		}
		root, ok, err := e.volumeRoot(ctx, p)
		if err != nil {
			return err
		}
		if !ok {
			add(kind, p, "blocked", fmt.Sprintf(e.T("%s gibt es auf dieser NAS nicht. Bitte unten einen anderen Ordner zuordnen.", "%s does not exist on this NAS. Please assign another folder below."), root))
			return nil
		}
		add(kind, p, "create", "")
		return nil
	}
	if req.Containers {
		for _, c := range plan.containers {
			action := "create"
			if _, err := e.D.InspectContainer(ctx, c.Name); err == nil {
				action = "replace"
			} else if !docker.IsNotFound(err) {
				return out, err
			}
			add("container", c.Name, action, c.Image)
		}
		for _, n := range plan.networks {
			action := "create"
			if _, err := e.D.InspectNetwork(ctx, n.Name); err == nil {
				action = "keep"
			}
			add("network", n.Name, action, "")
		}
	}
	if req.Images {
		for _, c := range plan.containers {
			if c.SavedImage != "" {
				add("image", c.SavedImage, "create", "")
			}
		}
	}
	if req.Data {
		for _, d := range plan.data {
			if d.Type == "volume" {
				action := "create"
				if _, err := e.D.InspectVolume(ctx, d.Dest); err == nil {
					action = "overwrite"
				}
				add("volume", d.Dest, action, "")
				continue
			}
			kind := "folder"
			if d.File {
				kind = "file"
			}
			if err := folder(kind, d.Dest); err != nil {
				return out, err
			}
		}
	}
	if req.Containers {
		// Folders that containers need although they are not in the backup.
		for _, p := range plan.missingFolders(req) {
			if _, exists, err := e.probe(ctx, p); err != nil {
				return out, err
			} else if !exists {
				if err := folder("folder", p); err != nil {
					return out, err
				}
				out.Items[len(out.Items)-1].Note += e.T(" Nicht im Backup, bleibt leer.", " Not in the backup, stays empty.")
			}
		}
	}
	if req.Config {
		for _, f := range plan.files {
			if err := folder("config", f.Dest); err != nil {
				return out, err
			}
		}
	}
	if req.Dumps {
		for _, d := range m.Dumps {
			add("database", d.Container, "overwrite", "")
		}
	}
	return out, nil
}

// missingFolders lists bind mounts whose content this restore does not bring.
func (p restorePlan) missingFolders(req RestoreRequest) []string {
	have := map[string]bool{}
	if req.Data {
		for _, d := range p.data {
			have[d.Dest] = true
		}
	}
	need := map[string]bool{}
	for _, c := range p.containers {
		for _, b := range c.binds {
			if !have[b] && !systemPath(b) {
				need[b] = true
			}
		}
	}
	return sortedKeys(need)
}

// undoNote is enough to bring the old containers back, even after a crash.
type undoNote struct {
	Run     string    `json:"run"`
	Old     []oldOne  `json:"old"`
	Created []string  `json:"created"`
	At      time.Time `json:"at"`
}

type oldOne struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Image   string `json:"image"`
}

func (e *Engine) saveUndo(n *undoNote) error { return e.S.Put(bucketUndo, n.Run, n) }

// undo removes half-restored containers and puts the old ones back.
func (e *Engine) undo(ctx context.Context, n *undoNote) error {
	var errs []error
	for _, id := range n.Created {
		if err := e.D.RemoveContainer(ctx, id, false); err != nil && !docker.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	for i := len(n.Old) - 1; i >= 0; i-- { // stopped in reverse order
		o := n.Old[i]
		c, err := e.D.InspectContainer(ctx, o.ID)
		if docker.IsNotFound(err) {
			continue
		}
		if err == nil && c.Name != o.Name {
			err = e.D.RenameContainer(ctx, o.ID, o.Name)
		}
		if err == nil && o.Running && !c.State.Running {
			err = e.D.StartContainer(ctx, o.ID)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", o.Name, err))
		}
	}
	if len(errs) == 0 {
		return e.S.Delete(bucketUndo, n.Run)
	}
	return errors.Join(errs...)
}

// restoreProject restores one snapshot.
func (t *task) restoreProject(target model.Target, req RestoreRequest) (err error) {
	e, ctx := t.e, t.ctx
	m, plan, warnings, err := e.prepare(ctx, target, &req)
	if err != nil {
		return err
	}
	name := projectName(plan.project)
	for _, w := range warnings {
		t.warn("%s", "%s", w)
	}
	t.phase(e.T("Stelle %s wieder her", "Restoring %s"), name)
	if err := t.checkFolders(plan, req); err != nil {
		return err
	}
	if req.Safety && !plan.renamed {
		if err := t.safetySnapshot(target, plan.project); err != nil {
			return err
		}
		t.phase(e.T("Stelle %s wieder her", "Restoring %s"), name)
	}
	if req.Images {
		if err := t.loadImages(target, req.Snapshot); err != nil {
			return err
		}
	}
	if req.Containers {
		if err := t.needImages(plan); err != nil {
			return err
		}
	}
	dropIP := map[string]bool{}
	if req.Containers {
		if err := t.createNetworks(plan, dropIP); err != nil {
			return err
		}
	}
	if req.Containers || req.Data {
		for _, v := range plan.volumes {
			if _, err := e.D.InspectVolume(ctx, v.Name); docker.IsNotFound(err) {
				if err := e.D.CreateVolume(ctx, v); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
		}
	}

	undo := &undoNote{Run: t.run.ID + "-" + NewID(), At: time.Now()}
	defer func() {
		if err == nil {
			return
		}
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		if len(undo.Old)+len(undo.Created) == 0 {
			return
		}
		if e := t.e.undo(bg, undo); e != nil {
			t.fail("Die vorherigen Container konnten nicht vollständig zurückgeholt werden: %v", "The previous containers could not be brought back completely: %v", e)
		} else {
			t.info("Die vorherigen Container sind wieder da", "The previous containers are back")
		}
	}()
	if req.Containers {
		if err := t.setAside(plan, undo); err != nil {
			return err
		}
	}
	resume := func() {}
	defer func() { resume() }()
	if req.Data {
		if resume, err = t.haltUsers(plan); err != nil {
			return err
		}
		if err := t.restoreData(target, req.Snapshot, plan.data); err != nil {
			return err
		}
	}
	if req.Config {
		if err := t.restoreConfig(target, req.Snapshot, plan.files); err != nil {
			return err
		}
	}
	if req.Containers {
		if err := t.createContainers(plan, req, dropIP, undo); err != nil {
			return err
		}
	}
	resume() // imports need running databases
	if req.Dumps {
		for _, d := range m.Dumps {
			c := newPlanner(m, req).names[d.Container]
			t.info("Spiele Datenbank %s ein", "Importing database %s", c)
			if err := t.importDump(target, req.Snapshot, d, c); err != nil {
				return e.errorf("Datenbank %s konnte nicht eingespielt werden: %w", "Database %s could not be imported: %w", c, err)
			}
		}
	}

	// Success: the old containers are no longer needed.
	for _, o := range undo.Old {
		if err := e.D.RemoveContainer(ctx, o.ID, false); err != nil && !docker.IsNotFound(err) {
			t.warn("Der alte Container %s konnte nicht gelöscht werden: %v", "The old container %s could not be deleted: %v", o.Name+oldMark, err)
			continue
		}
		e.dropImage(ctx, o.Image) // left over from an earlier restore
	}
	undo.Old, undo.Created = nil, nil
	return e.S.Delete(bucketUndo, undo.Run)
}

// checkFolders refuses paths on volumes this NAS does not have.
func (t *task) checkFolders(plan restorePlan, req RestoreRequest) error {
	e := t.e
	var paths []string
	if req.Data {
		for _, d := range plan.data {
			if d.Type == "bind" {
				paths = append(paths, d.Dest)
			}
		}
	}
	if req.Containers {
		paths = append(paths, plan.missingFolders(req)...)
	}
	if req.Config {
		for _, f := range plan.files {
			paths = append(paths, f.Dest)
		}
	}
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[rootOf(p)] {
			continue
		}
		seen[rootOf(p)] = true
		if root, ok, err := e.volumeRoot(t.ctx, p); err != nil {
			return err
		} else if !ok {
			return e.errorf("%s gibt es auf dieser NAS nicht. Bitte bei der Wiederherstellung einen anderen Ordner zuordnen.",
				"%s does not exist on this NAS. Please assign another folder for the restore.", root)
		}
	}
	return nil
}

func (t *task) safetySnapshot(target model.Target, project string) error {
	_, ok, err := t.e.Project(t.ctx, project)
	if err != nil {
		return err
	}
	if !ok {
		t.info("Kein Sicherheits-Snapshot nötig, das Projekt gibt es hier nicht", "No safety snapshot needed, the project does not exist here")
		return nil
	}
	t.info("Erstelle zuerst einen Sicherheits-Snapshot", "Creating a safety snapshot first")
	err = t.backupProject(backupRequest{
		project: project, mode: model.ModeStop, targets: []model.Target{target}, safety: true,
		selection: model.Selection{Config: true, Images: true, Data: true},
	})
	if err != nil {
		return t.e.errorf("Der Sicherheits-Snapshot ist fehlgeschlagen, deshalb wurde nichts verändert: %w", "The safety snapshot failed, so nothing was changed: %w", err)
	}
	return nil
}

// loadImages restores the image folder inside a helper and streams it to Docker.
func (t *task) loadImages(target model.Target, snapshot string) error {
	t.info("Lade Images aus dem Backup", "Loading images from the backup")
	h := helper{
		Stdout: t.restoreProgress(),
		Finish: func(ctx context.Context, id string) error {
			r, err := t.e.D.GetArchive(ctx, id, imageFolder)
			if err != nil {
				return err
			}
			defer r.Close()
			in := renameTar(r, func(n string) string { return strings.TrimPrefix(strings.TrimPrefix(n, "images"), "/") })
			defer in.Close()
			return t.e.D.LoadImages(ctx, in)
		},
	}
	return t.e.onTarget(t.ctx, target, h, "restore", snapshot, "--json", "--no-lock", "--target", "/", "--include", imageFolder)
}

// needImages downloads images that are neither present nor in the backup.
func (t *task) needImages(plan restorePlan) error {
	e := t.e
	done := map[string]bool{}
	for i := range plan.containers {
		c := &plan.containers[i]
		ref, _ := c.body["Image"].(string)
		if done[ref] {
			continue
		}
		done[ref] = true
		if _, err := e.D.InspectImage(t.ctx, ref); err == nil {
			continue
		} else if !docker.IsNotFound(err) {
			return err
		}
		t.info("Lade Image %s herunter", "Downloading image %s", ref)
		err := e.D.PullImage(t.ctx, ref)
		if err != nil && c.Digest != "" {
			if e.D.PullImage(t.ctx, c.Digest) == nil {
				c.body["Image"], err = c.Digest, nil
			}
		}
		if err != nil {
			return e.errorf("Image %s ist weder im Backup noch herunterladbar: %w", "Image %s is neither in the backup nor downloadable: %w", ref, err)
		}
	}
	return nil
}

func (t *task) createNetworks(plan restorePlan, dropIP map[string]bool) error {
	e := t.e
	for _, n := range plan.networks {
		if _, err := e.D.InspectNetwork(t.ctx, n.Name); err == nil {
			continue
		} else if !docker.IsNotFound(err) {
			return err
		}
		err := e.D.CreateNetwork(t.ctx, n)
		if err != nil && n.IPAM != nil {
			first := err
			n.IPAM = nil
			if err = e.D.CreateNetwork(t.ctx, n); err == nil {
				dropIP[n.Name] = true
				t.warn("Netzwerk %s hat einen neuen Adressbereich bekommen (%v)", "Network %s was given a new address range (%v)", n.Name, first)
			}
		}
		if err != nil {
			return e.errorf("Netzwerk %s: %w", "Network %s: %w", n.Name, err)
		}
	}
	return nil
}

// setAside stops and renames containers that will be replaced.
func (t *task) setAside(plan restorePlan, undo *undoNote) error {
	e := t.e
	set, err := e.S.GetSettings()
	if err != nil {
		return err
	}
	for i := len(plan.containers) - 1; i >= 0; i-- {
		c, err := e.D.InspectContainer(t.ctx, plan.containers[i].Name)
		if docker.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if c.ID == e.selfID {
			return e.errorf("StackArche kann sich nicht selbst ersetzen", "StackArche cannot replace itself")
		}
		cfg, _ := decodeBasics(c)
		undo.Old = append(undo.Old, oldOne{ID: c.ID, Name: c.Name, Running: c.State.Running, Image: cfg.Image})
		if err := e.saveUndo(undo); err != nil {
			return err
		}
		if c.State.Paused {
			if err := e.D.UnpauseContainer(t.ctx, c.ID); err != nil {
				return err
			}
		}
		if c.State.Running {
			t.info("Stoppe %s", "Stopping %s", c.Name)
			if err := e.D.StopContainer(t.ctx, c.ID, set.StopTimeout); err != nil {
				return err
			}
		}
		if err := e.D.RenameContainer(t.ctx, c.ID, c.Name+oldMark+undo.Run); err != nil {
			return err
		}
	}
	return nil
}

// haltUsers stops every running container that uses the data to be replaced.
func (t *task) haltUsers(plan restorePlan) (func(), error) {
	e := t.e
	list, err := e.D.ListContainers(t.ctx)
	if err != nil {
		return func() {}, err
	}
	var using []*docker.Container
	for _, c := range list {
		if c.ID == e.selfID || c.Labels[helperLabel] != "" || c.State != "running" {
			continue
		}
		for _, m := range c.Mounts {
			if slices.ContainsFunc(plan.data, func(d planData) bool { return d.touches(m) }) {
				x, err := e.D.InspectContainer(t.ctx, c.ID)
				if err != nil {
					return func() {}, err
				}
				using = append(using, x)
				break
			}
		}
	}
	return t.halt(startOrder(using), model.ModeStop)
}

func (d planData) touches(m docker.MountPoint) bool {
	if d.Type != m.Type {
		return false
	}
	if d.Type == "volume" {
		return d.Dest == m.Name
	}
	if systemPath(m.Source) {
		return false
	}
	a, b := path.Clean(d.Dest)+"/", path.Clean(m.Source)+"/"
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func (t *task) restoreProgress() *lineWriter {
	return &lineWriter{fn: func(l []byte) {
		var x struct {
			Type    string  `json:"message_type"`
			Percent float64 `json:"percent_done"`
		}
		if json.Unmarshal(l, &x) == nil && x.Type == "status" {
			t.progress(x.Percent)
		}
	}}
}

// restoreData writes volumes and folders back exactly as they were.
func (t *task) restoreData(target model.Target, snapshot string, data []planData) error {
	e := t.e
	exact := helper{Stdout: t.restoreProgress()}
	var check helper
	var includes []planData
	for _, d := range data {
		if d.File {
			continue
		}
		includes = append(includes, d)
		if d.Type == "volume" {
			x := mount{Type: "volume", Source: d.Dest, Target: dataPath(d.Key)}
			exact.Mounts, check.Mounts = append(exact.Mounts, x), append(check.Mounts, x)
		} else {
			b := d.Dest + ":" + dataPath(d.Key) // created when missing
			exact.Binds, check.Binds = append(exact.Binds, b), append(check.Binds, b)
		}
	}
	if len(includes) > 0 {
		t.info("Stelle Daten wieder her", "Restoring data")
		// A backup target inside a folder is not part of the snapshot. Deleting
		// surplus files there would destroy the backups themselves.
		nested := map[string]bool{}
		check.Entrypoint, check.Cmd = []string{"stackarche"}, []string{"internal", "markers", "/backup/data"}
		check.Stdout = &lineWriter{fn: func(l []byte) { nested[string(l)] = true }}
		if err := e.run(t.ctx, check); err != nil {
			return err
		}
		var clean, keep []string
		for _, d := range includes {
			if nested[d.Key] {
				keep = append(keep, "--include", dataPath(d.Key))
				t.warn("In %s liegt ein Backup-Ziel. Zusätzliche Dateien dort wurden nicht gelöscht.", "%s contains a backup target. Surplus files there were not deleted.", d.Dest)
			} else {
				clean = append(clean, "--include", dataPath(d.Key))
			}
		}
		base := []string{"restore", snapshot, "--json", "--no-lock", "--target", "/"}
		if len(clean) > 0 {
			if err := t.tolerant(e.onTarget(t.ctx, target, exact, append(append(slices.Clone(base), "--delete"), clean...)...)); err != nil {
				return err
			}
		}
		if len(keep) > 0 {
			if err := t.tolerant(e.onTarget(t.ctx, target, exact, append(slices.Clone(base), keep...)...)); err != nil {
				return err
			}
		}
	}
	for _, d := range data {
		if !d.File {
			continue
		}
		if err := t.restoreOneFile(target, snapshot, d); err != nil {
			return err
		}
	}
	return nil
}

// tolerant accepts a restore whose only problem is that the file system cannot
// store extended attributes, which is common on NAS volumes.
func (t *task) tolerant(err error) error {
	var x *exitError
	if !errors.As(err, &x) || x.Code != 1 {
		return err
	}
	other := 0
	attrs := 0
	for _, l := range strings.Split(x.Stderr, "\n") {
		var m struct {
			Type  string `json:"message_type"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(l)), &m) != nil || m.Type != "error" {
			continue
		}
		low := strings.ToLower(m.Error.Message)
		if strings.Contains(low, "xattr") || strings.Contains(low, "operation not supported") {
			attrs++
		} else {
			other++
		}
	}
	if attrs > 0 && other == 0 {
		t.warn("Einige erweiterte Dateiattribute kann dieses Laufwerk nicht speichern. Inhalte und Rechte sind vollständig.",
			"This volume cannot store some extended file attributes. Contents and permissions are complete.")
		return nil
	}
	return err
}

func (t *task) restoreOneFile(target model.Target, snapshot string, d planData) error {
	a, err := repoAccess(target, "a")
	if err != nil {
		return err
	}
	// restic runs as a child here and finds its settings in the environment.
	files := a.files
	files[secretDir+"/rclone.conf"] = []byte(a.rclone)
	h := helper{
		Files: files, Mounts: append(a.mounts, mount{Type: "volume", Source: cacheVolume, Target: "/cache"}),
		Binds: []string{path.Dir(d.Dest) + ":/parent"},
		Env: []string{"RESTIC_REPOSITORY=" + a.repo, "RESTIC_PASSWORD_FILE=" + a.pass, "RESTIC_CACHE_DIR=/cache",
			"RCLONE_CONFIG=" + secretDir + "/rclone.conf", "HOME=/root"},
	}
	argv := append(slices.Clone(a.guard), "stackarche", "internal", "restore-file", snapshot, d.Key, path.Base(d.Dest))
	h.Entrypoint, h.Cmd = argv[:1], argv[1:]
	return t.e.explain(t.e.run(t.ctx, h))
}

// restoreConfig writes compose files back next to whatever else is there.
func (t *task) restoreConfig(target model.Target, snapshot string, files []planFiles) error {
	if len(files) == 0 {
		return nil
	}
	h := helper{Stdout: t.restoreProgress()}
	args := []string{"restore", snapshot, "--json", "--no-lock", "--target", "/"}
	for _, f := range files {
		dir := fmt.Sprintf("/backup/meta/compose/%d", f.Index)
		h.Binds = append(h.Binds, f.Dest+":"+dir)
		args = append(args, "--include", dir+"/*") // not the folder's own permissions
		t.info("Stelle Compose-Dateien in %s wieder her", "Restoring compose files in %s", f.Dest)
	}
	return t.tolerant(t.e.onTarget(t.ctx, target, h, args...))
}

func (t *task) createContainers(plan restorePlan, req RestoreRequest, dropIP map[string]bool, undo *undoNote) error {
	e, ctx := t.e, t.ctx
	for _, p := range plan.missingFolders(req) {
		if _, ok, err := e.probe(ctx, p); err != nil {
			return err
		} else if ok {
			continue
		}
		t.warn("%s war nicht im Backup und wurde leer angelegt", "%s was not in the backup and was created empty", p)
		if err := e.run(ctx, helper{Entrypoint: []string{"true"}, Binds: []string{p + ":/new"}}); err != nil {
			return err
		}
	}
	for _, c := range plan.containers {
		stripIP(c, dropIP)
		t.info("Lege Container %s an", "Creating container %s", c.Name)
		id, err := e.D.CreateContainer(ctx, c.Name, c.body)
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		undo.Created = append(undo.Created, id)
		if err := e.saveUndo(undo); err != nil {
			return err
		}
		for _, n := range sortedKeys(c.extra) {
			if err := e.D.ConnectNetwork(ctx, n, id, c.extra[n]); err != nil {
				return fmt.Errorf("%s: %w", c.Name, err)
			}
		}
	}
	if !req.Start {
		return nil
	}
	started := map[string]string{}
	for i, c := range plan.containers {
		if !c.Running {
			continue
		}
		t.info("Starte %s", "Starting %s", c.Name)
		id := undo.Created[i]
		if err := e.D.StartContainer(ctx, id); err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		started[id] = c.Name
	}
	if len(started) == 0 {
		return nil
	}
	if !sleep(ctx, 3*time.Second) {
		return ctx.Err()
	}
	for id, name := range started {
		if c, err := e.D.InspectContainer(ctx, id); err == nil && !c.State.Running {
			t.warn("%s hat sich nach dem Start wieder beendet. Bitte das Container-Protokoll prüfen.", "%s stopped again after starting. Please check the container's log.", name)
		}
	}
	return nil
}

// stripIP removes fixed addresses that do not fit a network's new range.
func stripIP(c planContainer, dropIP map[string]bool) {
	for n, ep := range c.extra {
		if dropIP[n] {
			delete(ep, "IPAMConfig")
		}
	}
	nc, _ := c.body["NetworkingConfig"].(map[string]any)
	eps, _ := nc["EndpointsConfig"].(map[string]any)
	for n, ep := range eps {
		if m, ok := ep.(map[string]any); ok && dropIP[n] {
			delete(m, "IPAMConfig")
		}
	}
}

// StartRestore queues the restore of one snapshot.
func (e *Engine) StartRestore(req RestoreRequest, project string) (model.Run, error) {
	target, err := e.Target(req.Target)
	if err != nil {
		return model.Run{}, err
	}
	title := projectName(project)
	if req.NewName != "" {
		title += " → " + req.NewName
	}
	return e.submit(model.Run{Kind: "restore", Title: title, Trigger: "manual"}, func(t *task) error {
		target, err := e.ready(t.ctx, target)
		if err != nil {
			return err
		}
		if err := t.restoreProject(target, req); err != nil {
			return err
		}
		t.item(model.RunItem{Name: title, Target: target.Name, Status: model.StatusSuccess, SnapshotID: req.Snapshot})
		return nil
	})
}

// StartPathRestore puts one file or folder back to its original place.
func (e *Engine) StartPathRestore(targetID, snapshot, p string) (model.Run, error) {
	target, err := e.Target(targetID)
	if err != nil {
		return model.Run{}, err
	}
	p = path.Clean(p)
	return e.submit(model.Run{Kind: "restore", Title: path.Base(p), Trigger: "manual"}, func(t *task) error {
		target, err := e.ready(t.ctx, target)
		if err != nil {
			return err
		}
		m, err := e.Manifest(t.ctx, target, snapshot)
		if err != nil {
			return err
		}
		plan, err := makePlan(m, RestoreRequest{Data: true})
		if err != nil {
			return err
		}
		for _, d := range plan.data {
			root := dataPath(d.Key)
			if p != root && !strings.HasPrefix(p, root+"/") {
				continue
			}
			plan.data = []planData{d}
			if err := t.checkFolders(plan, RestoreRequest{Data: true}); err != nil {
				return err
			}
			resume, err := t.haltUsers(plan)
			defer resume()
			if err != nil {
				return err
			}
			if d.File {
				err = t.restoreOneFile(target, snapshot, d)
			} else {
				h := helper{Stdout: t.restoreProgress()}
				if d.Type == "volume" {
					h.Mounts = []mount{{Type: "volume", Source: d.Dest, Target: root}}
				} else {
					h.Binds = []string{d.Dest + ":" + root}
				}
				err = t.tolerant(e.onTarget(t.ctx, target, h, "restore", snapshot, "--json", "--no-lock", "--target", "/", "--include", escapePattern(p)))
			}
			if err == nil {
				t.item(model.RunItem{Name: path.Base(p), Target: target.Name, Status: model.StatusSuccess, SnapshotID: snapshot})
			}
			return err
		}
		return e.errorf("Nur Dateien aus Volumes und Ordnern lassen sich direkt zurücklegen. Bitte herunterladen.", "Only files from volumes and folders can be put back directly. Please download it.")
	})
}

// recoverUndo brings containers back that a crash left set aside.
func (e *Engine) recoverUndo(ctx context.Context) error {
	notes, err := store.List[undoNote](e.S, bucketUndo)
	if err != nil {
		return err
	}
	var errs []error
	for _, n := range notes {
		errs = append(errs, e.undo(ctx, &n))
	}
	return errors.Join(errs...)
}
