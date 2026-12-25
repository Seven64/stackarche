package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Seven64/stackarche/internal/docker"
	"github.com/Seven64/stackarche/internal/engine"
	"github.com/Seven64/stackarche/internal/model"
	"github.com/Seven64/stackarche/internal/store"
)

type client struct {
	t      *testing.T
	s      *Server
	h      http.Handler
	cookie *http.Cookie
}

func start(t *testing.T) *client {
	t.Helper()
	t.Setenv("STACKARCHE_IMAGE", "test")
	d := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.45")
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
	return &client{t: t, s: s, h: s.Handler(fstest.MapFS{"index.html": {Data: []byte("<html>")}})}
}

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

func (c *client) want(code int, method, path, body string) string {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != code {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, got, code, out)
	}
	return out
}

const setupBody = `{"user":"admin","password":"langes-passwort"}`

func TestEverythingNeedsLogin(t *testing.T) {
	c := start(t)
	for _, p := range []string{"GET /api/projects", "GET /api/jobs", "GET /api/targets", "GET /api/runs", "GET /api/settings",
		"POST /api/targets", "POST /api/restore", "POST /api/restore/full", "POST /api/backup", "POST /api/password", "GET /api/targets/x/snapshots/aaaaaaaa/download"} {
		m, path, _ := strings.Cut(p, " ")
		c.want(401, m, path, "{}")
	}
}

func TestSetupOnlyOnceAndLoginWorks(t *testing.T) {
	c := start(t)
	c.want(400, "POST", "/api/setup", `{"user":"admin","password":"kurz"}`)
	c.want(200, "POST", "/api/setup", setupBody)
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

func TestSetupWindowCloses(t *testing.T) {
	c := start(t)
	c.s.started = time.Now().Add(-time.Hour)
	c.want(403, "POST", "/api/setup", setupBody)
}

func TestGuessingIsLimited(t *testing.T) {
	c := start(t)
	c.want(200, "POST", "/api/setup", setupBody)
	for range 5 {
		c.want(403, "POST", "/api/login", `{"user":"admin","password":"falsch"}`)
	}
	c.want(429, "POST", "/api/login", setupBody)
}

func TestForeignSitesCannotPost(t *testing.T) {
	c := start(t)
	r := httptest.NewRequest("POST", "/api/setup", strings.NewReader(setupBody))
	w := httptest.NewRecorder()
	c.h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("status %d", w.Code)
	}
}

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
	c.want(200, "PUT", "/api/settings", `{"language":"de","smtpHost":"m"}`)
	if set, _ := c.s.S.GetSettings(); set.SMTPPassword != "geheim4" {
		t.Error("an empty password field must keep the saved one")
	}
	c.want(200, "PUT", "/api/settings", `{"language":"de","smtpHost":"other"}`)
	if set, _ := c.s.S.GetSettings(); set.SMTPPassword != "" {
		t.Error("a new server must not receive the old password")
	}
	c.want(403, "POST", "/api/targets/t1/emergency", `{"password":"falsch"}`)
	if out := c.want(200, "POST", "/api/targets/t1/emergency", `{"password":"langes-passwort"}`); !strings.Contains(out, "geheim3") || strings.Contains(out, "geheim1") {
		t.Error("the sheet needs the backup password and nothing else")
	}
}

func TestInputIsChecked(t *testing.T) {
	c := start(t)
	c.want(200, "POST", "/api/setup", setupBody)
	if err := c.s.S.Put(store.Targets, "t1", model.Target{ID: "t1", Name: "NAS", Type: "local"}); err != nil {
		t.Fatal(err)
	}
	job := func(change string) string {
		return `{"name":"x","mode":"stop","targets":["t1"],"projects":[{"id":"compose:a","selection":{"data":true}}]` + change + `}`
	}
	c.want(400, "POST", "/api/jobs", job(`,"cron":"99 * * * *"`))
	c.want(400, "POST", "/api/jobs", job(`,"mode":"x"`))
	c.want(400, "POST", "/api/jobs", job(`,"projects":[]`))
	c.want(400, "POST", "/api/jobs", job(`,"targets":[]`))
	c.want(200, "POST", "/api/jobs", job(`,"enabled":true,"cron":"0 3 * * *"`))
	if out := c.want(200, "GET", "/api/jobs", ""); !strings.Contains(out, `"nextRun":"`) {
		t.Errorf("next run missing: %s", out)
	}
	c.want(400, "DELETE", "/api/targets/t1", "")
	c.want(400, "GET", "/api/targets/t1/snapshots/--help/browse?path=/backup", "")
	c.want(400, "GET", "/api/targets/t1/snapshots/aaaaaaaa/browse?path=/etc", "")
	c.want(400, "GET", "/api/targets/t1/snapshots/aaaaaaaa/download?path=/backup/../etc/passwd", "")
	c.want(400, "POST", "/api/restore", `{"target":"t1","snapshot":"latest","data":true}`)
	c.want(400, "POST", "/api/restore", `{"target":"t1","snapshot":"aaaaaaaa","data":true,"pathMap":[{"from":"/a","to":"/"}]}`)
}
