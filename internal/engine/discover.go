package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/Seven64/stackarche/internal/docker"
)

const (
	labelProject = "com.docker.compose.project"
	labelDir     = "com.docker.compose.project.working_dir"
	labelFiles   = "com.docker.compose.project.config_files"
	labelDepends = "com.docker.compose.depends_on"
	labelService = "com.docker.compose.service"
	labelOneoff  = "com.docker.compose.oneoff"
)

// Project is a compose project or a single container.
type Project struct {
	ID         string             `json:"id"`
	Name       string             `json:"name"`
	Compose    bool               `json:"compose"`
	Containers []ProjectContainer `json:"containers"`
	Mounts     []ProjectMount     `json:"mounts"`
}

// ProjectContainer is one container of a project.
type ProjectContainer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Image    string `json:"image"`
	State    string `json:"state"`
	Status   string `json:"status"`
	Database string `json:"database,omitempty"`
}

// ProjectMount is one volume or folder of a project.
type ProjectMount struct {
	Key        string   `json:"key"`
	Type       string   `json:"type"`
	Source     string   `json:"source"`
	Containers []string `json:"containers"`
	System     bool     `json:"system"` // part of the NAS itself, never saved
}

var unsafeKey = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

// mountKey names the folder of a mount inside a snapshot.
func mountKey(m docker.MountPoint) string {
	if m.Type == "volume" {
		return "vol-" + unsafeKey.ReplaceAllString(m.Name, "_")
	}
	sum := sha256.Sum256([]byte(m.Source))
	return "dir-" + unsafeKey.ReplaceAllString(path.Base(m.Source), "_") + "-" + hex.EncodeToString(sum[:4])
}

func mountSource(m docker.MountPoint) string {
	if m.Type == "volume" {
		return m.Name
	}
	return m.Source
}

// systemPath reports paths that belong to the NAS and not to a project.
func systemPath(p string) bool {
	p = path.Clean(p)
	if p == "/" || p == "/share" || strings.HasSuffix(p, ".sock") {
		return true
	}
	for _, s := range []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/var/lib/docker", "/lib/modules", "/etc/localtime", "/etc/timezone", "/etc/hosts", "/etc/resolv.conf", "/etc/machine-id"} {
		if p == s || strings.HasPrefix(p, s+"/") {
			return true
		}
	}
	return false
}

// Projects lists everything that can be saved. StackArche itself and its
// helpers are left out, so it can never stop itself.
func (e *Engine) Projects(ctx context.Context) ([]Project, error) {
	list, err := e.D.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	return group(list, e.selfID), nil
}

func group(list []docker.ContainerSummary, selfID string) []Project {
	byID := map[string]*Project{}
	for _, c := range list {
		if c.ID == selfID || c.Labels[helperLabel] != "" || strings.EqualFold(c.Labels[labelOneoff], "true") {
			continue
		}
		name := c.Labels[labelProject]
		id := "compose:" + name
		if name == "" {
			name = c.Name()
			id = "container:" + name
		}
		p := byID[id]
		if p == nil {
			p = &Project{ID: id, Name: name, Compose: c.Labels[labelProject] != ""}
			byID[id] = p
		}
		p.Containers = append(p.Containers, ProjectContainer{
			ID: c.ID, Name: c.Name(), Image: c.Image, State: c.State, Status: c.Status, Database: databaseOf(c.Image),
		})
		for _, m := range c.Mounts {
			if m.Type != "volume" && m.Type != "bind" {
				continue
			}
			addMount(p, m, c.Name())
		}
	}
	out := make([]Project, 0, len(byID))
	for _, p := range byID {
		sort.Slice(p.Containers, func(i, j int) bool { return p.Containers[i].Name < p.Containers[j].Name })
		sort.Slice(p.Mounts, func(i, j int) bool { return p.Mounts[i].Key < p.Mounts[j].Key })
		if p.Mounts == nil {
			p.Mounts = []ProjectMount{}
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func addMount(p *Project, m docker.MountPoint, container string) {
	key := mountKey(m)
	for i := range p.Mounts {
		if p.Mounts[i].Key == key {
			p.Mounts[i].Containers = append(p.Mounts[i].Containers, container)
			return
		}
	}
	p.Mounts = append(p.Mounts, ProjectMount{
		Key: key, Type: m.Type, Source: mountSource(m), Containers: []string{container},
		System: m.Type == "bind" && systemPath(m.Source),
	})
}

// Project returns one project by ID.
func (e *Engine) Project(ctx context.Context, id string) (Project, bool, error) {
	all, err := e.Projects(ctx)
	if err != nil {
		return Project{}, false, err
	}
	for _, p := range all {
		if p.ID == id {
			return p, true, nil
		}
	}
	return Project{}, false, nil
}

// projectName strips the kind from a project ID.
func projectName(id string) string {
	_, name, _ := strings.Cut(id, ":")
	return name
}

type basicConfig struct {
	Image    string            `json:"Image"`
	Hostname string            `json:"Hostname"`
	Env      []string          `json:"Env"`
	Labels   map[string]string `json:"Labels"`
}

type basicHost struct {
	NetworkMode string   `json:"NetworkMode"`
	Links       []string `json:"Links"`
	VolumesFrom []string `json:"VolumesFrom"`
}

func decodeBasics(c *docker.Container) (cfg basicConfig, host basicHost) {
	_ = json.Unmarshal(c.Config, &cfg)
	_ = json.Unmarshal(c.HostConfig, &host)
	return cfg, host
}

// startOrder sorts containers so that each one follows what it depends on.
func startOrder(list []*docker.Container) []*docker.Container {
	byName := map[string]*docker.Container{}
	for _, c := range list {
		cfg, _ := decodeBasics(c)
		byName[c.ID], byName[c.Name] = c, c
		if s := cfg.Labels[labelService]; s != "" {
			byName["service:"+s] = c
		}
	}
	deps := func(c *docker.Container) []*docker.Container {
		cfg, host := decodeBasics(c)
		var names []string
		for _, d := range strings.Split(cfg.Labels[labelDepends], ",") {
			if s, _, _ := strings.Cut(d, ":"); s != "" {
				names = append(names, "service:"+s)
			}
		}
		if n, ok := strings.CutPrefix(host.NetworkMode, "container:"); ok {
			names = append(names, n)
		}
		for _, l := range host.Links {
			n, _, _ := strings.Cut(l, ":")
			names = append(names, strings.TrimPrefix(n, "/"))
		}
		for _, v := range host.VolumesFrom {
			n, _, _ := strings.Cut(v, ":")
			names = append(names, n)
		}
		var out []*docker.Container
		for _, n := range names {
			if d := byName[n]; d != nil && d != c {
				out = append(out, d)
			}
		}
		return out
	}
	sorted := append([]*docker.Container(nil), list...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	var out []*docker.Container
	seen := map[string]bool{}
	var visit func(c *docker.Container)
	visit = func(c *docker.Container) {
		if seen[c.ID] {
			return // done, or a cycle
		}
		seen[c.ID] = true
		for _, d := range deps(c) {
			visit(d)
		}
		out = append(out, c)
	}
	for _, c := range sorted {
		visit(c)
	}
	return out
}
