package engine

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/store"
)

// FullItem is one project of a full restore.
type FullItem struct {
	Project  string `json:"project"`
	Snapshot string `json:"snapshot"`
}

// FullRequest restores many projects in one go.
type FullRequest struct {
	Target  string        `json:"target"`
	Items   []FullItem    `json:"items"`
	PathMap []PathMapping `json:"pathMap"`
	Safety  bool          `json:"safety"`
	Start   bool          `json:"start"`
}

func (r FullRequest) single(i FullItem) RestoreRequest {
	return RestoreRequest{
		Target: r.Target, Snapshot: i.Snapshot, Config: true, Images: true, Containers: true, Data: true,
		PathMap: r.PathMap, Safety: r.Safety, Start: r.Start,
	}
}

// LatestPerProject picks the newest regular snapshot of every project.
func LatestPerProject(list []model.Snapshot) []model.Snapshot {
	seen := map[string]bool{}
	out := []model.Snapshot{}
	for _, s := range list { // newest first
		if s.Safety || seen[s.ProjectID] {
			continue
		}
		seen[s.ProjectID] = true
		out = append(out, s)
	}
	return out
}

// PreviewFull previews every project; one failing preview does not hide others.
func (e *Engine) PreviewFull(ctx context.Context, target model.Target, req FullRequest) []Preview {
	out := []Preview{}
	for _, i := range req.Items {
		p, err := e.Preview(ctx, target, req.single(i))
		p.Project = i.Project
		if err != nil {
			p.Blocked = true
			p.Warnings = append(p.Warnings, err.Error())
			p.Items = []PreviewItem{}
		}
		out = append(out, p)
	}
	return out
}

// StartFull queues a full restore. A failing project does not stop the others.
func (e *Engine) StartFull(req FullRequest) (model.Run, error) {
	target, err := e.Target(req.Target)
	if err != nil {
		return model.Run{}, err
	}
	if len(req.Items) == 0 {
		return model.Run{}, e.errorf("Kein Projekt ausgewählt", "No project selected")
	}
	return e.submit(model.Run{Kind: "full-restore", Title: target.Name, Trigger: "manual"}, func(t *task) error {
		target, err := e.ready(t.ctx, target)
		if err != nil {
			return err
		}
		for n, i := range req.Items {
			t.info("Projekt %d von %d: %s", "Project %d of %d: %s", n+1, len(req.Items), projectName(i.Project))
			item := model.RunItem{Name: projectName(i.Project), Target: target.Name, Status: model.StatusSuccess, SnapshotID: i.Snapshot}
			err := t.restoreProject(target, req.single(i))
			if t.ctx.Err() != nil {
				return t.ctx.Err()
			}
			if err != nil {
				t.fail("%s: %v", "%s: %v", item.Name, err)
				item.Status, item.Message = model.StatusFailed, err.Error()
			}
			t.item(item)
		}
		return nil
	})
}

// --- StackArche's own settings ---

type exported struct {
	Version  int            `json:"version"`
	At       time.Time      `json:"at"`
	Settings model.Settings `json:"settings"`
	Targets  []model.Target `json:"targets"`
	Jobs     []model.Job    `json:"jobs"`
}

const (
	configTag  = "stackarche-config"
	configFile = "/stackarche-settings/settings.json"
)

// saveConfig stores jobs, targets and settings in the encrypted repository.
func (t *task) saveConfig(target model.Target) error {
	e := t.e
	x := exported{Version: 1, At: time.Now()}
	var err error
	if x.Settings, err = e.S.GetSettings(); err != nil {
		return err
	}
	if x.Targets, err = store.List[model.Target](e.S, store.Targets); err != nil {
		return err
	}
	if x.Jobs, err = store.List[model.Job](e.S, store.Jobs); err != nil {
		return err
	}
	raw, err := json.Marshal(x)
	if err != nil {
		return err
	}
	h := helper{Prepare: func(ctx context.Context, id string) error {
		return e.D.PutArchive(ctx, id, "/", tarFiles(map[string]file{configFile: {data: raw, mode: 0o600}}))
	}}
	if err := e.onTarget(t.ctx, target, h, "backup", configFile, "--tag", configTag, "--host", e.info.Name); err != nil {
		return err
	}
	_, err = e.output(t.ctx, target, "forget", "--tag", configTag, "--group-by", "", "--keep-last", "10")
	return err
}

// ImportConfig brings back jobs, targets and settings from a target. Entries
// that already exist here are kept.
func (e *Engine) ImportConfig(ctx context.Context, target model.Target) (jobs, targets int, err error) {
	raw, err := e.output(ctx, target, "dump", "--no-lock", "--tag", configTag, "latest", configFile)
	if err != nil {
		return 0, 0, err
	}
	var x exported
	if err := json.Unmarshal(raw, &x); err != nil {
		return 0, 0, err
	}
	if x.Version > 1 {
		return 0, 0, errors.New("made by a newer version of StackArche")
	}
	var t model.Target
	for _, v := range x.Targets {
		if ok, err := e.S.Get(store.Targets, v.ID, &t); err != nil {
			return jobs, targets, err
		} else if ok {
			continue
		}
		if err := e.S.Put(store.Targets, v.ID, v); err != nil {
			return jobs, targets, err
		}
		targets++
	}
	var j model.Job
	for _, v := range x.Jobs {
		if ok, err := e.S.Get(store.Jobs, v.ID, &j); err != nil {
			return jobs, targets, err
		} else if ok {
			continue
		}
		if err := e.S.Put(store.Jobs, v.ID, v); err != nil {
			return jobs, targets, err
		}
		jobs++
	}
	if err := e.S.Put(store.Settings, "global", x.Settings); err != nil {
		return jobs, targets, err
	}
	e.SetLanguage(x.Settings.Language)
	return jobs, targets, e.Reschedule()
}
