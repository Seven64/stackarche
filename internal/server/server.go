// Package server offers the web interface and its JSON API.
package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Seven64/stackarche/internal/engine"
	"github.com/Seven64/stackarche/internal/store"
)

const (
	cookieName  = "stackarche"
	sessionTime = 12 * time.Hour
	setupWindow = 15 * time.Minute
	minPassword = 10
)

// Server is the HTTP side of StackArche.
type Server struct {
	E       *engine.Engine
	S       *store.Store
	Version string
	Secure  bool // served over HTTPS

	started  time.Time
	mu       sync.Mutex
	sessions map[string]time.Time
	failures map[string]*failure
}

type failure struct {
	count int
	until time.Time
}

type admin struct {
	User string `json:"user"`
	Hash string `json:"hash"`
}

// New creates the server.
func New(e *engine.Engine, s *store.Store, version string, secure bool) *Server {
	return &Server{E: e, S: s, Version: version, Secure: secure, started: time.Now(), sessions: map[string]time.Time{}, failures: map[string]*failure{}}
}

// httpError is an error with a status code.
type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func (s *Server) bad(de, en string) error {
	return &httpError{http.StatusBadRequest, s.E.T(de, en)}
}

type handler func(w http.ResponseWriter, r *http.Request) (any, error)

// Handler returns all routes. ui holds the built web interface.
func (s *Server) Handler(ui fs.FS) http.Handler {
	mux := http.NewServeMux()
	open := func(pattern string, h handler) { mux.Handle(pattern, s.api(h, false)) }
	auth := func(pattern string, h handler) { mux.Handle(pattern, s.api(h, true)) }

	open("GET /api/status", s.status)
	open("POST /api/setup", s.setup)
	open("POST /api/login", s.login)
	open("POST /api/logout", s.logout)
	s.routes(auth)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, &httpError{http.StatusNotFound, "not found"})
	})
	files := http.FileServerFS(ui)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

// api wraps a handler with login check, request protection and JSON output.
func (s *Server) api(h handler, needLogin bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Other websites cannot send this header without permission.
		if r.Method != http.MethodGet && r.Header.Get("X-StackArche") == "" {
			writeError(w, &httpError{http.StatusForbidden, "missing X-StackArche header"})
			return
		}
		if needLogin && !s.loggedIn(r) {
			writeError(w, &httpError{http.StatusUnauthorized, s.E.T("Bitte anmelden", "Please log in")})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		out, err := h(w, r)
		if err != nil {
			writeError(w, err)
			return
		}
		if out == nil {
			return // the handler wrote its own answer
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(out); err != nil {
			log.Printf("write answer: %v", err)
		}
	})
}

func writeError(w http.ResponseWriter, err error) {
	code := http.StatusUnprocessableEntity
	var h *httpError
	if errors.As(err, &h) {
		code = h.code
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func (s *Server) read(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return s.bad("Ungültige Anfrage", "Invalid request")
	}
	return nil
}

type okay struct {
	OK bool `json:"ok"`
}

// --- login ---

func (s *Server) admin() (admin, bool, error) {
	var a admin
	ok, err := s.S.Get(store.Settings, "admin", &a)
	return a, ok, err
}

func (s *Server) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	end, ok := s.sessions[c.Value]
	if !ok || time.Now().After(end) {
		delete(s.sessions, c.Value)
		return false
	}
	s.sessions[c.Value] = time.Now().Add(sessionTime)
	return true
}

func (s *Server) startSession(w http.ResponseWriter) error {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	token := hex.EncodeToString(b)
	s.mu.Lock()
	for k, end := range s.sessions {
		if time.Now().After(end) {
			delete(s.sessions, k)
		}
	}
	s.sessions[token] = time.Now().Add(sessionTime)
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteStrictMode})
	return nil
}

func (s *Server) status(_ http.ResponseWriter, r *http.Request) (any, error) {
	_, exists, err := s.admin()
	if err != nil {
		return nil, err
	}
	set, err := s.S.GetSettings()
	if err != nil {
		return nil, err
	}
	out := map[string]any{"setup": !exists, "loggedIn": s.loggedIn(r), "language": set.Language, "version": s.Version, "https": s.Secure}
	if out["loggedIn"] == true {
		out["host"] = s.E.Host()
	}
	return out, nil
}

type credentials struct {
	User     string `json:"user"`
	Password string `json:"password"`
	Language string `json:"language"`
}

func (s *Server) savePassword(user, password string) error {
	if len(password) < minPassword {
		return s.bad("Das Passwort braucht mindestens 10 Zeichen", "The password needs at least 10 characters")
	}
	if len(password) > 72 {
		return s.bad("Das Passwort darf höchstens 72 Zeichen haben", "The password may have at most 72 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return err
	}
	return s.S.Put(store.Settings, "admin", admin{User: user, Hash: string(hash)})
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) (any, error) {
	var in credentials
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists, err := s.admin(); err != nil {
		return nil, err
	} else if exists {
		return nil, &httpError{http.StatusConflict, s.E.T("StackArche ist schon eingerichtet", "StackArche is already set up")}
	}
	if time.Since(s.started) > setupWindow {
		return nil, &httpError{http.StatusForbidden, s.E.T(
			"Aus Sicherheitsgründen geht die Einrichtung nur in den ersten 15 Minuten. Bitte den Container neu starten.",
			"For security, setup only works during the first 15 minutes. Please restart the container.")}
	}
	in.User = strings.TrimSpace(in.User)
	if in.User == "" {
		return nil, s.bad("Bitte einen Benutzernamen eingeben", "Please enter a user name")
	}
	if err := s.savePassword(in.User, in.Password); err != nil {
		return nil, err
	}
	if in.Language == "en" || in.Language == "de" {
		set, err := s.S.GetSettings()
		if err != nil {
			return nil, err
		}
		set.Language = in.Language
		if err := s.S.Put(store.Settings, "global", set); err != nil {
			return nil, err
		}
		s.E.SetLanguage(in.Language)
	}
	s.mu.Unlock()
	err := s.startSession(w)
	s.mu.Lock()
	return okay{true}, err
}

// allowed limits password guessing per address.
func (s *Server) allowed(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.failures[ip]
	return f == nil || time.Now().After(f.until)
}

func (s *Server) failed(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) > 10000 {
		s.failures = map[string]*failure{}
	}
	f := s.failures[ip]
	if f == nil {
		f = &failure{}
		s.failures[ip] = f
	}
	f.count++
	if f.count >= 5 {
		f.until = time.Now().Add(min(time.Hour, time.Minute<<min(f.count-5, 6)))
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// checkPassword verifies the admin password with the guessing limit applied.
func (s *Server) checkPassword(r *http.Request, user *string, password string) error {
	ip := clientIP(r)
	if !s.allowed(ip) {
		return &httpError{http.StatusTooManyRequests, s.E.T("Zu viele Fehlversuche. Bitte später noch einmal versuchen.", "Too many failed attempts. Please try again later.")}
	}
	a, exists, err := s.admin()
	if err != nil {
		return err
	}
	same := exists && bcrypt.CompareHashAndPassword([]byte(a.Hash), []byte(password)) == nil
	if !same || (user != nil && *user != a.User) {
		s.failed(ip)
		return &httpError{http.StatusForbidden, s.E.T("Benutzername oder Passwort ist falsch", "Wrong user name or password")}
	}
	s.mu.Lock()
	delete(s.failures, ip)
	s.mu.Unlock()
	return nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) (any, error) {
	var in credentials
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	in.User = strings.TrimSpace(in.User)
	if err := s.checkPassword(r, &in.User, in.Password); err != nil {
		return nil, err
	}
	return okay{true}, s.startSession(w)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteStrictMode})
	return okay{true}, nil
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	if err := s.checkPassword(r, nil, in.Old); err != nil {
		return nil, err
	}
	a, _, err := s.admin()
	if err != nil {
		return nil, err
	}
	if err := s.savePassword(a.User, in.New); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.sessions = map[string]time.Time{} // log out everywhere else
	s.mu.Unlock()
	return okay{true}, s.startSession(w)
}

// ResetPassword sets a new random password for the existing user.
func ResetPassword(s *store.Store) (user, password string, err error) {
	var a admin
	ok, err := s.Get(store.Settings, "admin", &a)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", errors.New("StackArche is not set up yet")
	}
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	password = hex.EncodeToString(b)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return "", "", err
	}
	a.Hash = string(hash)
	return a.User, password, s.Put(store.Settings, "admin", a)
}
