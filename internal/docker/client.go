// Paket docker ist ein kleiner Zugang zur Docker-API. Einstellungen von Containern bleiben unverändertes
// JSON, damit auch Felder, die StackArche nicht kennt, eine Wiederherstellung überstehen.
package docker

// Benutzte Pakete der Go-Standardbibliothek.
import (
	"bytes"         // Daten im Arbeitsspeicher
	"context"       // Abbruch und Fristen weitergeben
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"fmt"           // Texte zusammensetzen
	"io"            // Datenströme
	"net"           // Netzwerkverbindungen
	"net/http"      // Webserver und Anfragen
	"net/url"       // Webadressen
	"strconv"       // Zahlen und Texte umwandeln
	"strings"       // Texte durchsuchen und zerlegen
	"sync"          // gleichzeitige Zugriffe absichern
	"time"          // Uhrzeit und Dauer
)

// maxAPI ist die neueste API-Version, für die dieser Zugang geschrieben wurde.
const maxAPI = "1.51"

// Client spricht mit einer Docker-Installation.
type Client struct {
	http *http.Client // schickt die Anfragen
	base string       // Anfang jeder Adresse, z. B. http://docker

	mu  sync.Mutex // schützt ver, wenn mehrere Anfragen gleichzeitig laufen
	ver string     // ausgehandelte API-Version, leer bis zur ersten Anfrage
}

// APIError ist eine Fehlerantwort von Docker.
type APIError struct {
	Status  int    // HTTP-Status, z. B. 404
	Message string // Text der Meldung
}

// Error macht APIError zu einem normalen Go-Fehler. Angezeigt wird der Text von Docker.
func (e *APIError) Error() string { return e.Message }

// IsNotFound sagt, ob der Fehler ein „gibt es nicht“ (404) von Docker ist.
func IsNotFound(err error) bool {
	// errors.As sucht auch in verpackten Fehlern nach einem APIError.
	var a *APIError
	return errors.As(err, &a) && a.Status == http.StatusNotFound
}

// New legt einen Zugang für unix:///pfad oder tcp://host:port an.
func New(host string) (*Client, error) {
	// Ohne Angabe gilt der übliche Docker-Socket.
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	// Adresse in Art (unix, tcp) und Ziel zerlegen.
	scheme, addr, ok := strings.Cut(host, "://")
	if !ok {
		return nil, fmt.Errorf("invalid docker host %q", host)
	}
	// Einstellungen der Verbindung: höchstens 8 freie Verbindungen offen halten, ungenutzte nach 30 Sekunden
	// schließen, nichts komprimieren.
	tr := &http.Transport{MaxIdleConns: 8, IdleConnTimeout: 30 * time.Second, DisableCompression: true}
	c := &Client{http: &http.Client{Transport: tr}}
	switch scheme {
	// Unix-Socket: Egal welche Adresse angefragt wird, die Verbindung geht immer zur Socket-Datei. „docker“
	// in base ist nur ein Platzhalter.
	case "unix":
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", addr)
		}
		c.base = "http://docker"
	// Docker über das Netzwerk, zum Beispiel für Tests.
	case "tcp", "http":
		c.base = "http://" + addr
	// Andere Arten kennt StackArche nicht.
	default:
		return nil, fmt.Errorf("unsupported docker host %q", host)
	}
	return c, nil
}

// older sagt, ob Version a älter ist als Version b („1.9“ ist älter als „1.10“).
func older(a, b string) bool {
	// parse zerlegt „1.51“ in die Zahlen 1 und 51.
	parse := func(s string) (int, int) {
		x, y, _ := strings.Cut(s, ".")
		major, _ := strconv.Atoi(x)
		minor, _ := strconv.Atoi(y)
		return major, minor
	}
	a1, a2 := parse(a)
	b1, b2 := parse(b)
	// Zuerst die Hauptnummer vergleichen, bei Gleichstand die zweite Zahl.
	return a1 < b1 || (a1 == b1 && a2 < b2)
}

// APIVersion handelt die Version einmal aus: die von Docker, aber höchstens maxAPI.
func (c *Client) APIVersion(ctx context.Context) (string, error) {
	// Sperren, damit gleichzeitige Anfragen nicht doppelt aushandeln.
	c.mu.Lock()
	defer c.mu.Unlock()
	// Schon bekannt: sofort zurückgeben.
	if c.ver != "" {
		return c.ver, nil
	}
	// Höchstens 10 Sekunden auf Docker warten.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// /_ping ist die einfachste Anfrage und braucht noch keine Versionsnummer.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/_ping", nil)
	if err != nil {
		return "", err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("docker is not reachable: %w", err)
	}
	defer res.Body.Close()
	// Docker nennt seine Version in der Kopfzeile Api-Version.
	v := res.Header.Get("Api-Version")
	if v == "" {
		return "", fmt.Errorf("docker did not report an API version (status %d)", res.StatusCode)
	}
	// Ist Docker neuer als maxAPI, wird trotzdem maxAPI benutzt. Neuere Docker-Versionen verstehen die alte.
	if older(maxAPI, v) {
		v = maxAPI
	}
	// Für alle weiteren Anfragen merken.
	c.ver = v
	return v, nil
}

// request schickt eine Anfrage und gibt die offene Antwort zurück. Ab Status 400 wird daraus ein Fehler.
func (c *Client) request(ctx context.Context, method, path string, q url.Values, body io.Reader, contentType string) (*http.Response, error) {
	ver, err := c.APIVersion(ctx)
	if err != nil {
		return nil, err
	}
	// Vollständige Adresse bauen: Anfang, Version, Pfad und gegebenenfalls Parameter.
	u := c.base + "/v" + ver + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	// Anfrage vorbereiten. Bricht ctx ab, bricht auch die Anfrage ab.
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// Abschicken.
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	// Fehlerantwort: höchstens 64 KB davon lesen.
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		// Docker verpackt den Text normalerweise als {"message": "..."}.
		var m struct {
			Message string `json:"message"`
		}
		// Ist es kein solches JSON, wird der rohe Text genommen.
		if json.Unmarshal(raw, &m) != nil || m.Message == "" {
			m.Message = strings.TrimSpace(string(raw))
		}
		// Fehlt auch der, bleibt der HTTP-Status als Meldung.
		if m.Message == "" {
			m.Message = res.Status
		}
		return nil, &APIError{Status: res.StatusCode, Message: m.Message}
	}
	// Erfolg: Wer aufruft, muss die Antwort lesen und schließen.
	return res, nil
}

// call schickt JSON und liest eine JSON-Antwort nach out ein (falls out nicht nil ist).
func (c *Client) call(ctx context.Context, method, path string, q url.Values, in, out any) error {
	var body io.Reader
	ct := ""
	// Eingabedaten, falls vorhanden, in JSON umwandeln.
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ct = bytes.NewReader(raw), "application/json"
	}
	// Anfrage ausführen, Fehler unverändert weitergeben.
	res, err := c.request(ctx, method, path, q, body, ct)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// Interessiert die Antwort nicht, wird sie trotzdem zu Ende gelesen. Nur dann kann Go die Verbindung
	// wiederverwenden.
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	// Antwort in die übergebene Struktur einlesen.
	return json.NewDecoder(res.Body).Decode(out)
}
