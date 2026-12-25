// Paket server liefert die Weboberfläche und ihre Schnittstelle (JSON-API) aus.
package server

// bcrypt speichert Passwörter so, dass sie sich nicht zurückrechnen lassen.
import (
	"crypto/rand"   // sichere Zufallszahlen
	"encoding/hex"  // Daten als 0–9 und a–f schreiben
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"io/fs"         // Dateisystem allgemein
	"log"           // Meldungen ins Container-Protokoll
	"net"           // Netzwerkverbindungen
	"net/http"      // Webserver und Anfragen
	"strings"       // Texte durchsuchen und zerlegen
	"sync"          // gleichzeitige Zugriffe absichern
	"time"          // Uhrzeit und Dauer

	"golang.org/x/crypto/bcrypt" // Passwörter sicher speichern

	"github.com/Seven64/stackarche/internal/engine" // Sichern und Wiederherstellen
	"github.com/Seven64/stackarche/internal/store"  // Datenbank
)

const (
	cookieName  = "stackarche"     // Name des Anmelde-Cookies
	sessionTime = 12 * time.Hour   // so lange bleibt man ohne Aktivität angemeldet
	setupWindow = 15 * time.Minute // so lange nach dem Start ist die Ersteinrichtung möglich
	minPassword = 10               // kürzestes erlaubtes Passwort
)

// Server ist der Webteil von StackArche.
type Server struct {
	E       *engine.Engine // Kern
	S       *store.Store   // Datenbank
	Version string         // Versionsnummer für die Anzeige
	Secure  bool           // läuft über HTTPS

	started  time.Time            // Startzeit, wichtig für die Ersteinrichtung
	mu       sync.Mutex           // schützt die beiden Listen
	sessions map[string]time.Time // Anmeldungen: Kennung → gültig bis
	failures map[string]*failure  // Fehlversuche je Adresse
}

// failure zählt Fehlversuche einer Adresse.
type failure struct {
	count int       // Anzahl
	until time.Time // gesperrt bis
}

// admin ist der einzige Benutzer.
type admin struct {
	User string `json:"user"` // Benutzername
	Hash string `json:"hash"` // Prüfwert des Passworts, nicht das Passwort selbst
}

// New legt den Server an.
func New(e *engine.Engine, s *store.Store, version string, secure bool) *Server {
	return &Server{E: e, S: s, Version: version, Secure: secure, started: time.Now(), sessions: map[string]time.Time{}, failures: map[string]*failure{}}
}

// httpError ist ein Fehler mit HTTP-Status.
type httpError struct {
	code int    // Status, z. B. 404
	msg  string // Meldung für den Benutzer
}

// Error macht httpError zu einem normalen Go-Fehler.
func (e *httpError) Error() string { return e.msg }

// bad ist die Kurzform für „falsche Eingabe“ (400) in der eingestellten Sprache.
func (s *Server) bad(de, en string) error {
	return &httpError{http.StatusBadRequest, s.E.T(de, en)}
}

// handler bearbeitet eine Anfrage. Das Ergebnis wird automatisch zu JSON.
type handler func(w http.ResponseWriter, r *http.Request) (any, error)

// Handler liefert alle Adressen des Servers. ui enthält die fertige Weboberfläche.
func (s *Server) Handler(ui fs.FS) http.Handler {
	mux := http.NewServeMux()
	// open: ohne Anmeldung erreichbar. auth: nur nach Anmeldung.
	open := func(pattern string, h handler) { mux.Handle(pattern, s.api(h, false)) }
	auth := func(pattern string, h handler) { mux.Handle(pattern, s.api(h, true)) }

	// Diese vier Adressen braucht man, bevor man angemeldet ist.
	open("GET /api/status", s.status)
	open("POST /api/setup", s.setup)
	open("POST /api/login", s.login)
	open("POST /api/logout", s.logout)
	// Alle übrigen stehen in handlers.go.
	s.routes(auth)
	// Selbstprüfung für Docker.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	// Unbekannte API-Adressen als Fehler melden, nicht als Webseite.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, &httpError{http.StatusNotFound, "not found"})
	})
	// Alles andere sind Dateien der Weboberfläche.
	files := http.FileServerFS(ui)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Dateien unter /assets/ haben bei jeder Version einen neuen Namen und dürfen ein Jahr
		// zwischengespeichert werden. Der Rest wird immer neu geprüft.
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
	// Schutz für jede Antwort: nur eigene Skripte erlauben, nicht in fremde Seiten einbetten lassen, Dateiart
	// nicht raten, Herkunft nicht verraten.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

// api umhüllt eine Funktion mit Anmeldeprüfung, Schutz vor fremden Seiten und JSON-Ausgabe.
func (s *Server) api(h handler, needLogin bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Antworten der API nie zwischenspeichern.
		w.Header().Set("Cache-Control", "no-store")
		// Andere Webseiten können diese Kopfzeile nicht ohne Erlaubnis mitschicken. Fehlt sie, kommt die
		// Anfrage nicht von der eigenen Oberfläche.
		if r.Method != http.MethodGet && r.Header.Get("X-StackArche") == "" {
			writeError(w, &httpError{http.StatusForbidden, "missing X-StackArche header"})
			return
		}
		// Ohne gültige Anmeldung abweisen.
		if needLogin && !s.loggedIn(r) {
			writeError(w, &httpError{http.StatusUnauthorized, s.E.T("Bitte anmelden", "Please log in")})
			return
		}
		// Anfragen sind auf 1 MB begrenzt.
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		// Eigentliche Arbeit ausführen und Fehler melden.
		out, err := h(w, r)
		if err != nil {
			writeError(w, err)
			return
		}
		if out == nil {
			return // die Funktion hat selbst geantwortet, z. B. bei einem Download
		}
		// Ergebnis als JSON senden.
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(out); err != nil {
			log.Printf("write answer: %v", err)
		}
	})
}

// writeError meldet einen Fehler als JSON. Ohne eigenen Status gilt 422.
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

// read liest die JSON-Daten einer Anfrage ein.
func (s *Server) read(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return s.bad("Ungültige Anfrage", "Invalid request")
	}
	return nil
}

// okay ist die einfache Antwort {"ok": true}.
type okay struct {
	OK bool `json:"ok"`
}

// --- Anmeldung ---

// admin lädt den Benutzer. Der zweite Wert sagt, ob es ihn schon gibt.
func (s *Server) admin() (admin, bool, error) {
	var a admin
	ok, err := s.S.Get(store.Settings, "admin", &a)
	return a, ok, err
}

// loggedIn prüft das Cookie und verlängert eine gültige Anmeldung.
func (s *Server) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Unbekannt oder abgelaufen: Eintrag löschen.
	end, ok := s.sessions[c.Value]
	if !ok || time.Now().After(end) {
		delete(s.sessions, c.Value)
		return false
	}
	s.sessions[c.Value] = time.Now().Add(sessionTime)
	return true
}

// startSession meldet einen Browser an.
func (s *Server) startSession(w http.ResponseWriter) error {
	// Zufällige Kennung aus 32 Byte, nicht zu erraten.
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	token := hex.EncodeToString(b)
	s.mu.Lock()
	// Bei der Gelegenheit abgelaufene Anmeldungen entfernen.
	for k, end := range s.sessions {
		if time.Now().After(end) {
			delete(s.sessions, k)
		}
	}
	s.sessions[token] = time.Now().Add(sessionTime)
	s.mu.Unlock()
	// Cookie setzen: für Skripte unsichtbar und nie von fremden Seiten mitgeschickt.
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteStrictMode})
	return nil
}

// status sagt der Oberfläche, ob schon eingerichtet und angemeldet ist.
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
	// Angaben zum Rechner nur nach Anmeldung.
	if out["loggedIn"] == true {
		out["host"] = s.E.Host()
	}
	return out, nil
}

// credentials sind die Eingaben bei Einrichtung und Anmeldung.
type credentials struct {
	User     string `json:"user"`     // Benutzername
	Password string `json:"password"` // Passwort
	Language string `json:"language"` // Sprache, nur bei der Einrichtung
}

// savePassword prüft die Länge und speichert den Prüfwert. bcrypt beachtet höchstens 72 Zeichen.
func (s *Server) savePassword(user, password string) error {
	if len(password) < minPassword {
		return s.bad("Das Passwort braucht mindestens 10 Zeichen", "The password needs at least 10 characters")
	}
	if len(password) > 72 {
		return s.bad("Das Passwort darf höchstens 72 Zeichen haben", "The password may have at most 72 characters")
	}
	// Stufe 12 macht das Ausprobieren von Passwörtern absichtlich langsam.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return err
	}
	return s.S.Put(store.Settings, "admin", admin{User: user, Hash: string(hash)})
}

// setup richtet den Zugang beim ersten Start ein.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) (any, error) {
	var in credentials
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	// Sperren, damit nicht zwei Einrichtungen gleichzeitig durchkommen.
	s.mu.Lock()
	defer s.mu.Unlock()
	// Geht nur, solange es noch keinen Benutzer gibt.
	if _, exists, err := s.admin(); err != nil {
		return nil, err
	} else if exists {
		return nil, &httpError{http.StatusConflict, s.E.T("StackArche ist schon eingerichtet", "StackArche is already set up")}
	}
	// Nach 15 Minuten ist Schluss. Sonst könnte jemand anderes eine vergessene Installation übernehmen.
	if time.Since(s.started) > setupWindow {
		return nil, &httpError{http.StatusForbidden, s.E.T(
			"Aus Sicherheitsgründen geht die Einrichtung nur in den ersten 15 Minuten. Bitte den Container neu starten.",
			"For security, setup only works during the first 15 minutes. Please restart the container.")}
	}
	// Eingaben prüfen und speichern.
	in.User = strings.TrimSpace(in.User)
	if in.User == "" {
		return nil, s.bad("Bitte einen Benutzernamen eingeben", "Please enter a user name")
	}
	if err := s.savePassword(in.User, in.Password); err != nil {
		return nil, err
	}
	// Sprache übernehmen.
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
	// startSession braucht dieselbe Sperre, deshalb kurz freigeben.
	s.mu.Unlock()
	err := s.startSession(w)
	s.mu.Lock()
	return okay{true}, err
}

// allowed bremst das Erraten von Passwörtern je Adresse.
func (s *Server) allowed(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.failures[ip]
	// Erlaubt, wenn es keine Sperre gibt oder sie abgelaufen ist.
	return f == nil || time.Now().After(f.until)
}

// failed zählt einen Fehlversuch.
func (s *Server) failed(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Notbremse, damit die Liste nicht unbegrenzt wächst.
	if len(s.failures) > 10000 {
		s.failures = map[string]*failure{}
	}
	f := s.failures[ip]
	if f == nil {
		f = &failure{}
		s.failures[ip] = f
	}
	f.count++
	// Ab dem fünften Fehlversuch 1 Minute Sperre, danach jedes Mal doppelt so lang, höchstens 1 Stunde.
	if f.count >= 5 {
		f.until = time.Now().Add(min(time.Hour, time.Minute<<min(f.count-5, 6)))
	}
}

// clientIP liefert die Adresse des Browsers ohne Port.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// checkPassword prüft das Passwort und beachtet dabei die Sperre.
func (s *Server) checkPassword(r *http.Request, user *string, password string) error {
	ip := clientIP(r)
	if !s.allowed(ip) {
		return &httpError{http.StatusTooManyRequests, s.E.T("Zu viele Fehlversuche. Bitte später noch einmal versuchen.", "Too many failed attempts. Please try again later.")}
	}
	a, exists, err := s.admin()
	if err != nil {
		return err
	}
	// Passwort mit dem Prüfwert vergleichen.
	same := exists && bcrypt.CompareHashAndPassword([]byte(a.Hash), []byte(password)) == nil
	// Bei Fehlern nicht verraten, ob Name oder Passwort falsch war.
	if !same || (user != nil && *user != a.User) {
		s.failed(ip)
		return &httpError{http.StatusForbidden, s.E.T("Benutzername oder Passwort ist falsch", "Wrong user name or password")}
	}
	// Erfolg: Fehlversuche vergessen.
	s.mu.Lock()
	delete(s.failures, ip)
	s.mu.Unlock()
	return nil
}

// login meldet an.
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

// logout meldet ab: Eintrag löschen und Cookie im Browser entfernen.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteStrictMode})
	return okay{true}, nil
}

// changePassword ändert das Passwort. Das alte wird noch einmal verlangt.
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := s.read(r, &in); err != nil {
		return nil, err
	}
	// Das alte Passwort prüfen, auch hier mit Schutz vor Ausprobieren.
	if err := s.checkPassword(r, nil, in.Old); err != nil {
		return nil, err
	}
	// Neues Passwort für den vorhandenen Benutzer speichern.
	a, _, err := s.admin()
	if err != nil {
		return nil, err
	}
	if err := s.savePassword(a.User, in.New); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.sessions = map[string]time.Time{} // überall sonst abmelden
	s.mu.Unlock()
	return okay{true}, s.startSession(w)
}

// ResetPassword setzt ein neues Zufallspasswort für den vorhandenen Benutzer (Befehl reset-password).
func ResetPassword(s *store.Store) (user, password string, err error) {
	var a admin
	ok, err := s.Get(store.Settings, "admin", &a)
	if err != nil {
		return "", "", err
	}
	if !ok {
		return "", "", errors.New("StackArche is not set up yet")
	}
	// 9 zufällige Byte ergeben 18 Zeichen.
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	password = hex.EncodeToString(b)
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return "", "", err
	}
	// Nur das Passwort ändern, der Benutzername bleibt.
	a.Hash = string(hash)
	return a.User, password, s.Put(store.Settings, "admin", a)
}
