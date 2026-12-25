package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"github.com/Seven64/stackarche/internal/docker"
	"github.com/Seven64/stackarche/internal/model"
)

// databaseOf recognises databases by image name.
func databaseOf(image string) string {
	name := strings.ToLower(path.Base(image))
	name, _, _ = strings.Cut(name, "@")
	name, _, _ = strings.Cut(name, ":")
	for _, skip := range []string{"exporter", "backup", "admin", "proxy", "bouncer", "client"} {
		if strings.Contains(name, skip) {
			return ""
		}
	}
	switch {
	case strings.Contains(name, "mariadb") || strings.Contains(name, "mysql"):
		return "mysql"
	case strings.Contains(name, "postgres") || strings.Contains(name, "postgis") || strings.Contains(name, "pgvector") || strings.Contains(name, "timescaledb"):
		return "postgres"
	}
	return ""
}

// The scripts read credentials from the container's own environment, so no
// password ever appears in a command line or log.
const mysqlEnv = `
v() { eval "x=\${$1:-}"; eval "f=\${$1_FILE:-}"; if [ -z "$x" ] && [ -n "$f" ]; then x=$(cat "$f"); fi; printf %s "$x"; }
pw=$(v MARIADB_ROOT_PASSWORD); [ -n "$pw" ] || pw=$(v MYSQL_ROOT_PASSWORD); user=root; dbs=--all-databases
if [ -z "$pw" ]; then
  u=$(v MARIADB_USER); [ -n "$u" ] || u=$(v MYSQL_USER)
  if [ -n "$u" ]; then
    user=$u; pw=$(v MARIADB_PASSWORD); [ -n "$pw" ] || pw=$(v MYSQL_PASSWORD)
    d=$(v MARIADB_DATABASE); [ -n "$d" ] || d=$(v MYSQL_DATABASE); dbs="--databases $d"
  fi
fi
export MYSQL_PWD="$pw"
pick() { for c in "$@"; do if command -v "$c" >/dev/null 2>&1; then echo "$c"; return; fi; done; echo "$1"; }
`

const pgEnv = `
user=${POSTGRES_USER:-}; if [ -z "$user" ] && [ -n "${POSTGRES_USER_FILE:-}" ]; then user=$(cat "$POSTGRES_USER_FILE"); fi
user=${user:-postgres}
export PGPASSWORD="${POSTGRES_PASSWORD:-}"
if [ -z "$PGPASSWORD" ] && [ -n "${POSTGRES_PASSWORD_FILE:-}" ]; then PGPASSWORD=$(cat "$POSTGRES_PASSWORD_FILE"); fi
`

var dumpScript = map[string]string{
	"mysql": "set -e" + mysqlEnv + `exec "$(pick mariadb-dump mysqldump)" -u"$user" --single-transaction --quick --routines --events --triggers $dbs`,
	// Roles exist again before the import, so dropping them would only fail.
	"postgres": "set -e" + pgEnv + `exec pg_dumpall -U "$user" --clean --if-exists`,
}

var readyScript = map[string]string{
	"mysql":    "set -e" + mysqlEnv + `echo "SELECT 1" | "$(pick mariadb mysql)" -h127.0.0.1 -u"$user" >/dev/null`,
	"postgres": "set -e" + pgEnv + `psql -h 127.0.0.1 -U "$user" -d postgres -c "SELECT 1" >/dev/null`,
}

const importPath = "/stackarche-import.sql"

var importScript = map[string]string{
	"mysql":    "set -e" + mysqlEnv + `"$(pick mariadb mysql)" -u"$user" < ` + importPath,
	"postgres": "set -e" + pgEnv + `psql -q -U "$user" -d postgres -f ` + importPath + ` >/dev/null`,
}

func (e *Engine) sh(ctx context.Context, container, script string, out io.Writer) error {
	code, stderr, err := e.D.Exec(ctx, container, []string{"sh", "-c", script}, nil, out)
	if err != nil {
		return err
	}
	if code != 0 {
		return &exitError{Code: code, Stderr: stderr}
	}
	return nil
}

// dumpDatabase exports a running database into a temporary file.
func (e *Engine) dumpDatabase(ctx context.Context, c *docker.Container, kind string) (*os.File, error) {
	f, err := os.CreateTemp("", "dump-*.sql")
	if err != nil {
		return nil, err
	}
	if err = e.sh(ctx, c.ID, dumpScript[kind], f); err == nil {
		var st os.FileInfo
		if st, err = f.Stat(); err == nil && st.Size() == 0 {
			err = fmt.Errorf("empty export")
		}
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		dropTemp(f)
		return nil, err
	}
	return f, nil
}

func dropTemp(f *os.File) {
	f.Close()
	os.Remove(f.Name())
}

// importDump plays a database export into a running container.
func (t *task) importDump(target model.Target, snapshot string, d model.Dump, container string) error {
	e, ctx := t.e, t.ctx
	f, err := os.CreateTemp("", "import-*.sql")
	if err != nil {
		return err
	}
	defer dropTemp(f)
	if err := e.onTarget(ctx, target, helper{Stdout: f}, "dump", "--no-lock", snapshot, "/backup/meta/dumps/"+d.File); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	deadline := time.Now().Add(3 * time.Minute)
	for {
		if err = e.sh(ctx, container, readyScript[d.Engine], io.Discard); err == nil {
			break
		}
		if time.Now().After(deadline) {
			return e.errorf("Die Datenbank antwortet nicht: %w", "The database does not answer: %w", err)
		}
		if !sleep(ctx, 2*time.Second) {
			return ctx.Err()
		}
	}
	if err := e.D.PutArchive(ctx, container, "/", tarStream(strings.TrimPrefix(importPath, "/"), st.Size(), 0o644, f)); err != nil {
		return err
	}
	defer func() {
		_ = e.sh(context.WithoutCancel(ctx), container, "rm -f "+importPath, io.Discard)
	}()
	return e.sh(ctx, container, importScript[d.Engine], io.Discard)
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
