// Package model holds the data types shared by engine, store and web server.
package model

import (
	"encoding/json"
	"time"

	"github.com/Seven64/stackarche/internal/docker"
)

// Kinds of backup targets.
const (
	TargetLocal  = "local"
	TargetUSB    = "usb"
	TargetSMB    = "smb"
	TargetWebDAV = "webdav"
	TargetSFTP   = "sftp"
)

// Target is a place backups are written to. The three secret fields never
// leave the server; see Public.
type Target struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Path      string    `json:"path"`              // host path, or path below share/URL/login
	Host      string    `json:"host,omitempty"`    // smb, sftp
	Port      int       `json:"port,omitempty"`    // smb, sftp
	Share     string    `json:"share,omitempty"`   // smb
	Domain    string    `json:"domain,omitempty"`  // smb
	URL       string    `json:"url,omitempty"`     // webdav
	User      string    `json:"user,omitempty"`    // smb, webdav, sftp
	HostKey   string    `json:"hostKey,omitempty"` // sftp, pinned on first connection
	CheckCron string    `json:"checkCron"`         // empty: no regular check
	CreatedAt time.Time `json:"createdAt"`

	LastCheckAt *time.Time `json:"lastCheckAt,omitempty"`
	LastCheckOK bool       `json:"lastCheckOk"`

	Password     string `json:"password,omitempty"`
	PrivateKey   string `json:"privateKey,omitempty"`
	RepoPassword string `json:"repoPassword,omitempty"`
}

// OnHost reports whether the target is a folder of the NAS itself.
func (t Target) OnHost() bool { return t.Type == TargetLocal || t.Type == TargetUSB }

// Public returns the target without secrets.
func (t Target) Public() Target {
	t.Password, t.PrivateKey, t.RepoPassword = "", "", ""
	return t
}

// Selection says which parts of a project are saved.
type Selection struct {
	Config        bool     `json:"config"`
	Images        bool     `json:"images"`
	Data          bool     `json:"data"`
	Dumps         bool     `json:"dumps"`
	ExcludeMounts []string `json:"excludeMounts,omitempty"`
}

// Any reports whether anything is selected.
func (s Selection) Any() bool { return s.Config || s.Images || s.Data || s.Dumps }

// How containers are treated while their data is read.
const (
	ModeLive  = "live"
	ModePause = "pause"
	ModeStop  = "stop"
)

// JobProject is one project of a job.
type JobProject struct {
	ID        string    `json:"id"`
	Selection Selection `json:"selection"`
}

// Retention is how many snapshots are kept. All zero: keep everything.
type Retention struct {
	Last    int `json:"last"`
	Daily   int `json:"daily"`
	Weekly  int `json:"weekly"`
	Monthly int `json:"monthly"`
	Yearly  int `json:"yearly"`
}

// Empty reports whether nothing would ever be deleted.
func (r Retention) Empty() bool { return r == Retention{} }

// Job is a saved backup task.
type Job struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Enabled      bool         `json:"enabled"`
	AllProjects  bool         `json:"allProjects"`
	AllSelection Selection    `json:"allSelection"`
	Projects     []JobProject `json:"projects"`
	Targets      []string     `json:"targets"`
	Cron         string       `json:"cron"` // empty: only by hand
	Mode         string       `json:"mode"`
	Retention    Retention    `json:"retention"`
	NextRun      *time.Time   `json:"nextRun,omitempty"`
}

// States of a run.
const (
	StatusQueued   = "queued"
	StatusRunning  = "running"
	StatusSuccess  = "success"
	StatusWarning  = "warning"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
)

// RunItem is the result for one project on one target.
type RunItem struct {
	Name       string `json:"name"`
	Target     string `json:"target,omitempty"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
	SnapshotID string `json:"snapshotId,omitempty"`
}

// Run is one execution of anything that takes time.
type Run struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"` // backup, restore, full-restore, check, delete
	Title      string     `json:"title"`
	JobID      string     `json:"jobId,omitempty"`
	Trigger    string     `json:"trigger"` // manual, schedule
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"createdAt"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Phase      string     `json:"phase,omitempty"`
	Percent    float64    `json:"percent"`
	BytesTotal int64      `json:"bytesTotal"`
	BytesAdded int64      `json:"bytesAdded"`
	Message    string     `json:"message,omitempty"`
	Items      []RunItem  `json:"items"`
}

// Done reports whether the run has ended.
func (r Run) Done() bool { return r.Status != StatusQueued && r.Status != StatusRunning }

// LogLine is one line of a run's log.
type LogLine struct {
	Seq   int       `json:"seq"`
	Time  time.Time `json:"time"`
	Level string    `json:"level"` // info, warn, error
	Text  string    `json:"text"`
}

// Settings are the global settings.
type Settings struct {
	Language     string `json:"language"` // de, en
	NotifyOn     string `json:"notifyOn"` // never, problems, always
	WebhookURL   string `json:"webhookUrl"`
	SMTPHost     string `json:"smtpHost"`
	SMTPPort     int    `json:"smtpPort"`
	SMTPUser     string `json:"smtpUser"`
	SMTPPassword string `json:"smtpPassword,omitempty"`
	SMTPFrom     string `json:"smtpFrom"`
	SMTPTo       string `json:"smtpTo"`
	StopTimeout  int    `json:"stopTimeout"` // seconds
	KeepRuns     int    `json:"keepRuns"`
}

// DefaultSettings returns the settings of a fresh installation.
func DefaultSettings() Settings {
	return Settings{Language: "de", NotifyOn: "problems", SMTPPort: 587, StopTimeout: 60, KeepRuns: 200}
}

// --- snapshot content ---

// ManifestVersion is the format version of Manifest.
const ManifestVersion = 1

// Manifest describes everything needed to rebuild a project from a snapshot.
type Manifest struct {
	Version    int              `json:"version"`
	CreatedAt  time.Time        `json:"createdAt"`
	Host       string           `json:"host"`
	Docker     string           `json:"docker"`
	Arch       string           `json:"arch"`
	ProjectID  string           `json:"projectId"`
	Project    string           `json:"project"`
	Compose    bool             `json:"compose"`
	Mode       string           `json:"mode"`
	Selection  Selection        `json:"selection"`
	Containers []Container      `json:"containers"`
	Networks   []docker.Network `json:"networks"`
	Volumes    []docker.Volume  `json:"volumes"`
	Data       []Data           `json:"data"`
	Files      []Files          `json:"files"`
	Dumps      []Dump           `json:"dumps"`
	Warnings   []string         `json:"warnings"`
}

// Container is a saved container. Containers are listed in start order.
type Container struct {
	ID         string                     `json:"id"`
	Name       string                     `json:"name"`
	Image      string                     `json:"image"`
	Digest     string                     `json:"digest,omitempty"`
	SavedImage string                     `json:"savedImage,omitempty"` // name inside the saved archive
	Running    bool                       `json:"running"`
	Config     json.RawMessage            `json:"config"`
	HostConfig json.RawMessage            `json:"hostConfig"`
	Networks   map[string]json.RawMessage `json:"networks"`
	Mounts     []docker.MountPoint        `json:"mounts"`
}

// Data is one saved volume, folder or file at /backup/data/<Key>/content.
type Data struct {
	Key        string   `json:"key"`
	Type       string   `json:"type"`   // volume, bind
	Source     string   `json:"source"` // volume name or host path
	File       bool     `json:"file"`
	Containers []string `json:"containers"`
}

// Files are configuration files of one folder at /backup/meta/compose/<Index>.
type Files struct {
	Index int      `json:"index"`
	Dir   string   `json:"dir"`
	Names []string `json:"names"`
}

// Dump is a database export at /backup/meta/dumps/<File>.
type Dump struct {
	Container string `json:"container"`
	Engine    string `json:"engine"` // mysql, postgres
	File      string `json:"file"`
}

// Snapshot is one entry of a target's snapshot list.
type Snapshot struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	Host      string    `json:"host"`
	ProjectID string    `json:"projectId"`
	RunID     string    `json:"runId"`
	JobID     string    `json:"jobId,omitempty"`
	Safety    bool      `json:"safety"`
	Size      int64     `json:"size"`
	Added     int64     `json:"added"`
}
