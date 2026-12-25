// Tests für Anmeldung, Schutz und Eingabeprüfung des Webservers.
package server

// httptest spielt Browser und Docker nach.
import (
	"context"           // Abbruch und Fristen weitergeben
	"io"                // Datenströme
	"net/http"          // Webserver und Anfragen
	"net/http/httptest" // Webserver für Tests
	"strings"           // Texte durchsuchen und zerlegen
	"testing"           // Testwerkzeug von Go
	"testing/fstest"    // nachgemachtes Dateisystem
	"time"              // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/docker" // Zugang zu Docker
	"github.com/Seven64/stackarche/internal/engine" // Sichern und Wiederherstellen
	"github.com/Seven64/stackarche/internal/model"  // gemeinsame Datentypen
	"github.com/Seven64/stackarche/internal/store"  // Datenbank
)

// client ist ein nachgemachter Browser, der sich das Cookie merkt.
type client struct {
	t      *testing.T   // laufender Test
	s      *Server      // Server
	h      http.Handler // dessen Adressen
	cookie *http.Cookie // Anmeldung
}

// start baut einen vollständigen Server mit leerer Datenbank auf.
func start(t *testing.T) *client {
	t.Helper()
	t.Setenv("STACKARCHE_IMAGE", "test")
	// Nachgemachtes Docker: kennt den Rechner „nas“ und keine Container.
	d := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.45")
		// Auskunft über den Rechner, leere Containerliste, sonst „nicht gefunden“.
		switch {
		case strings.HasSuffix(r.URL.Path, "/info"):
			w.Write([]byte(`{"Name":"nas"}`))
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Write([]byte(`[]`))
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"none"}`))
		}
	}))
	t.Cleanup(d.Close)
	dc, err := docker.New("tcp://" + strings.TrimPrefix(d.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	// Datenbank in einem vorübergehenden Ordner.
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e, err := engine.New(context.Background(), dc, db)
	if err != nil {
		t.Fatal(err)
	}
	s := New(e, db, "test", false)
	// Als Weboberfläche genügt eine fast leere Seite.
	return &client{t: t, s: s, h: s.Handler(fstest.MapFS{"index.html": {Data: []byte("<html>")}})}
}

// do schickt eine Anfrage und merkt sich ein neues Cookie.
func (c *client) do(method, path, body string) (int, string) {
	c.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-StackArche", "1")
	if c.cookie != nil {
		r.AddCookie(c.cookie)
	}
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	for _, k := range w.Result().Cookies() {
		if k.MaxAge >= 0 {
			c.cookie = k
		}
	}
	b, _ := io.ReadAll(w.Result().Body)
	return w.Code, string(b)
}

// want schickt eine Anfrage und verlangt einen bestimmten Status.
func (c *client) want(code int, method, path, body string) string {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != code {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, got, code, out)
	}
	return out
}

// Anmeldedaten für die Tests.
const setupBody = `{"user":"admin","password":"langes-passwort"}`

// Ohne Anmeldung darf keine dieser Adressen etwas herausgeben.
func TestEverythingNeedsLogin(t *testing.T) {
	c := start(t)
	for _, p := range []string{"GET /api/projects", "GET /api/jobs", "GET /api/targets", "GET /api/runs", "GET /api/settings",
		"POST /api/targets", "POST /api/restore", "POST /api/restore/full", "POST /api/backup", "POST /api/password", "GET /api/targets/x/snapshots/aaaaaaaa/download"} {
		m, path, _ := strings.Cut(p, " ")
		c.want(401, m, path, "{}")
	}
}

// Einrichtung klappt genau einmal, danach funktionieren An- und Abmelden.
func TestSetupOnlyOnceAndLoginWorks(t *testing.T) {
	c := start(t)
	c.want(400, "POST", "/api/setup", `{"user":"admin","password":"kurz"}`)
	c.want(200, "POST", "/api/setup", setupBody)
	// Das Cookie muss vor Skripten und fremden Seiten geschützt sein.
	if c.cookie == nil || !c.cookie.HttpOnly || c.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie %+v", c.cookie)
	}
	c.want(200, "GET", "/api/projects", "")
	c.want(409, "POST", "/api/setup", setupBody)
	c.want(200, "POST", "/api/logout", "")
	c.want(401, "GET", "/api/projects", "")
	c.want(200, "POST", "/api/login", setupBody)
	c.want(200, "GET", "/api/projects", "")
}

// Nach Ablauf der Frist ist keine Einrichtung mehr möglich.
func TestSetupWindowCloses(t *testing.T) {
	c := start(t)
	c.s.started = time.Now().Add(-time.Hour)
	c.want(403, "POST", "/api/setup", setupBody)
}

// Nach fünf falschen Passwörtern wird auch das richtige vorerst abgelehnt.
func TestGuessingIsLimited(t *testing.T) {
	c := start(t)
	c.want(200, "POST", "/api/setup", setupBody)
	for range 5 {
		c.want(403, "POST", "/api/login", `{"user":"admin","password":"falsch"}`)
	}
	c.want(429, "POST", "/api/login", setupBody)
}

// Ohne die eigene Kopfzeile werden Anfragen abgewiesen.
func TestForeignSitesCannotPost(t *testing.T) {
	c := start(t)
	r := httptest.NewRequest("POST", "/api/setup", strings.NewReader(setupBody))
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("status %d", w.Code)
	}
}

// Geheimnisse dürfen nie zum Browser gelangen.
func TestSecretsNeverLeaveTheServer(t *testing.T) {
	c := start(t)
	c.want(200, "POST", "/api/setup", setupBody)
	if err := c.s.S.Put(store.Targets, "t1", model.Target{ID: "t1", Name: "NAS", Type: "smb", Password: "geheim1", PrivateKey: "geheim2", RepoPassword: "geheim3"}); err != nil {
		t.Fatal(err)
	}
	c.want(200, "PUT", "/api/settings", `{"language":"de","smtpHost":"m","smtpPassword":"geheim4"}`)
	for _, p := range []string{"/api/targets", "/api/settings"} {
		if out := c.want(200, "GET", p, ""); strings.Contains(out, "geheim") {
			t.Errorf("%s leaks a secret: %s", p, out)
		}
	}
	// Leeres Feld behält das Mail-Passwort, ein neuer Mailserver bekommt es nicht.
	c.want(200, "PUT", "/api/settings", `{"language":"de","smtpHost":"m"}`)
	if set, _ := c.s.S.GetSettings(); set.SMTPPassword != "geheim4" {
		t.Error("an empty password field must keep the saved one")
	}
	c.want(200, "PUT", "/api/settings", `{"language":"de","smtpHost":"other"}`)
	if set, _ := c.s.S.GetSettings(); set.SMTPPassword != "" {
		t.Error("a new server must not receive the old password")
	}
	// Notfallblatt nur mit richtigem Passwort. Es enthält das Backup-Passwort und sonst keine Geheimnisse.
	c.want(403, "POST", "/api/targets/t1/emergency", `{"password":"falsch"}`)
	if out := c.want(200, "POST", "/api/targets/t1/emergency", `{"password":"langes-passwort"}`); !strings.Contains(out, "geheim3") || strings.Contains(out, "geheim1") {
		t.Error("the sheet needs the backup password and nothing else")
	}
}

// Unsinnige oder gefährliche Eingaben werden abgelehnt.
func TestInputIsChecked(t *testing.T) {
	c := start(t)
	c.want(200, "POST", "/api/setup", setupBody)
	if err := c.s.S.Put(store.Targets, "t1", model.Target{ID: "t1", Name: "NAS", Type: "local"}); err != nil {
		t.Fatal(err)
	}
	// job baut eine gültige Aufgabe, an die sich eine Änderung anhängen lässt.
	job := func(change string) string {
		return `{"name":"x","mode":"stop","targets":["t1"],"projects":[{"id":"compose:a","selection":{"data":true}}]` + change + `}`
	}
	// Falscher Zeitplan, falsche Betriebsart, keine Projekte, keine Ziele.
	c.want(400, "POST", "/api/jobs", job(`,"cron":"99 * * * *"`))
	c.want(400, "POST", "/api/jobs", job(`,"mode":"x"`))
	c.want(400, "POST", "/api/jobs", job(`,"projects":[]`))
	c.want(400, "POST", "/api/jobs", job(`,"targets":[]`))
	// Eine gültige Aufgabe bekommt einen nächsten Start.
	c.want(200, "POST", "/api/jobs", job(`,"enabled":true,"cron":"0 3 * * *"`))
	if out := c.want(200, "GET", "/api/jobs", ""); !strings.Contains(out, `"nextRun":"`) {
		t.Errorf("next run missing: %s", out)
	}
	// Ziel wird noch benutzt.
	c.want(400, "DELETE", "/api/targets/t1", "")
	// Eingeschmuggelte Optionen und Pfade außerhalb des Backups.
	c.want(400, "GET", "/api/targets/t1/snapshots/--help/browse?path=/backup", "")
	c.want(400, "GET", "/api/targets/t1/snapshots/aaaaaaaa/browse?path=/etc", "")
	c.want(400, "GET", "/api/targets/t1/snapshots/aaaaaaaa/download?path=/backup/../etc/passwd", "")
	c.want(400, "POST", "/api/restore", `{"target":"t1","snapshot":"latest","data":true}`)
	c.want(400, "POST", "/api/restore", `{"target":"t1","snapshot":"aaaaaaaa","data":true,"pathMap":[{"from":"/a","to":"/"}]}`)
}
