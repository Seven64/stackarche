// Paket notify meldet beendete Läufe per E-Mail und Webhook.
package notify

// Standardbibliothek: net/smtp verschickt E-Mails, net/http ruft den Webhook auf.
import (
	"bytes"         // Daten im Arbeitsspeicher
	"crypto/tls"    // verschlüsselte Verbindungen
	"encoding/json" // JSON lesen und schreiben
	"errors"        // Fehler erkennen und verbinden
	"fmt"           // Texte zusammensetzen
	"mime"          // Umlaute in E-Mail-Kopfzeilen
	"net"           // Netzwerkverbindungen
	"net/http"      // Webserver und Anfragen
	"net/smtp"      // E-Mails verschicken
	"strconv"       // Zahlen und Texte umwandeln
	"strings"       // Texte durchsuchen und zerlegen
	"time"          // Uhrzeit und Dauer

	"github.com/Seven64/stackarche/internal/model" // gemeinsame Datentypen
)

// Wanted sagt, ob zu diesem Lauf eine Meldung gewünscht ist.
func Wanted(s model.Settings, r model.Run) bool {
	// Weder Webhook noch Mailserver eingerichtet: keine Meldung.
	if s.WebhookURL == "" && s.SMTPHost == "" {
		return false
	}
	// Als Problem gelten Fehler und Warnungen.
	problem := r.Status == model.StatusFailed || r.Status == model.StatusWarning
	return s.NotifyOn == "always" || (s.NotifyOn == "problems" && problem)
}

// Text baut Betreff und Inhalt der Meldung.
func Text(lang string, r model.Run, host string) (string, string) {
	// Alles außer en gilt als Deutsch.
	de := lang != "en"
	// Übersetzung der Zustände: zuerst Deutsch, dann Englisch.
	status := map[string][2]string{
		model.StatusSuccess: {"erfolgreich", "successful"}, model.StatusWarning: {"mit Warnungen", "with warnings"},
		model.StatusFailed: {"fehlgeschlagen", "failed"}, model.StatusCanceled: {"abgebrochen", "canceled"},
	}
	// Übersetzung der Arten von Läufen.
	kind := map[string][2]string{
		"backup": {"Backup", "Backup"}, "restore": {"Wiederherstellung", "Restore"}, "full-restore": {"Vollwiederherstellung", "Full restore"},
		"check": {"Prüfung", "Check"}, "delete": {"Löschen", "Deletion"}, "test": {"Testmeldung", "Test message"},
	}
	// pick wählt aus einem Paar die passende Sprache.
	pick := func(v [2]string) string {
		if de {
			return v[0]
		}
		return v[1]
	}
	// Betreff, zum Beispiel: StackArche nas: Backup „Nachts“ erfolgreich
	subject := fmt.Sprintf("StackArche %s: %s „%s“ %s", host, pick(kind[r.Kind]), r.Title, pick(status[r.Status]))
	// Der Inhalt beginnt mit dem Betreff, danach folgt die Gesamtmeldung, falls es eine gibt.
	var b strings.Builder
	b.WriteString(subject + "\n")
	if r.Message != "" {
		b.WriteString("\n" + r.Message + "\n")
	}
	// Eine Zeile je Projekt: Name, Ziel, Zustand und gegebenenfalls der Fehlertext.
	for _, i := range r.Items {
		fmt.Fprintf(&b, "\n- %s", i.Name)
		if i.Target != "" {
			b.WriteString(" → " + i.Target)
		}
		b.WriteString(": " + pick(status[i.Status]))
		if i.Message != "" {
			b.WriteString(" (" + i.Message + ")")
		}
	}
	return subject, b.String()
}

// Send verschickt die Meldung auf allen eingerichteten Wegen. Fällt einer aus, wird der andere trotzdem
// versucht.
func Send(s model.Settings, r model.Run, host string) error {
	subject, body := Text(s.Language, r, host)
	var errs []error
	if s.WebhookURL != "" {
		errs = append(errs, webhook(s.WebhookURL, subject, body, r))
	}
	if s.SMTPHost != "" {
		errs = append(errs, mail(s, subject, body))
	}
	// Alle Fehler zusammenfassen. Ohne Fehler kommt nil heraus.
	return errors.Join(errs...)
}

// webhook schickt die Meldung als JSON an eine Adresse.
func webhook(url, subject, body string, r model.Run) error {
	// „text“ lesen Slack und Mattermost, „content“ liest Discord.
	raw, err := json.Marshal(map[string]any{"title": subject, "text": body, "content": body, "status": r.Status, "kind": r.Kind, "run": r})
	if err != nil {
		return err
	}
	// Nach 20 Sekunden aufgeben.
	c := http.Client{Timeout: 20 * time.Second}
	res, err := c.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		return errors.New("webhook: not reachable") // Ursache weglassen: Die Adresse kann ein geheimes Kennwort enthalten.
	}
	res.Body.Close()
	// Alles ab Status 300 gilt als nicht zugestellt.
	if res.StatusCode >= 300 {
		return fmt.Errorf("webhook: %s", res.Status)
	}
	return nil
}

// mail verschickt die Meldung über den eingestellten Mailserver.
func mail(s model.Settings, subject, body string) error {
	// Absender und Empfänger müssen da sein und dürfen keinen Zeilenumbruch enthalten. Sonst ließen sich
	// fremde Kopfzeilen einschleusen.
	for _, v := range []string{s.SMTPFrom, s.SMTPTo} {
		if v == "" || strings.ContainsAny(v, "\r\n") {
			return errors.New("e-mail: sender or recipient is missing")
		}
	}
	// Verbindung aufbauen, höchstens 20 Sekunden lang.
	addr := net.JoinHostPort(s.SMTPHost, strconv.Itoa(s.SMTPPort))
	d := net.Dialer{Timeout: 20 * time.Second}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	defer conn.Close()
	// Der ganze Versand darf eine Minute dauern.
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	// Das Zertifikat muss zum Namen des Mailservers passen.
	conf := &tls.Config{ServerName: s.SMTPHost}
	// Port 465 ist von Anfang an verschlüsselt.
	if s.SMTPPort == 465 {
		conn = tls.Client(conn, conf)
	}
	// Gespräch mit dem Mailserver beginnen.
	c, err := smtp.NewClient(conn, s.SMTPHost)
	if err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	defer c.Close()
	// Auf anderen Ports wird verschlüsselt, sobald der Server STARTTLS anbietet.
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(conf); err != nil {
			return fmt.Errorf("e-mail: %w", err)
		}
	}
	// Nur anmelden, wenn ein Benutzer eingetragen ist.
	if s.SMTPUser != "" {
		// PlainAuth weigert sich, das Passwort über eine unverschlüsselte Verbindung zu schicken.
		if err := c.Auth(smtp.PlainAuth("", s.SMTPUser, s.SMTPPassword, s.SMTPHost)); err != nil {
			return fmt.Errorf("e-mail: %w", err)
		}
	}
	// Absender nennen.
	if err := c.Mail(s.SMTPFrom); err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	// Jeden Empfänger einzeln nennen.
	for _, to := range strings.Split(s.SMTPTo, ",") {
		if err := c.Rcpt(strings.TrimSpace(to)); err != nil {
			return fmt.Errorf("e-mail: %w", err)
		}
	}
	// Jetzt folgt die eigentliche Nachricht.
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	// Kopfzeilen, Leerzeile, Inhalt. E-Mail verlangt Zeilenenden aus Wagenrücklauf und Zeilenvorschub, und
	// der Betreff wird wegen der Umlaute kodiert.
	fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		s.SMTPFrom, s.SMTPTo, mime.QEncoding.Encode("utf-8", subject), time.Now().Format(time.RFC1123Z), strings.ReplaceAll(body, "\n", "\r\n"))
	// Abschließen: Erst jetzt nimmt der Server die Mail an.
	if err := w.Close(); err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	// Verabschieden.
	return c.Quit()
}
