package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/notify"
	"github.com/Seven64/stackarche/internal/store"
)

// task is a queued or running piece of work.
type task struct {
	e      *Engine
	ctx    context.Context
	cancel context.CancelFunc
	fn     func(*task) error

	mu       sync.Mutex
	run      model.Run
	seq      int
	warnings int
	saved    time.Time
}

func (t *task) log(level, text string) {
	t.mu.Lock()
	t.seq++
	l := model.LogLine{Seq: t.seq, Time: time.Now(), Level: level, Text: text}
	t.mu.Unlock()
	if err := t.e.S.AddLog(t.run.ID, l); err != nil {
		log.Printf("save log line: %v", err)
	}
}

func (t *task) info(de, en string, args ...any) { t.log("info", fmt.Sprintf(t.e.T(de, en), args...)) }

func (t *task) warn(de, en string, args ...any) string {
	s := fmt.Sprintf(t.e.T(de, en), args...)
	t.mu.Lock()
	t.warnings++
	t.mu.Unlock()
	t.log("warn", s)
	return s
}

func (t *task) fail(de, en string, args ...any) {
	t.mu.Lock()
	t.warnings++
	t.mu.Unlock()
	t.log("error", fmt.Sprintf(t.e.T(de, en), args...))
}

// phase names the current step; format is already translated.
func (t *task) phase(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	t.mu.Lock()
	t.run.Phase, t.run.Percent = s, 0
	t.mu.Unlock()
	t.log("info", s)
	t.save(true)
}

func (t *task) progress(p float64) {
	t.mu.Lock()
	t.run.Percent = p
	t.mu.Unlock()
	t.save(false)
}

func (t *task) item(i model.RunItem) {
	t.mu.Lock()
	t.run.Items = append(t.run.Items, i)
	t.mu.Unlock()
	t.save(true)
}

func (t *task) addBytes(total, added int64) {
	t.mu.Lock()
	t.run.BytesTotal += total
	t.run.BytesAdded += added
	t.mu.Unlock()
}

func (t *task) snapshot() model.Run {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.run
	r.Items = append([]model.RunItem{}, t.run.Items...)
	return r
}

func (t *task) save(now bool) {
	t.mu.Lock()
	due := now || time.Since(t.saved) > 2*time.Second
	if due {
		t.saved = time.Now()
	}
	t.mu.Unlock()
	if due {
		if err := t.e.S.SaveRun(t.snapshot()); err != nil {
			log.Printf("save run: %v", err)
		}
	}
}

// submit queues work. All work runs one after another, so two tasks never
// stop the same container or lock the same repository.
func (e *Engine) submit(r model.Run, fn func(*task) error) (model.Run, error) {
	r.ID, r.Status, r.CreatedAt, r.Items = NewID(), model.StatusQueued, time.Now(), []model.RunItem{}
	ctx, cancel := context.WithCancel(context.Background())
	t := &task{e: e, ctx: ctx, cancel: cancel, fn: fn, run: r}
	e.mu.Lock()
	for _, a := range e.active {
		if r.JobID != "" && a.run.JobID == r.JobID {
			e.mu.Unlock()
			cancel()
			return r, e.errorf("Diese Aufgabe läuft schon oder wartet", "This job is already running or waiting")
		}
	}
	e.active[r.ID] = t
	e.mu.Unlock()
	t.save(true)
	select {
	case e.queue <- t:
		return r, nil
	default:
		e.finish(t, errors.New("queue is full"))
		return r, errors.New("queue is full")
	}
}

func (e *Engine) work(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-e.queue:
			now := time.Now()
			t.mu.Lock()
			t.run.StartedAt, t.run.Status = &now, model.StatusRunning
			t.mu.Unlock()
			err := t.ctx.Err()
			if err == nil {
				t.save(true)
				err = safely(t)
			}
			e.finish(t, err)
		}
	}
}

func safely(t *task) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return t.fn(t)
}

func (e *Engine) finish(t *task, err error) {
	now := time.Now()
	canceled := t.ctx.Err() != nil
	if err != nil && !canceled {
		t.log("error", err.Error())
	}
	t.mu.Lock()
	r := &t.run
	r.FinishedAt, r.Phase, r.Percent = &now, "", 1
	bad := 0
	for _, i := range r.Items {
		if i.Status == model.StatusFailed {
			bad++
		}
	}
	switch {
	case canceled:
		r.Status, r.Message = model.StatusCanceled, e.T("Abgebrochen", "Canceled")
	case err != nil:
		r.Status, r.Message = model.StatusFailed, err.Error()
	case bad > 0 && bad == len(r.Items):
		r.Status = model.StatusFailed
	case bad > 0 || t.warnings > 0:
		r.Status = model.StatusWarning
	default:
		r.Status = model.StatusSuccess
	}
	t.mu.Unlock()
	t.save(true)
	t.cancel()
	e.mu.Lock()
	delete(e.active, t.run.ID)
	e.mu.Unlock()

	set, err := e.S.GetSettings()
	if err != nil {
		log.Printf("settings: %v", err)
		return
	}
	if set.KeepRuns > 0 {
		if err := e.S.PruneRuns(set.KeepRuns); err != nil {
			log.Printf("prune runs: %v", err)
		}
	}
	run := t.snapshot()
	if notify.Wanted(set, run) {
		go func() {
			if err := notify.Send(set, run, e.info.Name); err != nil {
				log.Printf("notification: %v", err)
				_ = e.S.AddLog(run.ID, model.LogLine{Seq: 1 << 20, Time: time.Now(), Level: "warn",
					Text: e.T("Meldung konnte nicht verschickt werden: ", "Notification could not be sent: ") + err.Error()})
			}
		}()
	}
}

// Cancel stops a queued or running task.
func (e *Engine) Cancel(id string) bool {
	e.mu.Lock()
	t := e.active[id]
	e.mu.Unlock()
	if t == nil {
		return false
	}
	t.cancel()
	return true
}

// Run returns the live state of a run.
func (e *Engine) Run(id string) (model.Run, bool, error) {
	e.mu.Lock()
	t := e.active[id]
	e.mu.Unlock()
	if t != nil {
		return t.snapshot(), true, nil
	}
	return e.S.Run(id)
}

// Active lists queued and running work, oldest first.
func (e *Engine) Active() []model.Run {
	e.mu.Lock()
	out := make([]model.Run, 0, len(e.active))
	for _, t := range e.active {
		out = append(out, t.snapshot())
	}
	e.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// Start repairs what a crash left behind and begins to work.
func (e *Engine) Start(ctx context.Context) error {
	runs, err := e.S.Runs(1000)
	if err != nil {
		return err
	}
	for _, r := range runs {
		if !r.Done() {
			now := time.Now()
			r.Status, r.FinishedAt, r.Phase = model.StatusFailed, &now, ""
			r.Message = e.T("StackArche wurde währenddessen beendet", "StackArche was stopped in the meantime")
			if err := e.S.SaveRun(r); err != nil {
				return err
			}
		}
	}
	list, err := e.D.ListContainers(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.Labels[helperLabel] == e.id {
			if c.State == "running" {
				_ = e.D.StopContainer(ctx, c.ID, 20) // lets restic remove its lock
			}
			e.removeHelper(c.ID)
		}
	}
	if err := e.recoverUndo(ctx); err != nil {
		log.Printf("bring back containers: %v", err)
	}
	notes, err := store.List[restartNote](e.S, store.Restart)
	if err != nil {
		return err
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].Order < notes[j].Order })
	for _, n := range notes {
		log.Printf("starting %s, which was halted for a backup", n.Name)
		if err := e.bringBack(ctx, n); err != nil {
			log.Printf("start %s: %v", n.Name, err)
		}
	}
	if err := e.Reschedule(); err != nil {
		return err
	}
	e.cron.Start()
	go e.work(ctx)
	return nil
}

// Shutdown cancels running work and waits until containers are back.
func (e *Engine) Shutdown(limit time.Duration) {
	<-e.cron.Stop().Done()
	for _, r := range e.Active() {
		e.Cancel(r.ID)
	}
	end := time.Now().Add(limit)
	for len(e.Active()) > 0 && time.Now().Before(end) {
		time.Sleep(100 * time.Millisecond)
	}
}

// ParseCron checks a schedule with five fields.
func ParseCron(s string) (cron.Schedule, error) { return cron.ParseStandard(s) }

// Reschedule reads all schedules again.
func (e *Engine) Reschedule() error {
	jobs, err := store.List[model.Job](e.S, store.Jobs)
	if err != nil {
		return err
	}
	targets, err := store.List[model.Target](e.S, store.Targets)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for k, id := range e.entries {
		e.cron.Remove(id)
		delete(e.entries, k)
	}
	add := func(key, spec string, fn func() error) {
		id, err := e.cron.AddFunc(spec, func() {
			if err := fn(); err != nil {
				log.Printf("scheduled %s: %v", key, err)
			}
		})
		if err != nil {
			log.Printf("schedule %q: %v", spec, err)
			return
		}
		e.entries[key] = id
	}
	for _, j := range jobs {
		if j.Enabled && j.Cron != "" {
			add("job:"+j.ID, j.Cron, func() error { _, err := e.StartJob(j.ID, "schedule"); return err })
		}
	}
	for _, t := range targets {
		if t.CheckCron != "" {
			add("check:"+t.ID, t.CheckCron, func() error { _, err := e.StartCheck(t.ID, "schedule"); return err })
		}
	}
	return nil
}

// NextRun returns when a job runs next.
func (e *Engine) NextRun(job string) *time.Time {
	e.mu.Lock()
	id, ok := e.entries["job:"+job]
	e.mu.Unlock()
	if !ok {
		return nil
	}
	n := e.cron.Entry(id).Next
	if n.IsZero() {
		if s := e.cron.Entry(id).Schedule; s != nil {
			n = s.Next(time.Now())
		}
	}
	return &n
}

// StartJob queues a saved job.
func (e *Engine) StartJob(id, trigger string) (model.Run, error) {
	var j model.Job
	if ok, err := e.S.Get(store.Jobs, id, &j); err != nil {
		return model.Run{}, err
	} else if !ok {
		return model.Run{}, e.errorf("Diese Aufgabe gibt es nicht mehr", "This job no longer exists")
	}
	return e.startBackup(j, trigger)
}

// StartOnce queues a backup that is not saved as a job.
func (e *Engine) StartOnce(j model.Job) (model.Run, error) {
	j.ID, j.Retention = "", model.Retention{}
	return e.startBackup(j, "manual")
}

func (e *Engine) startBackup(j model.Job, trigger string) (model.Run, error) {
	return e.submit(model.Run{Kind: "backup", Title: j.Name, JobID: j.ID, Trigger: trigger}, func(t *task) error { return t.backup(j) })
}

// backup runs a job: every project to every reachable target.
func (t *task) backup(j model.Job) error {
	e := t.e
	var targets []model.Target
	var problems []error
	t.phase("%s", e.T("Prüfe Backup-Ziele", "Checking backup targets"))
	for _, id := range j.Targets {
		target, err := e.Target(id)
		if err == nil {
			target, err = e.ready(t.ctx, target)
		}
		if t.ctx.Err() != nil {
			return t.ctx.Err()
		}
		if err != nil {
			name := target.Name
			if name == "" {
				name = id
			}
			t.fail("Ziel %s: %v", "Target %s: %v", name, err)
			problems = append(problems, fmt.Errorf("%s: %w", name, err))
			continue
		}
		targets = append(targets, target)
	}
	if len(targets) == 0 {
		if len(problems) == 0 {
			return e.errorf("Kein Backup-Ziel ausgewählt", "No backup target selected")
		}
		return errors.Join(problems...)
	}
	projects := j.Projects
	if j.AllProjects {
		all, err := e.Projects(t.ctx)
		if err != nil {
			return err
		}
		projects = nil
		for _, p := range all {
			projects = append(projects, model.JobProject{ID: p.ID, Selection: j.AllSelection})
		}
	}
	if len(projects) == 0 {
		return e.errorf("Kein Projekt ausgewählt", "No project selected")
	}
	for _, p := range projects {
		err := t.backupProject(backupRequest{project: p.ID, selection: p.Selection, mode: j.Mode, targets: targets, jobID: j.ID, retention: j.Retention})
		if t.ctx.Err() != nil {
			return t.ctx.Err()
		}
		if err != nil {
			t.fail("%s: %v", "%s: %v", projectName(p.ID), err)
			t.item(model.RunItem{Name: projectName(p.ID), Status: model.StatusFailed, Message: err.Error()})
		}
	}
	t.phase("%s", e.T("Sichere StackArche-Einstellungen", "Saving StackArche settings"))
	for _, target := range targets {
		if err := t.saveConfig(target); err != nil {
			if t.ctx.Err() != nil {
				return t.ctx.Err()
			}
			t.warn("Einstellungen konnten nicht auf %s gesichert werden: %v", "Settings could not be saved to %s: %v", target.Name, err)
		}
	}
	return nil
}

// StartCheck queues an integrity check of a target.
func (e *Engine) StartCheck(id, trigger string) (model.Run, error) {
	target, err := e.Target(id)
	if err != nil {
		return model.Run{}, err
	}
	return e.submit(model.Run{Kind: "check", Title: target.Name, Trigger: trigger}, func(t *task) error {
		target, err := e.ready(t.ctx, target)
		if err != nil {
			return err
		}
		t.phase(e.T("Prüfe %s", "Checking %s"), target.Name)
		h := helper{Stdout: &lineWriter{fn: func(l []byte) {
			if s := strings.TrimSpace(string(l)); !strings.HasPrefix(s, "[") {
				t.log("info", s)
			}
		}}}
		err = e.onTarget(t.ctx, target, h, "check", "--read-data-subset", "5%")
		if t.ctx.Err() != nil {
			return t.ctx.Err()
		}
		var saved model.Target
		if ok, e2 := e.S.Get(store.Targets, id, &saved); e2 == nil && ok {
			now := time.Now()
			saved.LastCheckAt, saved.LastCheckOK = &now, err == nil
			_ = e.S.Put(store.Targets, id, saved)
		}
		return err
	})
}

// StartDelete queues the removal of snapshots.
func (e *Engine) StartDelete(id string, snapshots []string) (model.Run, error) {
	target, err := e.Target(id)
	if err != nil {
		return model.Run{}, err
	}
	return e.submit(model.Run{Kind: "delete", Title: target.Name, Trigger: "manual"}, func(t *task) error {
		target, err := e.ready(t.ctx, target)
		if err != nil {
			return err
		}
		t.phase(e.T("Lösche %d Snapshots", "Deleting %d snapshots"), len(snapshots))
		defer e.forgetSnapshots(target.ID)
		_, err = e.output(t.ctx, target, append([]string{"forget", "--prune"}, snapshots...)...)
		return err
	})
}
