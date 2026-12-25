package engine

// Benutzte Pakete.
import (
	"context" // Abbruch und Fristen weitergeben
	"fmt"     // Texte zusammensetzen
	"io"      // Datenströme
	"os"      // Dateien, Umgebung, Programmende
	"path"    // Pfade mit /
	"strings" // Texte durchsuchen und zerlegen
	"time"    // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
	"github.com/Seven64/stackarche/internal/model"  // gemeinsame Datentypen
)

// databaseOf erkennt Datenbanken am Image-Namen.
func databaseOf(image string) string {
	// Vom Namen nur den letzten Teil ohne Version betrachten.
	name := strings.ToLower(path.Base(image))
	name, _, _ = strings.Cut(name, "@")
	name, _, _ = strings.Cut(name, ":")
	// Begleitprogramme wie phpmyadmin oder ein Exporter sind keine Datenbank.
	for _, skip := range []string{"exporter", "backup", "admin", "proxy", "bouncer", "client"} {
		if strings.Contains(name, skip) {
			return ""
		}
	}
	// MariaDB und MySQL werden gleich behandelt, ebenso PostgreSQL und seine Ableger.
	switch {
	case strings.Contains(name, "mariadb") || strings.Contains(name, "mysql"):
		return "mysql"
	case strings.Contains(name, "postgres") || strings.Contains(name, "postgis") || strings.Contains(name, "pgvector") || strings.Contains(name, "timescaledb"):
		return "postgres"
	}
	return ""
}

// Die folgenden Shell-Skripte laufen im Datenbank-Container und lesen die Zugangsdaten aus dessen eigener
// Umgebung. So steht nie ein Passwort in einer Befehlszeile oder im Protokoll.
// mysqlEnv ermittelt Benutzer und Passwort. v liest eine Variable oder die Datei aus der gleichnamigen
// Variable mit _FILE. Zuerst wird root versucht (alle Datenbanken), sonst der normale Benutzer (nur seine
// Datenbank). pick wählt das erste vorhandene Programm, weil es bei MariaDB und MySQL verschieden heißt.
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

// pgEnv macht dasselbe für PostgreSQL. Ohne Angabe heißt der Benutzer postgres.
const pgEnv = `
user=${POSTGRES_USER:-}; if [ -z "$user" ] && [ -n "${POSTGRES_USER_FILE:-}" ]; then user=$(cat "$POSTGRES_USER_FILE"); fi
user=${user:-postgres}
export PGPASSWORD="${POSTGRES_PASSWORD:-}"
if [ -z "$PGPASSWORD" ] && [ -n "${POSTGRES_PASSWORD_FILE:-}" ]; then PGPASSWORD=$(cat "$POSTGRES_PASSWORD_FILE"); fi
`

// dumpScript enthält je Datenbankart den Befehl für den Export.
var dumpScript = map[string]string{
	// --single-transaction liefert einen in sich stimmigen Stand, ohne die Datenbank anzuhalten.
	"mysql": "set -e" + mysqlEnv + `exec "$(pick mariadb-dump mysqldump)" -u"$user" --single-transaction --quick --routines --events --triggers $dbs`,
	// --clean ersetzt beim Einspielen vorhandene Datenbanken und Rollen, --if-exists vermeidet Fehler, wenn
	// es sie nicht gibt.
	"postgres": "set -e" + pgEnv + `exec pg_dumpall -U "$user" --clean --if-exists`,
}

// readyScript prüft mit einer Mini-Abfrage, ob die Datenbank antwortet.
var readyScript = map[string]string{
	"mysql":    "set -e" + mysqlEnv + `echo "SELECT 1" | "$(pick mariadb mysql)" -h127.0.0.1 -u"$user" >/dev/null`,
	"postgres": "set -e" + pgEnv + `psql -h 127.0.0.1 -U "$user" -d postgres -c "SELECT 1" >/dev/null`,
}

// Vorübergehender Ort der SQL-Datei im Container.
const importPath = "/stackarche-import.sql"

// importScript spielt diese Datei ein.
var importScript = map[string]string{
	"mysql":    "set -e" + mysqlEnv + `"$(pick mariadb mysql)" -u"$user" < ` + importPath,
	"postgres": "set -e" + pgEnv + `psql -q -U "$user" -d postgres -f ` + importPath + ` >/dev/null`,
}

// sh führt ein Skript im Container aus. Ein Exit-Code ungleich 0 wird zum Fehler.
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

// dumpDatabase exportiert eine laufende Datenbank in eine vorübergehende Datei.
func (e *Engine) dumpDatabase(ctx context.Context, c *docker.Container, kind string) (*os.File, error) {
	f, err := os.CreateTemp("", "dump-*.sql")
	if err != nil {
		return nil, err
	}
	// Export starten. Die Ausgabe landet direkt in der Datei.
	if err = e.sh(ctx, c.ID, dumpScript[kind], f); err == nil {
		var st os.FileInfo
		// Eine leere Datei ist kein brauchbarer Export.
		if st, err = f.Stat(); err == nil && st.Size() == 0 {
			err = fmt.Errorf("empty export")
		}
	}
	if err == nil {
		// Zum Anfang springen, damit die Datei gleich gelesen werden kann.
		_, err = f.Seek(0, io.SeekStart)
	}
	// Bei jedem Fehler die Datei wieder löschen.
	if err != nil {
		dropTemp(f)
		return nil, err
	}
	return f, nil
}

// dropTemp schließt und löscht eine vorübergehende Datei.
func dropTemp(f *os.File) {
	f.Close()
	os.Remove(f.Name())
}

// importDump spielt einen Datenbank-Export in einen laufenden Container ein.
func (t *task) importDump(target model.Target, snapshot string, d model.Dump, container string) error {
	e, ctx := t.e, t.ctx
	// SQL-Datei zuerst aus dem Snapshot holen.
	f, err := os.CreateTemp("", "import-*.sql")
	if err != nil {
		return err
	}
	defer dropTemp(f)
	if err := e.onTarget(ctx, target, helper{Stdout: f}, "dump", "--no-lock", snapshot, "/backup/meta/dumps/"+d.File); err != nil {
		return err
	}
	// Ihre Größe wird für das tar-Archiv gebraucht.
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	// Eine frisch gestartete Datenbank braucht etwas. Höchstens 3 Minuten lang alle 2 Sekunden nachfragen.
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
	// SQL-Datei in den Container kopieren.
	if err := e.D.PutArchive(ctx, container, "/", tarStream(strings.TrimPrefix(importPath, "/"), st.Size(), 0o644, f)); err != nil {
		return err
	}
	// Danach immer wieder löschen, auch nach einem Abbruch.
	defer func() {
		_ = e.sh(context.WithoutCancel(ctx), container, "rm -f "+importPath, io.Discard)
	}()
	// Und einspielen.
	return e.sh(ctx, container, importScript[d.Engine], io.Discard)
}

// sleep wartet und bricht ab, wenn der Vorgang abgebrochen wird (dann false).
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
