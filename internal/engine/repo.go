package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/Seven64/stackarche/internal/helpercmd"
	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/store"
)

const probeTimeout = 90 * time.Second

// usbRoot is where QNAP mounts external disks.
const usbRoot = "/share/external"

// Errors a user can act on.
var (
	ErrNoRepo        = errors.New("no backup repository")
	ErrWrongPassword = errors.New("wrong backup password")
)

// access is how a helper reaches one repository.
type access struct {
	repo   string
	pass   string // path of the password file inside the helper
	mounts []mount
	guard  []string // command prefix that verifies the disk
	rclone string   // section of rclone.conf
	files  map[string][]byte
}

// obscure encodes a password the way rclone.conf expects it.
var obscure = func(s string) (string, error) {
	cmd := exec.Command("rclone", "obscure", "-")
	cmd.Stdin = strings.NewReader(s)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// repoAccess builds the access data. slot keeps two repositories apart when one
// helper uses both.
func repoAccess(t model.Target, slot string) (access, error) {
	a := access{pass: secretDir + "/pass-" + slot, files: map[string][]byte{}}
	a.files[a.pass] = []byte(t.RepoPassword)
	for _, v := range []string{t.Host, t.Share, t.Domain, t.URL, t.User, t.Path} {
		if strings.ContainsAny(v, "\r\n\x00") {
			return a, errors.New("line breaks are not allowed in target settings")
		}
	}
	if t.OnHost() {
		dir := "/repo/" + slot
		a.repo = dir
		a.mounts = []mount{{Type: "bind", Source: t.Path, Target: dir}}
		a.guard = []string{"stackarche", "internal", "guard", dir, t.ID}
		return a, nil
	}
	name := "sa" + slot
	conf := []string{"[" + name + "]"}
	set := func(k, v string) {
		if v != "" {
			conf = append(conf, k+" = "+v)
		}
	}
	remote := strings.Trim(t.Path, "/")
	port := ""
	if t.Port > 0 {
		port = strconv.Itoa(t.Port)
	}
	switch t.Type {
	case model.TargetSMB:
		set("type", "smb")
		set("host", t.Host)
		set("port", port)
		set("domain", t.Domain)
		remote = path.Join(strings.Trim(t.Share, "/"), remote)
	case model.TargetWebDAV:
		set("type", "webdav")
		set("url", t.URL)
		set("vendor", "other")
	case model.TargetSFTP:
		set("type", "sftp")
		set("host", t.Host)
		set("port", port)
		set("shell_type", "none")
		if t.HostKey == "" {
			return a, errors.New("the SFTP server's key is unknown")
		}
		hosts := secretDir + "/known_hosts-" + slot
		a.files[hosts] = []byte(t.HostKey + "\n")
		set("known_hosts_file", hosts)
		if t.PrivateKey != "" {
			key := secretDir + "/key-" + slot
			a.files[key] = []byte(strings.TrimSpace(strings.ReplaceAll(t.PrivateKey, "\r", "")) + "\n")
			set("key_file", key)
		}
		if strings.HasPrefix(t.Path, "/") {
			remote = "/" + remote
		}
	default:
		return a, fmt.Errorf("unknown target type %q", t.Type)
	}
	set("user", t.User)
	if t.Password != "" {
		p, err := obscure(t.Password)
		if err != nil {
			return a, fmt.Errorf("rclone: %w", err)
		}
		set("pass", p)
	}
	a.rclone = strings.Join(conf, "\n") + "\n"
	a.repo = "rclone:" + name + ":" + remote
	return a, nil
}

// restic runs restic against one repository inside helper h. A second access
// is mounted as source for `restic copy`.
func (e *Engine) restic(ctx context.Context, h helper, a access, from *access, args ...string) error {
	argv := append([]string{"restic", "-r", a.repo, "--password-file", a.pass, "--retry-lock", "2m"}, args...)
	all := []access{a}
	if from != nil {
		argv = append(argv, "--from-repo", from.repo, "--from-password-file", from.pass)
		all = append(all, *from)
	}
	files := map[string][]byte{}
	conf := ""
	for _, x := range all {
		argv = append(append([]string{}, x.guard...), argv...)
		h.Mounts = append(h.Mounts, x.mounts...)
		conf += x.rclone
		for k, v := range x.files {
			files[k] = v
		}
	}
	files[secretDir+"/rclone.conf"] = []byte(conf)
	h.Files = files
	h.Mounts = append(h.Mounts, mount{Type: "volume", Source: cacheVolume, Target: "/cache"})
	h.Env = append(h.Env, "RESTIC_CACHE_DIR=/cache", "RCLONE_CONFIG="+secretDir+"/rclone.conf",
		"RCLONE_CONTIMEOUT=20s", "RESTIC_PROGRESS_FPS=1", "GOGC=50", "HOME=/root")
	h.Entrypoint, h.Cmd = argv[:1], argv[1:]
	return e.explain(e.run(ctx, h))
}

// onTarget is restic for the common case of one target.
func (e *Engine) onTarget(ctx context.Context, t model.Target, h helper, args ...string) error {
	a, err := repoAccess(t, "a")
	if err != nil {
		return err
	}
	return e.restic(ctx, h, a, nil, args...)
}

// output collects stdout of a restic command.
func (e *Engine) output(ctx context.Context, t model.Target, args ...string) ([]byte, error) {
	var buf bytes.Buffer
	err := e.onTarget(ctx, t, helper{Stdout: &buf}, args...)
	return buf.Bytes(), err
}

// explain turns technical failures into messages people can act on.
func (e *Engine) explain(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	if sourceMissing(err) {
		return e.errorf("Der Zielordner ist nicht da. Ist die Festplatte angeschlossen? (%w)", "The target folder is missing. Is the disk connected? (%w)", err)
	}
	var x *exitError
	if !errors.As(err, &x) {
		return err
	}
	low := strings.ToLower(x.Stderr)
	switch {
	case x.Code == helpercmd.ExitNoMarker:
		return e.errorf("Am Zielordner fehlt die StackArche-Kennung. Vermutlich ist die Festplatte nicht oder eine andere angeschlossen.",
			"The target folder does not carry StackArche's marker. The disk is probably not connected, or it is a different one.")
	case x.Code == 10:
		return fmt.Errorf("%s: %w", e.T("Hier liegt noch kein StackArche-Backup", "There is no StackArche backup here yet"), ErrNoRepo)
	case x.Code == 12:
		return fmt.Errorf("%s: %w", e.T("Das Backup-Passwort ist falsch", "The backup password is wrong"), ErrWrongPassword)
	case x.Code == 11:
		return e.errorf("Das Backup-Ziel ist gerade gesperrt. Läuft dort ein anderes Backup? (%w)", "The backup target is locked. Is another backup using it? (%w)", err)
	case strings.Contains(low, "no space left") || strings.Contains(low, "disk full") || strings.Contains(low, "quota exceeded"):
		return e.errorf("Das Backup-Ziel ist voll (%w)", "The backup target is full (%w)", err)
	}
	return err
}

// lastMessage finds the most useful line in restic's stderr.
func lastMessage(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	last := ""
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if strings.HasPrefix(l, "{") {
			var m struct {
				Message string `json:"message"`
				Error   struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(l), &m) == nil {
				l = strings.TrimSpace(m.Message)
				if l == "" {
					l = m.Error.Message
				}
			}
		}
		if strings.HasPrefix(l, "Fatal:") {
			return strings.TrimSpace(strings.TrimPrefix(l, "Fatal:"))
		}
		if last == "" {
			last = l
		}
	}
	return last
}

// checkRepo tests whether the target can be reached and opened.
func (e *Engine) checkRepo(ctx context.Context, t model.Target) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	_, err := e.output(ctx, t, "cat", "config", "--no-lock")
	if errors.Is(err, context.DeadlineExceeded) {
		return e.errorf("Das Ziel antwortet nicht", "The target does not answer")
	}
	return err
}

// ready returns the target as it can be used now. A USB disk that shows up under
// another device name is found by its marker.
func (e *Engine) ready(ctx context.Context, t model.Target) (model.Target, error) {
	err := e.checkRepo(ctx, t)
	if err == nil || t.Type != model.TargetUSB || !strings.HasPrefix(t.Path, usbRoot+"/") {
		return t, err
	}
	var x *exitError
	if errors.Is(err, ErrWrongPassword) || errors.Is(err, ErrNoRepo) || (errors.As(err, &x) && x.Code != helpercmd.ExitNoMarker) {
		return t, err
	}
	var out bytes.Buffer
	h := helper{
		Entrypoint: []string{"stackarche"}, Cmd: []string{"internal", "find", "/scan", t.ID}, Stdout: &out,
		Mounts: []mount{{Type: "bind", Source: usbRoot, Target: "/scan", ReadOnly: true}},
	}
	if e.run(ctx, h) != nil {
		return t, err // the first message is the helpful one
	}
	t.Path = path.Join(usbRoot, strings.TrimSpace(out.String()))
	return t, e.checkRepo(ctx, t)
}

// SaveTarget checks a new or changed target and stores it. With create set, a
// missing repository is initialised.
func (e *Engine) SaveTarget(ctx context.Context, t model.Target, create bool) (model.Target, error) {
	if err := e.validateTarget(&t); err != nil {
		return t, err
	}
	if t.ID == "" {
		t.ID, t.CreatedAt = NewID(), time.Now()
	}
	if t.Type == model.TargetSFTP && t.HostKey == "" {
		key, err := scanHostKey(ctx, t)
		if err != nil {
			return t, e.errorf("SFTP-Server nicht erreichbar: %w", "SFTP server not reachable: %w", err)
		}
		t.HostKey = key
	}
	if t.OnHost() {
		if err := e.prepareFolder(ctx, &t, create); err != nil {
			return t, err
		}
	}
	err := e.checkRepo(ctx, t)
	if errors.Is(err, ErrNoRepo) && create {
		ictx, cancel := context.WithTimeout(ctx, probeTimeout)
		defer cancel()
		if _, err = e.output(ictx, t, "init"); err == nil {
			err = e.checkRepo(ctx, t)
		}
	}
	if err != nil {
		return t, err
	}
	e.forgetSnapshots(t.ID)
	return t, e.S.Put(store.Targets, t.ID, t)
}

func (e *Engine) validateTarget(t *model.Target) error {
	need := func(v, de, en string) error {
		if strings.TrimSpace(v) == "" {
			return e.errorf("Bitte ausfüllen: "+de, "Please fill in: "+en)
		}
		return nil
	}
	errs := []error{need(t.Name, "Name", "name"), need(t.RepoPassword, "Backup-Passwort", "backup password")}
	switch t.Type {
	case model.TargetLocal, model.TargetUSB:
		t.Path = path.Clean(t.Path)
		if !path.IsAbs(t.Path) || t.Path == "/" || strings.Contains(t.Path, ":") {
			errs = append(errs, e.errorf("Der Ordner muss mit / beginnen, z. B. /share/Backup/stackarche", "The folder must start with /, for example /share/Backup/stackarche"))
		}
	case model.TargetSMB:
		errs = append(errs, need(t.Host, "Server", "server"), need(t.Share, "Freigabe", "share"))
	case model.TargetWebDAV:
		u, err := url.Parse(t.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, e.errorf("Die WebDAV-Adresse muss mit http:// oder https:// beginnen", "The WebDAV address must start with http:// or https://"))
		} else if u.User != nil {
			errs = append(errs, e.errorf("Benutzer und Passwort bitte in die eigenen Felder eintragen, nicht in die Adresse", "Please enter user and password in their own fields, not in the address"))
		}
	case model.TargetSFTP:
		errs = append(errs, need(t.Host, "Server", "server"), need(t.User, "Benutzer", "user"))
	default:
		errs = append(errs, e.errorf("Unbekannte Zielart", "Unknown target type"))
	}
	return errors.Join(errs...)
}

// prepareFolder makes sure the folder is on a real volume, creates it if asked
// to, and marks it. A folder that is already marked keeps its ID.
func (e *Engine) prepareFolder(ctx context.Context, t *model.Target, create bool) error {
	if root, ok, err := e.volumeRoot(ctx, t.Path); err != nil {
		return err
	} else if !ok {
		return e.errorf("%s gibt es auf dieser NAS nicht. Ist die Festplatte angeschlossen?", "%s does not exist on this NAS. Is the disk connected?", root)
	}
	h := helper{Entrypoint: []string{"stackarche"}, Cmd: []string{"internal", "mark", "/repo", t.ID}}
	if create {
		h.Binds = []string{t.Path + ":/repo"}
	} else {
		h.Mounts = []mount{{Type: "bind", Source: t.Path, Target: "/repo"}}
	}
	var out bytes.Buffer
	h.Stdout = &out
	if err := e.explain(e.run(ctx, h)); err != nil {
		return err
	}
	id := strings.TrimSpace(out.String())
	if id == t.ID {
		return nil
	}
	var known model.Target
	if ok, err := e.S.Get(store.Targets, id, &known); err != nil {
		return err
	} else if ok {
		return e.errorf("Dieser Ordner gehört schon zum Ziel „%s“", "This folder already belongs to target “%s”", known.Name)
	}
	t.ID = id // reconnected after a new installation
	return nil
}

// volumeRoot returns the top part of a path that must already exist, such as
// /share/CACHEDEV1_DATA. Docker would otherwise create the folder on the NAS's
// small system disk.
func (e *Engine) volumeRoot(ctx context.Context, p string) (string, bool, error) {
	root := rootOf(p)
	_, ok, err := e.probe(ctx, root)
	return root, ok, err
}

func rootOf(p string) string {
	parts := strings.Split(strings.Trim(path.Clean(p), "/"), "/")
	n := min(2, max(1, len(parts)-1))
	if strings.HasPrefix(p, usbRoot+"/") {
		n = min(3, len(parts))
	}
	return "/" + strings.Join(parts[:n], "/")
}

// scanHostKey asks an SSH server for its key, which is then pinned.
func scanHostKey(ctx context.Context, t model.Target) (string, error) {
	port := t.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(t.Host, strconv.Itoa(port))
	d := net.Dialer{Timeout: 15 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	line := ""
	_, _, _, err = ssh.NewClientConn(conn, addr, &ssh.ClientConfig{User: "stackarche", HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
		line = knownhosts.Line([]string{knownhosts.Normalize(addr)}, k)
		return errors.New("key received")
	}})
	if line == "" {
		return "", err
	}
	return line, nil
}

// Fingerprint returns the readable fingerprint of a pinned host key.
func Fingerprint(line string) string {
	_, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}

// Unlock removes locks that an interrupted backup left behind.
func (e *Engine) Unlock(ctx context.Context, t model.Target) error {
	_, err := e.output(ctx, t, "unlock", "--remove-all")
	return err
}

// --- snapshots ---

type resticSnapshot struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Hostname string    `json:"hostname"`
	Tags     []string  `json:"tags"`
	Summary  struct {
		Processed int64 `json:"total_bytes_processed"`
		Added     int64 `json:"data_added"`
	} `json:"summary"`
}

func parseSnapshots(raw []byte) ([]model.Snapshot, error) {
	var in []resticSnapshot
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	out := []model.Snapshot{}
	for _, s := range in {
		m := model.Snapshot{ID: s.ID, Time: s.Time, Host: s.Hostname, Size: s.Summary.Processed, Added: s.Summary.Added}
		for _, tag := range s.Tags {
			k, v, _ := strings.Cut(tag, "=")
			switch k {
			case "project":
				m.ProjectID = v
			case "run":
				m.RunID = v
			case "job":
				m.JobID = v
			case "safety":
				m.Safety = true
			}
		}
		if m.ProjectID != "" {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out, nil
}

// Snapshots lists the project snapshots of a target, newest first.
func (e *Engine) Snapshots(ctx context.Context, t model.Target, fresh bool) ([]model.Snapshot, error) {
	e.mu.Lock()
	c, ok := e.snaps[t.ID]
	e.mu.Unlock()
	if ok && !fresh && time.Since(c.at) < 5*time.Minute {
		return c.list, nil
	}
	raw, err := e.output(ctx, t, "snapshots", "--json", "--no-lock", "--tag", "stackarche")
	if err != nil {
		return nil, err
	}
	list, err := parseSnapshots(raw)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	e.snaps[t.ID] = cachedSnapshots{time.Now(), list}
	e.mu.Unlock()
	return list, nil
}

func (e *Engine) forgetSnapshots(target string) {
	e.mu.Lock()
	delete(e.snaps, target)
	e.mu.Unlock()
}

// Manifest reads the description stored inside a snapshot.
func (e *Engine) Manifest(ctx context.Context, t model.Target, snapshot string) (model.Manifest, error) {
	var m model.Manifest
	raw, err := e.output(ctx, t, "dump", "--no-lock", snapshot, "/backup/meta/manifest.json")
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.Version > model.ManifestVersion {
		return m, e.errorf("Dieser Snapshot stammt von einer neueren StackArche-Version. Bitte StackArche aktualisieren.", "This snapshot was made by a newer version of StackArche. Please update StackArche.")
	}
	return m, nil
}

// Entry is one file or folder inside a snapshot.
type Entry struct {
	Name  string    `json:"name"`
	Type  string    `json:"type"` // dir, file, symlink…
	Path  string    `json:"path"`
	Size  int64     `json:"size"`
	MTime time.Time `json:"mtime"`
}

// Browse lists one folder of a snapshot.
func (e *Engine) Browse(ctx context.Context, t model.Target, snapshot, dir string) ([]Entry, error) {
	out := []Entry{}
	h := helper{Stdout: &lineWriter{fn: func(l []byte) {
		var x Entry
		if json.Unmarshal(l, &x) == nil && x.Path != "" && path.Dir(x.Path) == dir {
			out = append(out, x)
		}
	}}}
	err := e.onTarget(ctx, t, h, "ls", "--json", "--no-lock", snapshot, dir)
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Type == "dir") != (out[j].Type == "dir") {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, err
}

// Download streams a file, or a folder as tar archive, out of a snapshot.
func (e *Engine) Download(ctx context.Context, t model.Target, snapshot, p string, w io.Writer) error {
	return e.onTarget(ctx, t, helper{Stdout: w}, "dump", "--no-lock", "--archive", "tar", snapshot, p)
}
