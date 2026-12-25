// Package engine saves and restores Docker projects.
package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/Seven64/stackarche/internal/docker"
	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/store"
)

// Engine runs all backup and restore work of one installation.
type Engine struct {
	D *docker.Client
	S *store.Store

	image  string // image the helper containers start from
	id     string // of this installation
	selfID string
	info   docker.Info
	lang   atomic.Value

	mu      sync.Mutex
	active  map[string]*task
	queue   chan *task
	cron    *cron.Cron
	entries map[string]cron.EntryID
	snaps   map[string]cachedSnapshots
}

type cachedSnapshots struct {
	at   time.Time
	list []model.Snapshot
}

// New connects to Docker and prepares the engine. Call Start to begin work.
func New(ctx context.Context, d *docker.Client, s *store.Store) (*Engine, error) {
	e := &Engine{
		D: d, S: s,
		active:  map[string]*task{},
		queue:   make(chan *task, 500),
		cron:    cron.New(),
		entries: map[string]cron.EntryID{},
		snaps:   map[string]cachedSnapshots{},
	}
	if ok, err := s.Get(store.Settings, "installation", &e.id); err != nil {
		return nil, err
	} else if !ok {
		e.id = NewID()
		if err := s.Put(store.Settings, "installation", e.id); err != nil {
			return nil, err
		}
	}
	set, err := s.GetSettings()
	if err != nil {
		return nil, err
	}
	e.SetLanguage(set.Language)
	if e.info, err = d.Info(ctx); err != nil {
		return nil, err
	}
	if self, err := d.InspectContainer(ctx, ownContainerID()); err == nil {
		e.selfID, e.image = self.ID, self.Image
	}
	if v := os.Getenv("STACKARCHE_IMAGE"); v != "" {
		e.image = v
	}
	if e.image == "" {
		return nil, errors.New("cannot find StackArche's own container; set STACKARCHE_IMAGE to its image name")
	}
	return e, nil
}

var containerPath = regexp.MustCompile(`/containers/([0-9a-f]{64})/`)

// ownContainerID finds the ID of the container this process runs in. It works
// with a custom hostname and with host networking.
func ownContainerID() string {
	if raw, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if m := containerPath.FindSubmatch(raw); m != nil {
			return string(m[1])
		}
	}
	h, _ := os.Hostname()
	return h
}

// SetLanguage switches the language of logs and messages.
func (e *Engine) SetLanguage(l string) { e.lang.Store(l) }

// T picks the German or English text.
func (e *Engine) T(de, en string) string {
	if l, _ := e.lang.Load().(string); l == "en" {
		return en
	}
	return de
}

func (e *Engine) errorf(de, en string, args ...any) error {
	return fmt.Errorf(e.T(de, en), args...)
}

// Host returns facts about the NAS.
func (e *Engine) Host() docker.Info { return e.info }

// NewID returns a short random ID.
func NewID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// Target loads one target with its secrets.
func (e *Engine) Target(id string) (model.Target, error) {
	var t model.Target
	ok, err := e.S.Get(store.Targets, id, &t)
	if err == nil && !ok {
		err = e.errorf("Das Backup-Ziel gibt es nicht mehr", "This backup target no longer exists")
	}
	return t, err
}
