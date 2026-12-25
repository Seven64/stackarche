// Programm stackarche: sichert Docker-Projekte und stellt sie wieder her, bedient über eine Webseite. Hier
// startet alles. Je nach erstem Wort nach dem Programmnamen läuft der Webserver, ein Hilfsbefehl, die
// Selbstprüfung oder das Zurücksetzen des Passworts.
package main

// Benutzte Pakete: oben die Standardbibliothek von Go, unten die eigenen Teile von StackArche.
import (
	"context"          // Abbruch und Fristen weitergeben
	"crypto/ecdsa"     // Schlüssel für HTTPS
	"crypto/elliptic"  // Kurven für Schlüssel
	"crypto/rand"      // sichere Zufallszahlen
	"crypto/tls"       // verschlüsselte Verbindungen
	"crypto/x509"      // Zertifikate
	"crypto/x509/pkix" // Namen in Zertifikaten
	"encoding/pem"     // Textform von Schlüsseln und Zertifikaten
	"errors"           // Fehler erkennen und verbinden
	"fmt"              // Texte zusammensetzen
	"io/fs"            // Dateisystem allgemein
	"log"              // Meldungen ins Container-Protokoll
	"math/big"         // sehr große Zahlen
	"net/http"         // Webserver und Anfragen
	"os"               // Dateien, Umgebung, Programmende
	"os/signal"        // auf „Beenden“ reagieren
	"path/filepath"    // Pfade des Betriebssystems
	"syscall"          // Aufrufe des Betriebssystems
	"time"             // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/docker"    // Zugang zu Docker
	"github.com/Seven64/stackarche/internal/engine"    // Sichern und Wiederherstellen
	"github.com/Seven64/stackarche/internal/helpercmd" // Befehle im Hilfscontainer
	"github.com/Seven64/stackarche/internal/server"    // Weboberfläche und API
	"github.com/Seven64/stackarche/internal/store"     // Datenbank
	"github.com/Seven64/stackarche/web"                // eingebaute Weboberfläche
)

// version wird beim Bauen des Images gesetzt (siehe Dockerfile). Ohne Angabe steht hier „dev“.
var version = "dev"

// env liest eine Umgebungsvariable und nimmt den Ersatzwert, wenn sie leer ist oder fehlt.
func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// main entscheidet anhand des ersten Arguments, was getan wird.
func main() {
	// Jede Logzeile beginnt mit Datum und Uhrzeit.
	log.SetFlags(log.LstdFlags)
	// Ohne Argument läuft der Webserver.
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	// err sammelt den Fehler des gewählten Befehls ein und wird am Ende einmal ausgewertet.
	var err error
	switch cmd {
	// Normalbetrieb: Webserver und Zeitpläne.
	case "serve":
		err = serve()
	// Hilfsbefehle, die nur innerhalb der Hilfscontainer laufen. Ihr Rückgabewert wird direkt der Exit-Code.
	case "internal":
		os.Exit(helpercmd.Run(os.Args[2:]))
	// Fragt den laufenden Server, ob er antwortet. Docker ruft das regelmäßig auf.
	case "healthcheck":
		err = healthcheck()
	// Setzt ein neues Passwort, falls man sich ausgesperrt hat.
	case "reset-password":
		err = resetPassword()
	// Gibt nur die Versionsnummer aus.
	case "version":
		fmt.Println(version)
	// Alles andere ist ein Tippfehler. Die erlaubten Befehle werden genannt.
	default:
		err = fmt.Errorf("unknown command %q (serve, reset-password, version)", cmd)
	}
	// Bei einem Fehler: Meldung ins Log schreiben und mit Exit-Code 1 enden.
	if err != nil {
		log.Fatal(err)
	}
}

// Einstellungen aus Umgebungsvariablen: Datenordner, HTTPS an oder aus, Port.
func dataDir() string { return env("STACKARCHE_DATA", "/data") }
func useHTTPS() bool  { return env("STACKARCHE_HTTPS", "false") == "true" }
func port() string    { return env("STACKARCHE_PORT", "8787") }

// serve startet den Webserver und läuft, bis Docker den Container stoppt.
func serve() error {
	// ctx wird beendet, sobald Strg+C oder das Stoppsignal von Docker (SIGTERM) kommt.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Datenbank öffnen oder beim ersten Start anlegen. Beim Verlassen wird sie geschlossen.
	db, err := store.Open(dataDir())
	if err != nil {
		return err
	}
	defer db.Close()
	// Verbindung zu Docker vorbereiten. Ohne DOCKER_HOST wird der übliche Socket benutzt.
	d, err := docker.New(os.Getenv("DOCKER_HOST"))
	if err != nil {
		return err
	}
	// Den Kern anlegen, der sichert und wiederherstellt.
	e, err := engine.New(ctx, d, db)
	if err != nil {
		return err
	}
	// Aufräumen nach einem Absturz, Zeitpläne laden und die Warteschlange starten.
	if err := e.Start(ctx); err != nil {
		return err
	}
	// Die ins Programm eingebaute Weboberfläche liegt im Unterordner „dist“.
	ui, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	// Webserver einrichten. Die Zeitgrenzen verhindern, dass hängende Verbindungen ewig offen bleiben.
	srv := &http.Server{
		Addr:              ":" + port(),
		Handler:           server.New(e, db, version, useHTTPS()).Handler(ui),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	// Über diesen Kanal meldet der Webserver, wenn er nicht starten kann oder abbricht.
	fail := make(chan error, 1)
	// Der Webserver läuft nebenher, damit serve gleichzeitig auf das Stoppsignal warten kann.
	go func() {
		// Ohne HTTPS: einfach auf dem Port lauschen.
		if !useHTTPS() {
			log.Printf("StackArche %s listens on http://0.0.0.0:%s", version, port())
			fail <- srv.ListenAndServe()
			return
		}
		// Mit HTTPS: Zertifikat laden oder beim ersten Mal selbst erzeugen.
		cert, key, err := certificate(filepath.Join(dataDir(), "tls"))
		if err != nil {
			fail <- err
			return
		}
		// Veraltete Verschlüsselung (älter als TLS 1.2) wird abgelehnt.
		srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		log.Printf("StackArche %s listens on https://0.0.0.0:%s", version, port())
		fail <- srv.ListenAndServeTLS(cert, key)
	}()
	// Warten, bis entweder der Webserver ausfällt oder das Stoppsignal kommt.
	select {
	case err := <-fail:
		return err
	case <-ctx.Done():
	}
	// Geordnet beenden: Laufende Vorgänge bekommen 100 Sekunden, um angehaltene Container wieder zu starten.
	log.Print("stopping; halted containers are started again")
	e.Shutdown(100 * time.Second)
	// Danach hat der Webserver noch 5 Sekunden, um offene Anfragen abzuschließen.
	end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Eine abgelaufene Frist ist hier kein Fehler, alles andere schon.
	if err := srv.Shutdown(end); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

// healthcheck ruft die eigene Adresse /healthz auf und meldet einen Fehler, wenn sie nicht mit 200 antwortet.
func healthcheck() error {
	// http oder https, passend zur Einstellung.
	scheme := "http"
	if useHTTPS() {
		scheme = "https"
	}
	// Es wird nur der eigene Prozess gefragt, deshalb darf das selbst erzeugte Zertifikat ungeprüft bleiben.
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	// Anfrage an den eigenen Rechner schicken.
	res, err := c.Get(scheme + "://127.0.0.1:" + port() + "/healthz")
	if err != nil {
		return err
	}
	// Antwort am Ende immer schließen, damit die Verbindung frei wird.
	defer res.Body.Close()
	// Nur Status 200 gilt als gesund.
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}

// resetPassword setzt ein neues Zufallspasswort und zeigt es im Terminal an.
func resetPassword() error {
	// Dieselbe Datenbank wie der laufende Server öffnen.
	db, err := store.Open(dataDir())
	if err != nil {
		return err
	}
	defer db.Close()
	// Das eigentliche Zurücksetzen erledigt das Paket server.
	user, password, err := server.ResetPassword(db)
	if err != nil {
		return err
	}
	// Benutzername und neues Passwort ausgeben.
	fmt.Printf("User:         %s\nNew password: %s\n", user, password)
	return nil
}

// certificate liefert die Zertifikatsdateien aus dir und erzeugt ein eigenes Paar, wenn noch keines da ist.
// Eigene Zertifikate kann man unter denselben Namen ablegen.
func certificate(dir string) (cert, key string, err error) {
	// Feste Dateinamen: Zertifikat und geheimer Schlüssel.
	cert, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	// Gibt es das Zertifikat schon, wird es unverändert benutzt.
	if _, err := os.Stat(cert); err == nil {
		return cert, key, nil
	}
	// Ordner anlegen, auf den nur der eigene Benutzer zugreifen darf (0700).
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	// Geheimen Schlüssel erzeugen (elliptische Kurve P-256).
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	// Zufällige Seriennummer mit bis zu 120 Bit.
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return "", "", err
	}
	// Inhalt des Zertifikats: Name, gültig ab vor einer Stunde (falls Uhren abweichen) für 10 Jahre, nur für
	// Webserver.
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "StackArche"}, DNSNames: []string{"stackarche", "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	// Das Zertifikat mit dem eigenen Schlüssel unterschreiben („selbst signiert“).
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", "", err
	}
	// Schlüssel in ein übliches Dateiformat umwandeln.
	raw, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", err
	}
	// Schlüssel speichern, nur für den eigenen Benutzer lesbar (0600).
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), 0o600); err != nil {
		return "", "", err
	}
	// Zuletzt das Zertifikat speichern. Es ist öffentlich und darf lesbar sein (0644).
	return cert, key, os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}
