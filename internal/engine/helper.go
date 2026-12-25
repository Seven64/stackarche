package engine

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/Seven64/stackarche/internal/docker"
)

const (
	helperLabel = "io.stackarche.helper-of" // value: ID of the installation
	cacheVolume = "stackarche-cache"
	secretDir   = "/run/stackarche"
)

type mount struct {
	Type     string `json:"Type"` // bind, volume
	Source   string `json:"Source"`
	Target   string `json:"Target"`
	ReadOnly bool   `json:"ReadOnly"`
}

// helper describes a short-lived container that sees only the folders it needs.
type helper struct {
	Entrypoint []string
	Cmd        []string
	Env        []string
	Mounts     []mount           // the source must exist
	Binds      []string          // the source is created when missing
	Files      map[string][]byte // secrets, copied in before the start
	Prepare    func(ctx context.Context, id string) error
	Finish     func(ctx context.Context, id string) error // after exit code 0
	Stdout     io.Writer
}

// exitError is returned when a helper ends with a code other than 0.
type exitError struct {
	Code   int
	Stderr string
}

func (e *exitError) Error() string {
	if msg := lastMessage(e.Stderr); msg != "" {
		return msg
	}
	return fmt.Sprintf("exit code %d", e.Code)
}

func (e *Engine) createHelper(ctx context.Context, h helper) (string, error) {
	body := map[string]any{
		"Image": e.image, "Entrypoint": h.Entrypoint, "Cmd": h.Cmd, "Env": h.Env,
		"User": "0:0", "StopSignal": "SIGINT",
		"Labels":      map[string]string{helperLabel: e.id},
		"Healthcheck": map[string]any{"Test": []string{"NONE"}},
		"HostConfig": map[string]any{
			"Mounts": h.Mounts, "Binds": h.Binds, "NetworkMode": "bridge",
			"LogConfig":   map[string]any{"Type": "none"},
			"SecurityOpt": []string{"label=disable"},
		},
	}
	id, err := e.D.CreateContainer(ctx, "stackarche-helper-"+NewID(), body)
	if err != nil {
		return "", err
	}
	if len(h.Files) > 0 {
		secret := map[string]file{}
		for name, data := range h.Files {
			secret[name] = file{data: data, mode: 0o600}
		}
		if err := e.D.PutArchive(ctx, id, "/", tarFiles(secret)); err != nil {
			e.removeHelper(id)
			return "", err
		}
	}
	return id, nil
}

func (e *Engine) removeHelper(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_ = e.D.RemoveContainer(ctx, id, false)
}

// run starts a helper and waits for it. When ctx ends, the helper is asked to
// stop so that restic can remove its lock.
func (e *Engine) run(ctx context.Context, h helper) error {
	id, err := e.createHelper(ctx, h)
	if err != nil {
		return err
	}
	defer e.removeHelper(id)
	if h.Prepare != nil {
		if err := h.Prepare(ctx, id); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The connection must outlive ctx to receive the output of a clean stop.
	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	out, err := e.D.AttachOutput(bg, id)
	if err != nil {
		return err
	}
	defer out.Close()
	if err := e.D.StartContainer(ctx, id); err != nil {
		return err
	}
	finished := make(chan struct{})
	defer close(finished)
	go func() {
		select {
		case <-ctx.Done():
			_ = e.D.StopContainer(bg, id, 30)
		case <-finished:
		}
	}()
	tail := &docker.Tail{Max: 16 << 10}
	if err := docker.Demux(out, h.Stdout, tail); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	code, err := e.D.WaitContainer(bg, id)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	if code != 0 {
		return &exitError{Code: code, Stderr: tail.String()}
	}
	if h.Finish != nil {
		return h.Finish(ctx, id)
	}
	return nil
}

// probe looks at a path of the NAS without starting anything.
func (e *Engine) probe(ctx context.Context, hostPath string) (st docker.PathStat, exists bool, err error) {
	id, err := e.createHelper(ctx, helper{Mounts: []mount{{Type: "bind", Source: hostPath, Target: "/probe", ReadOnly: true}}})
	if sourceMissing(err) {
		return st, false, nil
	}
	if err != nil {
		return st, false, err
	}
	defer e.removeHelper(id)
	st, err = e.D.StatPath(ctx, id, "/probe")
	return st, err == nil, err
}

func sourceMissing(err error) bool {
	var a *docker.APIError
	return errors.As(err, &a) && strings.Contains(a.Message, "bind source path does not exist")
}

func splitMode(m os.FileMode) (special, dir bool) {
	return m&(os.ModeSocket|os.ModeDevice|os.ModeNamedPipe|os.ModeCharDevice) != 0, m.IsDir()
}

// --- tar helpers ---

type file struct {
	data     []byte
	mode     int64
	uid, gid int
}

// tarFiles packs files; keys are absolute paths. Parent folders are included.
func tarFiles(files map[string]file) io.Reader {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	dirs := map[string]bool{}
	for _, n := range names {
		addDirs(w, dirs, path.Dir(n))
		f := files[n]
		_ = w.WriteHeader(&tar.Header{Name: strings.TrimPrefix(n, "/"), Mode: f.mode, Uid: f.uid, Gid: f.gid, Size: int64(len(f.data)), ModTime: time.Now()})
		_, _ = w.Write(f.data)
	}
	_ = w.Close()
	return &buf
}

func addDirs(w *tar.Writer, done map[string]bool, dir string) {
	if dir == "/" || dir == "." || done[dir] {
		return
	}
	addDirs(w, done, path.Dir(dir))
	done[dir] = true
	_ = w.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: strings.TrimPrefix(dir, "/") + "/", Mode: 0o755, ModTime: time.Now()})
}

// emptyDir returns a tar that only creates dir.
func emptyDir(dir string) io.Reader {
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	addDirs(w, map[string]bool{}, dir)
	_ = w.Close()
	return &buf
}

// renameTar rewrites entry names while streaming. An empty new name drops the
// entry. Hard link targets are entry names and are rewritten too.
func renameTar(in io.Reader, name func(string) string) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		r, w := tar.NewReader(in), tar.NewWriter(pw)
		for {
			h, err := r.Next()
			if errors.Is(err, io.EOF) {
				pw.CloseWithError(w.Close())
				return
			}
			if err != nil {
				pw.CloseWithError(err)
				return
			}
			n := name(h.Name)
			if n == "" {
				continue
			}
			h.Name = n
			if h.Typeflag == tar.TypeLink {
				h.Linkname = name(h.Linkname)
			}
			h.Format = tar.FormatUnknown // names may need another format now
			if err := w.WriteHeader(h); err != nil {
				pw.CloseWithError(err)
				return
			}
			if _, err := io.Copy(w, r); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
	}()
	return pr
}

// lineWriter calls fn for every complete line.
type lineWriter struct {
	fn  func([]byte)
	buf []byte
}

func (l *lineWriter) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		if line := bytes.TrimSpace(l.buf[:i]); len(line) > 0 {
			l.fn(line)
		}
		l.buf = l.buf[i+1:]
	}
}
