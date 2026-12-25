// Package helpercmd holds the small commands that run inside helper containers,
// where the folders of the NAS are mounted.
package helpercmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"gopkg.in/yaml.v3"
)

// Marker is the file that identifies a target folder. It proves that the right
// disk is mounted and keeps backups out of backups.
const Marker = ".stackarche-target"

// ExitNoMarker is the exit code when the marker is missing or belongs to
// another target.
const ExitNoMarker = 90

const maxConfigFile = 1 << 20

// Run executes `stackarche internal <args>` and returns the exit code.
func Run(args []string) int {
	if len(args) == 0 {
		return fail(errors.New("missing command"))
	}
	var err error
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "guard" && len(rest) >= 2:
		return guard(rest[0], rest[1], rest[2:])
	case cmd == "mark" && len(rest) == 2:
		var id string
		if id, err = Mark(rest[0], rest[1]); err == nil {
			fmt.Println(id)
		}
	case cmd == "find" && len(rest) == 2:
		var dir string
		if dir, err = Find(rest[0], rest[1]); err == nil {
			fmt.Println(dir)
		}
	case cmd == "collect" && len(rest) >= 2:
		err = Collect(rest[0], rest[1], rest[2:])
	case cmd == "markers" && len(rest) == 1:
		err = Markers(rest[0], func(entry string) { fmt.Println(entry) })
	case cmd == "restore-file" && len(rest) == 3:
		err = restoreFile(rest[0], rest[1], rest[2])
	default:
		err = fmt.Errorf("unknown internal command %q", args)
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// guard replaces itself with the given program once dir carries the marker.
func guard(dir, id string, argv []string) int {
	raw, err := os.ReadFile(filepath.Join(dir, Marker))
	if err != nil || strings.TrimSpace(string(raw)) != id {
		fmt.Fprintln(os.Stderr, "target marker missing or different")
		return ExitNoMarker
	}
	if len(argv) == 0 {
		return 0
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return fail(err)
	}
	return fail(syscall.Exec(path, argv, os.Environ()))
}

// Mark writes the marker unless dir already has one, and returns the valid ID.
func Mark(dir, id string) (string, error) {
	path := filepath.Join(dir, Marker)
	raw, err := os.ReadFile(path)
	if err == nil && strings.TrimSpace(string(raw)) != "" {
		return strings.TrimSpace(string(raw)), nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return id, os.WriteFile(path, []byte(id+"\n"), 0o644)
}

// Find looks for the folder with the given marker, at most three levels deep.
func Find(root, id string) (string, error) {
	for _, pattern := range []string{"*", "*/*", "*/*/*"} {
		hits, _ := filepath.Glob(filepath.Join(root, pattern, Marker))
		for _, h := range hits {
			if raw, err := os.ReadFile(h); err == nil && strings.TrimSpace(string(raw)) == id {
				rel, err := filepath.Rel(root, filepath.Dir(h))
				return filepath.ToSlash(rel), err
			}
		}
	}
	return "", errors.New("no folder with this marker found")
}

// Markers reports the top-level entries of root that contain a backup target
// anywhere below. An exact restore would delete those backups.
func Markers(root string, report func(entry string)) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, e := range entries {
		err := filepath.WalkDir(filepath.Join(root, e.Name()), func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err // never delete below a folder that cannot be checked
			}
			if d.Name() == Marker {
				report(e.Name())
				return filepath.SkipAll
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Collect copies the configuration files of a compose folder: every small file
// at the top level plus everything the compose files refer to.
func Collect(src, dst string, composeFiles []string) error {
	want := map[string]bool{}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if i, err := e.Info(); err == nil && i.Mode().IsRegular() && i.Size() <= maxConfigFile {
			want[e.Name()] = true
		}
	}
	for _, f := range composeFiles {
		want[filepath.Clean(f)] = true
		raw, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			continue
		}
		for _, ref := range References(raw) {
			want[filepath.Join(filepath.Dir(f), ref)] = true
		}
	}
	names := make([]string, 0, len(want))
	for n := range want {
		if filepath.IsLocal(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	root, err := os.OpenRoot(src) // links must not lead out of the folder
	if err != nil {
		return err
	}
	defer root.Close()
	for _, n := range names {
		if err := copyFrom(root, n, filepath.Join(dst, n)); err != nil {
			fmt.Fprintf(os.Stderr, "skipped %s: %v\n", n, err)
			continue
		}
		fmt.Println(filepath.ToSlash(n))
	}
	return nil
}

func copyFrom(root *os.Root, name, dst string) error {
	in, err := root.Open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxConfigFile {
		return errors.New("not a small regular file")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return write(in, dst, info, false)
}

// write copies content, permissions, owner and time of a file.
func write(in io.Reader, dst string, info fs.FileInfo, strict bool) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	meta := errors.Join(chown(dst, info), os.Chmod(dst, info.Mode().Perm()), os.Chtimes(dst, info.ModTime(), info.ModTime()))
	if strict {
		return meta
	}
	return nil
}

// References returns the relative paths named by env_file, configs and secrets.
func References(compose []byte) []string {
	var doc struct {
		Services map[string]struct {
			EnvFile yaml.Node `yaml:"env_file"`
		} `yaml:"services"`
		Configs map[string]struct {
			File string `yaml:"file"`
		} `yaml:"configs"`
		Secrets map[string]struct {
			File string `yaml:"file"`
		} `yaml:"secrets"`
	}
	if yaml.Unmarshal(compose, &doc) != nil {
		return nil
	}
	var out []string
	add := func(s string) {
		if s != "" && !filepath.IsAbs(s) && !strings.HasPrefix(s, "/") && !strings.Contains(s, "$") {
			out = append(out, filepath.Clean(s))
		}
	}
	envFile := func(n yaml.Node) {
		var one string
		var obj struct {
			Path string `yaml:"path"`
		}
		if n.Decode(&one) == nil {
			add(one)
		} else if n.Decode(&obj) == nil {
			add(obj.Path)
		}
	}
	for _, s := range doc.Services {
		if s.EnvFile.Kind == yaml.SequenceNode {
			for _, n := range s.EnvFile.Content {
				envFile(*n)
			}
		} else if s.EnvFile.Kind != 0 {
			envFile(s.EnvFile)
		}
	}
	for _, c := range doc.Configs {
		add(c.File)
	}
	for _, c := range doc.Secrets {
		add(c.File)
	}
	sort.Strings(out)
	return out
}

// restoreFile restores a single bind-mounted file. Its parent folder is mounted
// at /parent, because the file itself may not exist yet.
func restoreFile(snapshot, key, name string) error {
	const tmp = "/tmp/restore"
	inside := "/backup/data/" + key + "/content"
	cmd := exec.Command("restic", "restore", snapshot, "--target", tmp, "--include", inside)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		return err
	}
	in, err := os.Open(tmp + inside)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	return write(in, filepath.Join("/parent", filepath.Base(name)), info, true)
}
