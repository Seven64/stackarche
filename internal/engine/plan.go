package engine

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Seven64/stackarche/internal/docker"
	"github.com/Seven64/stackarche/internal/model"
)

// PathMapping moves restored folders to another place.
type PathMapping struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// RestoreRequest says what to restore from one snapshot, and where to.
type RestoreRequest struct {
	Target     string        `json:"target"`
	Snapshot   string        `json:"snapshot"`
	Config     bool          `json:"config"`
	Images     bool          `json:"images"`
	Containers bool          `json:"containers"`
	Data       bool          `json:"data"`
	DataKeys   []string      `json:"dataKeys"` // empty: all
	Dumps      bool          `json:"dumps"`
	NewName    string        `json:"newName"` // empty: original place
	PathMap    []PathMapping `json:"pathMap"`
	Safety     bool          `json:"safety"`
	Start      bool          `json:"start"`
}

type planData struct {
	model.Data
	Dest string // volume name or host path
}

type planFiles struct {
	model.Files
	Dest string
}

// restorePlan is a manifest translated to the names and paths to create.
type restorePlan struct {
	project    string // project ID after the restore
	containers []planContainer
	networks   []docker.Network
	volumes    []docker.Volume
	data       []planData
	files      []planFiles
	renamed    bool
}

type planContainer struct {
	model.Container
	oldName string
	body    map[string]any            // create request
	extra   map[string]map[string]any // networks to connect after creation
	binds   []string                  // host folders the container needs
}

var (
	validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	anonymous = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// planner holds the renaming rules of one restore.
type planner struct {
	m          model.Manifest
	req        RestoreRequest
	rules      []PathMapping
	names      map[string]string // container
	volumes    map[string]string
	networks   map[string]string
	noStaticIP map[string]bool
}

func newPlanner(m model.Manifest, req RestoreRequest) *planner {
	p := &planner{m: m, req: req, names: map[string]string{}, volumes: map[string]string{}, networks: map[string]string{}, noStaticIP: map[string]bool{}}
	for _, r := range req.PathMap {
		if r.From != "" && r.To != "" {
			p.rules = append(p.rules, PathMapping{path.Clean(r.From), path.Clean(r.To)})
		}
	}
	if req.NewName != "" {
		for _, f := range m.Files {
			p.rules = append(p.rules, PathMapping{f.Dir, f.Dir + "-" + req.NewName})
		}
	}
	sort.SliceStable(p.rules, func(i, j int) bool { return len(p.rules[i].From) > len(p.rules[j].From) })
	for _, c := range m.Containers {
		p.names[c.Name] = p.rename(c.Name)
	}
	for _, v := range m.Volumes {
		p.volumes[v.Name] = p.rename(v.Name)
	}
	for _, n := range m.Networks {
		p.networks[n.Name] = n.Name
		if req.NewName != "" && m.Compose && n.Labels[labelProject] == m.Project {
			p.networks[n.Name] = p.rename(n.Name)
			p.noStaticIP[n.Name] = true
		}
	}
	return p
}

// rename gives an object the new project name.
func (p *planner) rename(name string) string {
	n := p.req.NewName
	if n == "" {
		return name
	}
	if name == p.m.Project {
		return n
	}
	for _, sep := range []string{"-", "_"} {
		if rest, ok := strings.CutPrefix(name, p.m.Project+sep); ok {
			return n + sep + rest
		}
	}
	if anonymous.MatchString(name) {
		return n + "_" + name[:12]
	}
	return n + "-" + name
}

// path maps a host path.
func (p *planner) path(s string) string {
	if s == "" || systemPath(s) {
		return s
	}
	s = path.Clean(s)
	for _, r := range p.rules {
		if s == r.From {
			return r.To
		}
		if rest, ok := strings.CutPrefix(s, strings.TrimSuffix(r.From, "/")+"/"); ok {
			return path.Join(r.To, rest)
		}
	}
	if p.req.NewName != "" {
		return s + "-" + p.req.NewName
	}
	return s
}

func (p *planner) source(kind, s string) string {
	if kind == "volume" {
		if n := p.volumes[s]; n != "" {
			return n
		}
		return s
	}
	return p.path(s)
}

func (p *planner) containerRef(s string) string {
	name, rest, _ := strings.Cut(strings.TrimPrefix(s, "/"), ":")
	if n := p.names[name]; n != "" {
		name = n
	}
	if rest != "" {
		return name + ":" + rest
	}
	return name
}

func makePlan(m model.Manifest, req RestoreRequest) (restorePlan, error) {
	p := newPlanner(m, req)
	out := restorePlan{project: m.ProjectID, renamed: req.NewName != ""}
	if out.renamed {
		kind, _, _ := strings.Cut(m.ProjectID, ":")
		out.project = kind + ":" + req.NewName
	}
	for _, d := range m.Data {
		if len(req.DataKeys) == 0 || slices.Contains(req.DataKeys, d.Key) {
			out.data = append(out.data, planData{d, p.source(d.Type, d.Source)})
		}
	}
	for _, f := range m.Files {
		out.files = append(out.files, planFiles{f, p.path(f.Dir)})
	}
	for _, v := range m.Volumes {
		v.Name = p.volumes[v.Name]
		v.Labels = p.labels(v.Labels)
		out.volumes = append(out.volumes, v)
	}
	for _, n := range m.Networks {
		if p.noStaticIP[n.Name] {
			n.IPAM = nil // the original still uses this address range
		}
		n.Name = p.networks[n.Name]
		n.Labels = p.labels(n.Labels)
		out.networks = append(out.networks, n)
	}
	for _, c := range m.Containers {
		pc, err := p.container(c)
		if err != nil {
			return out, err
		}
		out.containers = append(out.containers, pc)
	}
	return out, nil
}

func (p *planner) labels(in map[string]string) map[string]string {
	if p.req.NewName == "" || in[labelProject] != p.m.Project || !p.m.Compose {
		return in
	}
	out := map[string]string{}
	for k, v := range in {
		out[k] = v
	}
	out[labelProject] = p.req.NewName
	return out
}

func strs(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// container builds the request that creates a container again.
func (p *planner) container(c model.Container) (planContainer, error) {
	out := planContainer{Container: c, oldName: c.Name, extra: map[string]map[string]any{}}
	out.Name = p.names[c.Name]
	cfg, err := decodeObject(c.Config)
	if err != nil {
		return out, err
	}
	host, err := decodeObject(c.HostConfig)
	if err != nil {
		return out, err
	}
	fresh := p.req.NewName != ""

	short := c.ID
	if len(short) > 12 {
		short = short[:12]
	}
	if cfg["Hostname"] == short {
		delete(cfg, "Hostname")
	}
	if p.req.Images && c.SavedImage != "" {
		cfg["Image"] = c.SavedImage
	}
	if labels, ok := cfg["Labels"].(map[string]any); ok {
		if fresh && p.m.Compose {
			labels[labelProject] = p.req.NewName
		}
		if s, ok := labels[labelDir].(string); ok {
			labels[labelDir] = p.path(s)
		}
		if s, ok := labels[labelFiles].(string); ok {
			files := strings.Split(s, ",")
			for i := range files {
				files[i] = p.path(files[i])
			}
			labels[labelFiles] = strings.Join(files, ",")
		}
	}

	// Mounts. Volumes without a name are attached by their saved name.
	attached := map[string]bool{}
	var binds []string
	for _, b := range strs(host["Binds"]) {
		src, rest, _ := strings.Cut(b, ":")
		dst, _, _ := strings.Cut(rest, ":")
		attached[path.Clean(dst)] = true
		kind := "volume"
		if strings.HasPrefix(src, "/") {
			kind = "bind"
		}
		src = p.source(kind, src)
		if kind == "bind" {
			out.binds = append(out.binds, src)
		}
		binds = append(binds, src+":"+rest)
	}
	mounts, _ := host["Mounts"].([]any)
	for _, x := range mounts {
		mt, ok := x.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := mt["Type"].(string)
		dst, _ := mt["Target"].(string)
		src, _ := mt["Source"].(string)
		attached[path.Clean(dst)] = true
		if kind == "volume" && src == "" {
			for _, a := range c.Mounts {
				if a.Type == "volume" && path.Clean(a.Destination) == path.Clean(dst) {
					src = a.Name
				}
			}
		}
		if kind != "volume" && kind != "bind" {
			continue
		}
		src = p.source(kind, src)
		mt["Source"] = src
		if kind == "bind" {
			out.binds = append(out.binds, src)
		}
	}
	for _, a := range c.Mounts {
		if a.Type != "volume" || a.Name == "" || attached[path.Clean(a.Destination)] {
			continue
		}
		if len(strs(host["VolumesFrom"])) > 0 && !anonymous.MatchString(a.Name) {
			continue // comes with the other container
		}
		b := p.source("volume", a.Name) + ":" + a.Destination
		if !a.RW {
			b += ":ro"
		}
		binds = append(binds, b)
	}
	if binds != nil {
		host["Binds"] = binds
	}

	// References to other containers.
	for _, k := range []string{"NetworkMode", "PidMode", "IpcMode"} {
		if s, ok := host[k].(string); ok {
			if ref, ok := strings.CutPrefix(s, "container:"); ok {
				host[k] = "container:" + p.containerRef(ref)
			}
		}
	}
	for _, k := range []string{"VolumesFrom", "Links"} {
		if list := strs(host[k]); list != nil {
			for i := range list {
				list[i] = p.containerRef(list[i])
			}
			host[k] = list
		}
	}
	if fresh {
		delete(cfg, "MacAddress")
		freePorts(host)
	}

	// Networks. Only one can be given on creation in every Docker version.
	mode, _ := host["NetworkMode"].(string)
	if n := p.networks[mode]; n != "" {
		host["NetworkMode"] = n
	}
	first := map[string]any{}
	if !strings.HasPrefix(mode, "container:") && mode != "host" && mode != "none" {
		for _, n := range sortedKeys(c.Networks) {
			ep, err := p.endpoint(n, c.Networks[n], short)
			if err != nil {
				return out, err
			}
			if n == mode {
				first[host["NetworkMode"].(string)] = ep
			} else if n != "bridge" || (mode != "" && mode != "default" && mode != "bridge") {
				name := n
				if x := p.networks[n]; x != "" {
					name = x
				}
				out.extra[name] = ep
			}
		}
	}
	out.body = cfg
	out.body["HostConfig"] = host
	if len(first) > 0 {
		out.body["NetworkingConfig"] = map[string]any{"EndpointsConfig": first}
	}
	return out, nil
}

// freePorts lets Docker choose free ports, because the original keeps its own.
func freePorts(host map[string]any) {
	ports, _ := host["PortBindings"].(map[string]any)
	for _, v := range ports {
		list, _ := v.([]any)
		for _, b := range list {
			if m, ok := b.(map[string]any); ok {
				m["HostPort"] = ""
			}
		}
	}
}

func (p *planner) endpoint(network string, raw json.RawMessage, shortID string) (map[string]any, error) {
	in, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	var aliases []string
	for _, a := range strs(in["Aliases"]) {
		if a == shortID {
			continue
		}
		if n := p.names[a]; n != "" {
			a = n
		}
		aliases = append(aliases, a)
	}
	if aliases != nil {
		out["Aliases"] = aliases
	}
	for _, k := range []string{"Links", "DriverOpts"} {
		if in[k] != nil {
			out[k] = in[k]
		}
	}
	if in["IPAMConfig"] != nil && p.req.NewName == "" && !p.noStaticIP[network] {
		out["IPAMConfig"] = in["IPAMConfig"]
	}
	return out, nil
}
