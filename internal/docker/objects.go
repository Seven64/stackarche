package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// MountPoint is one entry of a container's mount list.
type MountPoint struct {
	Type        string `json:"Type"`
	Name        string `json:"Name,omitempty"`
	Source      string `json:"Source"`
	Destination string `json:"Destination"`
	RW          bool   `json:"RW"`
}

// ContainerSummary is one row of the container list.
type ContainerSummary struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	Labels  map[string]string `json:"Labels"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
	Mounts  []MountPoint      `json:"Mounts"`
}

// Name returns the container name without the leading slash.
func (c ContainerSummary) Name() string {
	for _, n := range c.Names {
		n = strings.TrimPrefix(n, "/")
		if !strings.Contains(n, "/") { // skip legacy link aliases
			return n
		}
	}
	if len(c.ID) > 12 {
		return c.ID[:12]
	}
	return c.ID
}

// Container is the part of an inspect answer StackArche needs. Config and
// HostConfig stay raw.
type Container struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"`
	State struct {
		Status  string `json:"Status"`
		Running bool   `json:"Running"`
		Paused  bool   `json:"Paused"`
		Health  *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config          json.RawMessage `json:"Config"`
	HostConfig      json.RawMessage `json:"HostConfig"`
	Mounts          []MountPoint    `json:"Mounts"`
	NetworkSettings struct {
		Networks map[string]json.RawMessage `json:"Networks"`
	} `json:"NetworkSettings"`
}

// Network is a network as inspected and as sent to create it again.
type Network struct {
	ID         string            `json:"Id,omitempty"`
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	Internal   bool              `json:"Internal"`
	Attachable bool              `json:"Attachable"`
	EnableIPv6 bool              `json:"EnableIPv6"`
	IPAM       json.RawMessage   `json:"IPAM,omitempty"`
	Options    map[string]string `json:"Options"`
	Labels     map[string]string `json:"Labels"`
}

// Volume is a volume as inspected.
type Volume struct {
	Name    string            `json:"Name"`
	Driver  string            `json:"Driver"`
	Options map[string]string `json:"Options"`
	Labels  map[string]string `json:"Labels"`
}

// Image is the part of an image inspect StackArche needs.
type Image struct {
	ID          string   `json:"Id"`
	RepoTags    []string `json:"RepoTags"`
	RepoDigests []string `json:"RepoDigests"`
	Size        int64    `json:"Size"`
}

// Info describes the engine's host.
type Info struct {
	Name          string `json:"Name"`
	ServerVersion string `json:"ServerVersion"`
	Architecture  string `json:"Architecture"`
	OS            string `json:"OperatingSystem"`
}

// PathStat describes a path inside a container.
type PathStat struct {
	Name string      `json:"name"`
	Size int64       `json:"size"`
	Mode os.FileMode `json:"mode"`
}

func esc(s string) string { return url.PathEscape(s) }

func (c *Client) Info(ctx context.Context) (Info, error) {
	var i Info
	return i, c.call(ctx, http.MethodGet, "/info", nil, nil, &i)
}

// --- containers ---

func (c *Client) ListContainers(ctx context.Context) ([]ContainerSummary, error) {
	var out []ContainerSummary
	return out, c.call(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &out)
}

func (c *Client) InspectContainer(ctx context.Context, id string) (*Container, error) {
	var out Container
	if err := c.call(ctx, http.MethodGet, "/containers/"+esc(id)+"/json", nil, nil, &out); err != nil {
		return nil, err
	}
	out.Name = strings.TrimPrefix(out.Name, "/")
	return &out, nil
}

func (c *Client) CreateContainer(ctx context.Context, name string, body any) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := c.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, body, &out)
	return out.ID, err
}

func (c *Client) post(ctx context.Context, path string, q url.Values) error {
	return c.call(ctx, http.MethodPost, path, q, nil, nil)
}

func (c *Client) StartContainer(ctx context.Context, id string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/start", nil)
}

func (c *Client) StopContainer(ctx context.Context, id string, seconds int) error {
	return c.post(ctx, "/containers/"+esc(id)+"/stop", url.Values{"t": {strconv.Itoa(seconds)}})
}

func (c *Client) PauseContainer(ctx context.Context, id string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/pause", nil)
}

func (c *Client) UnpauseContainer(ctx context.Context, id string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/unpause", nil)
}

func (c *Client) RenameContainer(ctx context.Context, id, name string) error {
	return c.post(ctx, "/containers/"+esc(id)+"/rename", url.Values{"name": {name}})
}

func (c *Client) RemoveContainer(ctx context.Context, id string, anonymousVolumes bool) error {
	q := url.Values{"force": {"1"}}
	if anonymousVolumes {
		q.Set("v", "1")
	}
	return c.call(ctx, http.MethodDelete, "/containers/"+esc(id), q, nil, nil)
}

// WaitContainer blocks until the container stops and returns its exit code.
func (c *Client) WaitContainer(ctx context.Context, id string) (int, error) {
	var out struct {
		StatusCode int
		Error      *struct{ Message string }
	}
	if err := c.call(ctx, http.MethodPost, "/containers/"+esc(id)+"/wait", nil, nil, &out); err != nil {
		return -1, err
	}
	if out.Error != nil && out.Error.Message != "" {
		return out.StatusCode, errors.New(out.Error.Message)
	}
	return out.StatusCode, nil
}

// HasChanges reports whether files in the container differ from its image.
func (c *Client) HasChanges(ctx context.Context, id string) (bool, error) {
	var out []struct{ Path string }
	err := c.call(ctx, http.MethodGet, "/containers/"+esc(id)+"/changes", nil, nil, &out)
	return len(out) > 0, err
}

// Commit stores the container's current files as an image.
func (c *Client) Commit(ctx context.Context, id, repo, tag string) error {
	q := url.Values{"container": {id}, "repo": {repo}, "tag": {tag}, "pause": {"1"}}
	return c.call(ctx, http.MethodPost, "/commit", q, struct{}{}, nil)
}

// AttachOutput returns the multiplexed output of a container. Call it before
// StartContainer so that nothing is missed.
func (c *Client) AttachOutput(ctx context.Context, id string) (io.ReadCloser, error) {
	q := url.Values{"stream": {"1"}, "stdout": {"1"}, "stderr": {"1"}}
	res, err := c.request(ctx, http.MethodPost, "/containers/"+esc(id)+"/attach", q, nil, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// PutArchive extracts a tar stream into a directory of a container.
func (c *Client) PutArchive(ctx context.Context, id, dir string, tar io.Reader) error {
	res, err := c.request(ctx, http.MethodPut, "/containers/"+esc(id)+"/archive", url.Values{"path": {dir}}, tar, "application/x-tar")
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// GetArchive returns a path of a container as tar stream.
func (c *Client) GetArchive(ctx context.Context, id, path string) (io.ReadCloser, error) {
	res, err := c.request(ctx, http.MethodGet, "/containers/"+esc(id)+"/archive", url.Values{"path": {path}}, nil, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// StatPath describes a path inside a container, which need not be running.
func (c *Client) StatPath(ctx context.Context, id, path string) (PathStat, error) {
	var st PathStat
	res, err := c.request(ctx, http.MethodHead, "/containers/"+esc(id)+"/archive", url.Values{"path": {path}}, nil, "")
	if err != nil {
		return st, err
	}
	defer res.Body.Close()
	raw, err := base64.StdEncoding.DecodeString(res.Header.Get("X-Docker-Container-Path-Stat"))
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(raw, &st)
}

// Exec runs a command in a running container, writes stdout to out and
// returns the exit code and the end of stderr.
func (c *Client) Exec(ctx context.Context, id string, cmd, env []string, out io.Writer) (int, string, error) {
	var created struct {
		ID string `json:"Id"`
	}
	in := map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": cmd, "Env": env}
	if err := c.call(ctx, http.MethodPost, "/containers/"+esc(id)+"/exec", nil, in, &created); err != nil {
		return -1, "", err
	}
	res, err := c.request(ctx, http.MethodPost, "/exec/"+esc(created.ID)+"/start", nil, strings.NewReader(`{"Detach":false,"Tty":false}`), "application/json")
	if err != nil {
		return -1, "", err
	}
	defer res.Body.Close()
	tail := &Tail{Max: 8 << 10}
	if err := Demux(res.Body, out, tail); err != nil {
		return -1, tail.String(), err
	}
	var st struct {
		ExitCode int
		Running  bool
	}
	if err := c.call(ctx, http.MethodGet, "/exec/"+esc(created.ID)+"/json", nil, nil, &st); err != nil {
		return -1, tail.String(), err
	}
	return st.ExitCode, tail.String(), nil
}

// --- networks and volumes ---

func (c *Client) InspectNetwork(ctx context.Context, name string) (*Network, error) {
	var out Network
	if err := c.call(ctx, http.MethodGet, "/networks/"+esc(name), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateNetwork(ctx context.Context, n Network) error {
	n.ID = ""
	return c.call(ctx, http.MethodPost, "/networks/create", nil, n, nil)
}

func (c *Client) ConnectNetwork(ctx context.Context, network, container string, endpoint any) error {
	return c.call(ctx, http.MethodPost, "/networks/"+esc(network)+"/connect", nil,
		map[string]any{"Container": container, "EndpointConfig": endpoint}, nil)
}

func (c *Client) InspectVolume(ctx context.Context, name string) (*Volume, error) {
	var out Volume
	if err := c.call(ctx, http.MethodGet, "/volumes/"+esc(name), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) CreateVolume(ctx context.Context, v Volume) error {
	return c.call(ctx, http.MethodPost, "/volumes/create", nil,
		map[string]any{"Name": v.Name, "Driver": v.Driver, "DriverOpts": v.Options, "Labels": v.Labels}, nil)
}

// --- images ---

func (c *Client) InspectImage(ctx context.Context, ref string) (*Image, error) {
	var out Image
	if err := c.call(ctx, http.MethodGet, "/images/"+esc(ref)+"/json", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) TagImage(ctx context.Context, ref, repo, tag string) error {
	return c.post(ctx, "/images/"+esc(ref)+"/tag", url.Values{"repo": {repo}, "tag": {tag}})
}

func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	return c.call(ctx, http.MethodDelete, "/images/"+esc(ref), nil, nil, nil)
}

// SaveImages streams images as one tar archive.
func (c *Client) SaveImages(ctx context.Context, refs []string) (io.ReadCloser, error) {
	res, err := c.request(ctx, http.MethodGet, "/images/get", url.Values{"names": refs}, nil, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// progress reads an engine progress stream and returns the first error in it.
func progress(r io.Reader) error {
	d := json.NewDecoder(r)
	for {
		var m struct {
			Error string `json:"error"`
		}
		if err := d.Decode(&m); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
	}
}

func (c *Client) LoadImages(ctx context.Context, tar io.Reader) error {
	res, err := c.request(ctx, http.MethodPost, "/images/load", url.Values{"quiet": {"1"}}, tar, "application/x-tar")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return progress(res.Body)
}

// PullImage downloads an image from its registry.
func (c *Client) PullImage(ctx context.Context, ref string) error {
	if strings.HasPrefix(ref, "sha256:") {
		return fmt.Errorf("image %s has no name to download it by", ref)
	}
	q := url.Values{"fromImage": {ref}}
	if !strings.Contains(ref, "@") {
		if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
			q = url.Values{"fromImage": {ref[:i]}, "tag": {ref[i+1:]}}
		} else {
			q.Set("tag", "latest")
		}
	}
	res, err := c.request(ctx, http.MethodPost, "/images/create", q, nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return progress(res.Body)
}
