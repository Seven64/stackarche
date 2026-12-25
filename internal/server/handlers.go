package server

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Seven64/stackarche/internal/engine"
	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/notify"
	"github.com/Seven64/stackarche/internal/store"
)

var snapshotID = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

func (s *Server) routes(h func(string, handler)) {
	h("POST /api/password", s.changePassword)
	h("GET /api/projects", s.projects)

	h("GET /api/jobs", s.jobs)
	h("POST /api/jobs", s.saveJob)
	h("PUT /api/jobs/{id}", s.saveJob)
	h("DELETE /api/jobs/{id}", s.deleteJob)
	h("POST /api/jobs/{id}/run", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return s.E.StartJob(r.PathValue("id"), "manual")
	})
	h("POST /api/backup", s.backupOnce)

	h("GET /api/targets", s.targets)
	h("POST /api/targets", s.saveTarget)
	h("PUT /api/targets/{id}", s.saveTarget)
	h("DELETE /api/targets/{id}", s.deleteTarget)
	h("POST /api/targets/{id}/test", s.testTarget)
	h("POST /api/targets/{id}/check", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return s.E.StartCheck(r.PathValue("id"), "manual")
	})
	h("POST /api/targets/{id}/unlock", s.unlockTarget)
	h("POST /api/targets/{id}/import", s.importConfig)
	h("POST /api/targets/{id}/emergency", s.emergency)
	h("GET /api/targets/{id}/snapshots", s.snapshots)
	h("POST /api/targets/{id}/snapshots/delete", s.deleteSnapshots)
	h("GET /api/targets/{id}/snapshots/{snap}/manifest", s.manifest)
	h("GET /api/targets/{id}/snapshots/{snap}/browse", s.browse)
	h("GET /api/targets/{id}/snapshots/{snap}/download", s.download)

	h("POST /api/restore/preview", s.restorePreview)
	h("POST /api/restore", s.restore)
	h("POST /api/restore/path", s.restorePath)
	h("POST /api/restore/full/preview", s.fullPreview)
	h("POST /api/restore/full", s.fullRestore)

	h("GET /api/runs", s.runs)
	h("GET /api/runs/{id}", s.run)
	h("POST /api/runs/{id}/cancel", func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return okay{s.E.Cancel(r.PathValue("id"))}, nil
	})

	h("GET /api/settings", s.settings)
	h("PUT /api/settings", s.saveSettings)
	h("POST /api/settings/test", s.testNotification)
}

func (s *Server) projects(_ http.ResponseWriter, r *http.Request) (any, error) {
	return s.E.Projects(r.Context())
}

// --- jobs ---

func (s *Server) jobs(http.ResponseWriter, *http.Request) (any, error) {
	list, err := store.List[model.Job](s.S, store.Jobs)
	for i := range list {
		list[i].NextRun = s.E.NextRun(list[i].ID)
	}
	return list, err
}

func (s *Server) validateJob(j *model.Job) error {
	j.Name = strings.TrimSpace(j.Name)
	if j.Name == "" {
		return s.bad("Bitte einen Namen eingeben", "Please enter a name")
	}
	if len(j.Targets) == 0 {
		return s.bad("Bitte mindestens ein Backup-Ziel auswählen", "Please select at least one backup target")
	}
	for _, id := range j.Targets {
		if _, err := s.E.Target(id); err != nil {
			return err
		}
	}
	if !slices.Contains([]string{model.ModeLive, model.ModePause, model.ModeStop}, j.Mode) {
		return s.bad("Unbekannte Betriebsart", "Unknown mode")
	}
	if j.AllProjects {
		j.Projects = []model.JobProject{}
		if !j.AllSelection.Any() {
			return s.bad("Bitte auswählen, was gesichert wird", "Please select what to back up")
		}
	} else {
		if len(j.Projects) == 0 {
			return s.bad("Bitte mindestens ein Projekt auswählen", "Please select at least one project")
		}
		for _, p := range j.Projects {
			if !p.Selection.Any() {
				return s.bad("Bitte für jedes Projekt auswählen, was gesichert wird", "Please select what to back up for every project")
			}
			if strings.ContainsAny(p.ID, ",\n") {
				return s.bad("Ungültiges Projekt", "Invalid project")
			}
		}
	}
	if j.Cron != "" {
		if _, err := engine.ParseCron(j.Cron); err != nil {
			return s.bad("Der Zeitplan ist ungültig", "The schedule is invalid")
		}
	}
	r := &j.Retention
	for _, n := range []*int{&r.Last, &r.Daily, &r.Weekly, &r.Monthly, &r.Yearly} {
		*n = max(0, *n)
	}
	j.NextRun = nil
	return nil
}

func (s *Server) saveJob(_ http.ResponseWriter, r *http.Request) (any, error) {
	var j model.Job
	if err := s.read(r, &j); err != nil {
		return nil, err
	}
	j.ID = r.PathValue("id")
	if j.ID == "" {
		j.ID = engine.NewID()
	} else {
		var old model.Job
		if ok, err := s.S.Get(store.Jobs, j.ID, &old); err != nil {
			return nil, err
		} else if !ok {
			return nil, &httpError{http.StatusNotFound, s.E.T("Diese Aufgabe gibt es nicht mehr", "This job no longer exists")}
		}
	}
	if err := s.validateJob(&j); err != nil {
		return nil, err
	}
	if err := s.S.Put(store.Jobs, j.ID, j); err != nil {
		return nil, err
	}
	return j, s.E.Reschedule()
}

func (s *Server) deleteJob(_ http.ResponseWriter, r *http.Request) (any, error) {
	if err := s.S.Delete(store.Jobs, r.PathValue("id")); err != nil {
		return nil, err
	}
	return okay{true}, s.E.Reschedule()
}

func (s *Server) backupOnce(_ http.ResponseWriter, r *http.Request) (any, error) {
	var j model.Job
	if err := s.read(r, &j); err != nil {
		return nil, err
	}
	j.Cron = ""
	if err := s.validateJob(&j); err != nil {
		return nil, err
	}
	return s.E.StartOnce(j)
}

// --- targets ---

type publicTarget struct {
	model.Target
	Fingerprint string `json:"fingerprint,omitempty"`
	HasPassword bool   `json:"hasPassword"`
	HasKey      bool   `json:"hasKey"`
}

func public(t model.Target) publicTarget {
	return publicTarget{Target: t.Public(), Fingerprint: engine.Fingerprint(t.HostKey), HasPassword: t.Password != "", HasKey: t.PrivateKey != ""}
}

func (s *Server) targets(http.ResponseWriter, *http.Request) (any, error) {
	list, err := store.List[model.Target](s.S, store.Targets)
	out := []publicTarget{}
	for _, t := range list {
		out = append(out, public(t))
	}
	return out, err
}

func (s *Server) saveTarget(_ http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Target model.Target `json:"target"`
		Create bool         `json:"create"`
	}
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	t := in.Target
	t.ID, t.HostKey, t.LastCheckAt, t.LastCheckOK = "", "", nil, false
	if id := r.PathValue("id"); id != "" {
		old, err := s.E.Target(id)
		if err != nil {
			return nil, err
		}
		t.ID, t.Type, t.CreatedAt, t.LastCheckAt, t.LastCheckOK = old.ID, old.Type, old.CreatedAt, old.LastCheckAt, old.LastCheckOK
		// A saved login is only reused for the same server. Otherwise a changed
		// address could be used to read the password.
		if t.Host == old.Host && t.URL == old.URL && t.Port == old.Port {
			t.HostKey = old.HostKey
			if t.Password == "" {
				t.Password = old.Password
			}
			if t.PrivateKey == "" {
				t.PrivateKey = old.PrivateKey
			}
		}
		if t.RepoPassword == "" {
			t.RepoPassword = old.RepoPassword
		}
	}
	if t.CheckCron != "" {
		if _, err := engine.ParseCron(t.CheckCron); err != nil {
			return nil, s.bad("Der Zeitplan für die Prüfung ist ungültig", "The schedule for the check is invalid")
		}
	}
	t, err := s.E.SaveTarget(r.Context(), t, in.Create)
	if err != nil {
		return nil, err
	}
	return public(t), s.E.Reschedule()
}

func (s *Server) deleteTarget(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	jobs, err := store.List[model.Job](s.S, store.Jobs)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		if slices.Contains(j.Targets, id) {
			return nil, s.bad("Das Ziel wird noch von der Aufgabe „"+j.Name+"“ benutzt", "The target is still used by the job “"+j.Name+"”")
		}
	}
	if err := s.S.Delete(store.Targets, id); err != nil {
		return nil, err
	}
	return okay{true}, s.E.Reschedule()
}

func (s *Server) testTarget(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, err := s.E.Target(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	_, err = s.E.Snapshots(r.Context(), t, true)
	return okay{true}, err
}

func (s *Server) unlockTarget(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, err := s.E.Target(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if len(s.E.Active()) > 0 {
		return nil, s.bad("Es läuft gerade noch etwas. Bitte warten, bis es fertig ist.", "Something is still running. Please wait until it is finished.")
	}
	return okay{true}, s.E.Unlock(r.Context(), t)
}

func (s *Server) importConfig(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, err := s.E.Target(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	jobs, targets, err := s.E.ImportConfig(r.Context(), t)
	return map[string]int{"jobs": jobs, "targets": targets}, err
}

// --- snapshots ---

func (s *Server) snapshotOf(r *http.Request) (model.Target, string, error) {
	t, err := s.E.Target(r.PathValue("id"))
	if err != nil {
		return t, "", err
	}
	snap := r.PathValue("snap")
	return t, snap, s.checkID(snap)
}

func (s *Server) checkID(ids ...string) error {
	for _, id := range ids {
		if !snapshotID.MatchString(id) {
			return s.bad("Ungültige Snapshot-Nummer", "Invalid snapshot ID")
		}
	}
	return nil
}

func (s *Server) snapshots(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, err := s.E.Target(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	return s.E.Snapshots(r.Context(), t, r.URL.Query().Get("fresh") != "")
}

func (s *Server) deleteSnapshots(_ http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	if len(in.IDs) == 0 {
		return nil, s.bad("Kein Snapshot ausgewählt", "No snapshot selected")
	}
	if err := s.checkID(in.IDs...); err != nil {
		return nil, err
	}
	return s.E.StartDelete(r.PathValue("id"), in.IDs)
}

func (s *Server) manifest(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, snap, err := s.snapshotOf(r)
	if err != nil {
		return nil, err
	}
	return s.E.Manifest(r.Context(), t, snap)
}

func (s *Server) backupPath(p string) (string, error) {
	p = path.Clean(p)
	if p != "/backup" && !strings.HasPrefix(p, "/backup/") {
		return "", s.bad("Ungültiger Pfad", "Invalid path")
	}
	return p, nil
}

func (s *Server) browse(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, snap, err := s.snapshotOf(r)
	if err != nil {
		return nil, err
	}
	p, err := s.backupPath(r.URL.Query().Get("path"))
	if err != nil {
		return nil, err
	}
	return s.E.Browse(r.Context(), t, snap, p)
}

// lateWriter sends the download headers only once restic delivers data, so
// that errors before that can still be reported properly.
type lateWriter struct {
	w     http.ResponseWriter
	name  string
	wrote bool
}

func (l *lateWriter) header() {
	if !l.wrote {
		l.wrote = true
		l.w.Header().Set("Content-Type", "application/octet-stream")
		l.w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(l.name))
	}
}

func (l *lateWriter) Write(p []byte) (int, error) {
	l.header()
	return l.w.Write(p)
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) (any, error) {
	t, snap, err := s.snapshotOf(r)
	if err != nil {
		return nil, err
	}
	p, err := s.backupPath(r.URL.Query().Get("path"))
	if err != nil {
		return nil, err
	}
	name := path.Base(p)
	if name == "content" {
		name = path.Base(path.Dir(p))
	}
	if r.URL.Query().Get("dir") != "" {
		name += ".tar"
	}
	out := &lateWriter{w: w, name: name}
	if err := s.E.Download(r.Context(), t, snap, p, out); err != nil {
		if !out.wrote {
			return nil, err
		}
		log.Printf("download %s: %v", p, err)
		panic(http.ErrAbortHandler) // the browser must see a broken download
	}
	out.header()
	return nil, nil
}

// --- restore ---

func (s *Server) restoreRequest(r *http.Request) (model.Target, engine.RestoreRequest, error) {
	var in engine.RestoreRequest
	if err := s.read(r, &in); err != nil {
		return model.Target{}, in, err
	}
	if err := s.checkID(in.Snapshot); err != nil {
		return model.Target{}, in, err
	}
	if !in.Config && !in.Images && !in.Containers && !in.Data && !in.Dumps {
		return model.Target{}, in, s.bad("Bitte auswählen, was wiederhergestellt wird", "Please select what to restore")
	}
	if err := s.checkMap(in.PathMap); err != nil {
		return model.Target{}, in, err
	}
	t, err := s.E.Target(in.Target)
	return t, in, err
}

func (s *Server) checkMap(list []engine.PathMapping) error {
	for _, m := range list {
		for _, p := range []string{m.From, m.To} {
			if !path.IsAbs(p) || path.Clean(p) == "/" || strings.Contains(p, ":") {
				return s.bad("Ordner in der Zuordnung müssen mit / beginnen", "Folders in the mapping must start with /")
			}
		}
	}
	return nil
}

func (s *Server) restorePreview(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, in, err := s.restoreRequest(r)
	if err != nil {
		return nil, err
	}
	return s.E.Preview(r.Context(), t, in)
}

func (s *Server) restore(_ http.ResponseWriter, r *http.Request) (any, error) {
	t, in, err := s.restoreRequest(r)
	if err != nil {
		return nil, err
	}
	m, err := s.E.Manifest(r.Context(), t, in.Snapshot)
	if err != nil {
		return nil, err
	}
	return s.E.StartRestore(in, m.ProjectID)
}

func (s *Server) restorePath(_ http.ResponseWriter, r *http.Request) (any, error) {
	var in struct{ Target, Snapshot, Path string }
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	if err := s.checkID(in.Snapshot); err != nil {
		return nil, err
	}
	p, err := s.backupPath(in.Path)
	if err != nil {
		return nil, err
	}
	return s.E.StartPathRestore(in.Target, in.Snapshot, p)
}

func (s *Server) fullRequest(r *http.Request) (in engine.FullRequest, err error) {
	if err := s.read(r, &in); err != nil {
		return in, err
	}
	for _, i := range in.Items {
		if err := s.checkID(i.Snapshot); err != nil {
			return in, err
		}
	}
	return in, s.checkMap(in.PathMap)
}

func (s *Server) fullPreview(_ http.ResponseWriter, r *http.Request) (any, error) {
	in, err := s.fullRequest(r)
	if err != nil {
		return nil, err
	}
	t, err := s.E.Target(in.Target)
	if err != nil {
		return nil, err
	}
	return s.E.PreviewFull(r.Context(), t, in), nil
}

func (s *Server) fullRestore(_ http.ResponseWriter, r *http.Request) (any, error) {
	in, err := s.fullRequest(r)
	if err != nil {
		return nil, err
	}
	return s.E.StartFull(in)
}

// --- runs ---

func (s *Server) runs(http.ResponseWriter, *http.Request) (any, error) {
	list, err := s.S.Runs(200)
	if err != nil {
		return nil, err
	}
	live := map[string]model.Run{}
	for _, r := range s.E.Active() {
		live[r.ID] = r
	}
	for i := range list {
		if r, ok := live[list[i].ID]; ok {
			list[i] = r
		}
	}
	return list, nil
}

func (s *Server) run(_ http.ResponseWriter, r *http.Request) (any, error) {
	run, ok, err := s.E.Run(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, &httpError{http.StatusNotFound, s.E.T("Diesen Eintrag gibt es nicht mehr", "This entry no longer exists")}
	}
	after, _ := strconv.Atoi(r.URL.Query().Get("after"))
	logs, err := s.S.Logs(run.ID, after)
	return map[string]any{"run": run, "logs": logs}, err
}

// --- settings ---

type publicSettings struct {
	model.Settings
	HasSMTPPassword bool `json:"hasSmtpPassword"`
}

func (s *Server) settings(http.ResponseWriter, *http.Request) (any, error) {
	v, err := s.S.GetSettings()
	out := publicSettings{v, v.SMTPPassword != ""}
	out.SMTPPassword = ""
	return out, err
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	old, err := s.S.GetSettings()
	if err != nil {
		return nil, err
	}
	var in model.Settings
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	if in.SMTPPassword == "" && in.SMTPHost == old.SMTPHost {
		in.SMTPPassword = old.SMTPPassword
	}
	if in.Language != "en" {
		in.Language = "de"
	}
	if !slices.Contains([]string{"never", "problems", "always"}, in.NotifyOn) {
		in.NotifyOn = "problems"
	}
	if in.WebhookURL != "" {
		if u, err := url.Parse(in.WebhookURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, s.bad("Die Webhook-Adresse muss mit http:// oder https:// beginnen", "The webhook address must start with http:// or https://")
		}
	}
	in.StopTimeout = min(max(in.StopTimeout, 5), 600)
	in.KeepRuns = min(max(in.KeepRuns, 20), 5000)
	if err := s.S.Put(store.Settings, "global", in); err != nil {
		return nil, err
	}
	s.E.SetLanguage(in.Language)
	return s.settings(w, r)
}

func (s *Server) testNotification(http.ResponseWriter, *http.Request) (any, error) {
	set, err := s.S.GetSettings()
	if err != nil {
		return nil, err
	}
	if set.WebhookURL == "" && set.SMTPHost == "" {
		return nil, s.bad("Bitte zuerst Webhook oder E-Mail eintragen und speichern", "Please enter and save a webhook or e-mail first")
	}
	r := model.Run{ID: "test", Kind: "test", Title: "Test", Status: model.StatusSuccess, CreatedAt: time.Now()}
	if err := notify.Send(set, r, s.E.Host().Name); err != nil {
		return nil, fmt.Errorf("%w", err)
	}
	return okay{true}, nil
}
