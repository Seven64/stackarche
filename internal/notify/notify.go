// Package notify reports finished runs by e-mail and webhook.
package notify

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/Seven64/stackarche/internal/model"
)

// Wanted reports whether the settings ask for a message about this run.
func Wanted(s model.Settings, r model.Run) bool {
	if s.WebhookURL == "" && s.SMTPHost == "" {
		return false
	}
	problem := r.Status == model.StatusFailed || r.Status == model.StatusWarning
	return s.NotifyOn == "always" || (s.NotifyOn == "problems" && problem)
}

// Text builds subject and body.
func Text(lang string, r model.Run, host string) (string, string) {
	de := lang != "en"
	status := map[string][2]string{
		model.StatusSuccess: {"erfolgreich", "successful"}, model.StatusWarning: {"mit Warnungen", "with warnings"},
		model.StatusFailed: {"fehlgeschlagen", "failed"}, model.StatusCanceled: {"abgebrochen", "canceled"},
	}
	kind := map[string][2]string{
		"backup": {"Backup", "Backup"}, "restore": {"Wiederherstellung", "Restore"}, "full-restore": {"Vollwiederherstellung", "Full restore"},
		"check": {"Prüfung", "Check"}, "delete": {"Löschen", "Deletion"}, "test": {"Testmeldung", "Test message"},
	}
	pick := func(v [2]string) string {
		if de {
			return v[0]
		}
		return v[1]
	}
	subject := fmt.Sprintf("StackArche %s: %s „%s“ %s", host, pick(kind[r.Kind]), r.Title, pick(status[r.Status]))
	var b strings.Builder
	b.WriteString(subject + "\n")
	if r.Message != "" {
		b.WriteString("\n" + r.Message + "\n")
	}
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

// Send delivers the message on every configured way.
func Send(s model.Settings, r model.Run, host string) error {
	subject, body := Text(s.Language, r, host)
	var errs []error
	if s.WebhookURL != "" {
		errs = append(errs, webhook(s.WebhookURL, subject, body, r))
	}
	if s.SMTPHost != "" {
		errs = append(errs, mail(s, subject, body))
	}
	return errors.Join(errs...)
}

func webhook(url, subject, body string, r model.Run) error {
	// "text" is read by Slack and Mattermost, "content" by Discord.
	raw, err := json.Marshal(map[string]any{"title": subject, "text": body, "content": body, "status": r.Status, "kind": r.Kind, "run": r})
	if err != nil {
		return err
	}
	c := http.Client{Timeout: 20 * time.Second}
	res, err := c.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		return errors.New("webhook: not reachable") // the address may contain a token
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("webhook: %s", res.Status)
	}
	return nil
}

func mail(s model.Settings, subject, body string) error {
	for _, v := range []string{s.SMTPFrom, s.SMTPTo} {
		if v == "" || strings.ContainsAny(v, "\r\n") {
			return errors.New("e-mail: sender or recipient is missing")
		}
	}
	addr := net.JoinHostPort(s.SMTPHost, strconv.Itoa(s.SMTPPort))
	d := net.Dialer{Timeout: 20 * time.Second}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	conf := &tls.Config{ServerName: s.SMTPHost}
	if s.SMTPPort == 465 {
		conn = tls.Client(conn, conf)
	}
	c, err := smtp.NewClient(conn, s.SMTPHost)
	if err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	defer c.Close()
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(conf); err != nil {
			return fmt.Errorf("e-mail: %w", err)
		}
	}
	if s.SMTPUser != "" {
		// PlainAuth refuses to send the password over an unencrypted connection.
		if err := c.Auth(smtp.PlainAuth("", s.SMTPUser, s.SMTPPassword, s.SMTPHost)); err != nil {
			return fmt.Errorf("e-mail: %w", err)
		}
	}
	if err := c.Mail(s.SMTPFrom); err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	for _, to := range strings.Split(s.SMTPTo, ",") {
		if err := c.Rcpt(strings.TrimSpace(to)); err != nil {
			return fmt.Errorf("e-mail: %w", err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		s.SMTPFrom, s.SMTPTo, mime.QEncoding.Encode("utf-8", subject), time.Now().Format(time.RFC1123Z), strings.ReplaceAll(body, "\n", "\r\n"))
	if err := w.Close(); err != nil {
		return fmt.Errorf("e-mail: %w", err)
	}
	return c.Quit()
}
