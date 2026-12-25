package docker

// Benutzte Pakete der Go-Standardbibliothek.
import (
	"encoding/binary" // Zahlen in Bytes umwandeln
	"errors"          // Fehler erkennen und verbinden
	"fmt"             // Texte zusammensetzen
	"io"              // Datenströme
)

// Demux trennt Dockers gemischten Datenstrom in normale Ausgabe (stdout) und Fehlerausgabe (stderr).
func Demux(r io.Reader, stdout, stderr io.Writer) error {
	// Vor jedem Stück stehen 8 Byte: Byte 0 nennt die Art, Byte 4 bis 7 die Länge.
	var head [8]byte
	for {
		// Kopf lesen. Endet der Strom genau hier, ist alles angekommen.
		if _, err := io.ReadFull(r, head[:]); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		// Ziel anhand der Art wählen: 0 und 1 sind normale Ausgabe, 2 ist Fehlerausgabe.
		w := stdout
		switch head[0] {
		case 0, 1:
		case 2:
			w = stderr
		default:
			return fmt.Errorf("unexpected stream type %d", head[0])
		}
		// Ohne Empfänger wird das Stück verworfen, aber trotzdem gelesen.
		if w == nil {
			w = io.Discard
		}
		// Genau so viele Bytes weitergeben, wie im Kopf angekündigt sind.
		if _, err := io.CopyN(w, r, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return err
		}
	}
}

// Tail behält nur die letzten Max Bytes, die hineingeschrieben werden. So bleibt von langen Fehlerausgaben
// das Ende übrig.
type Tail struct {
	Max int    // Höchstmenge in Byte
	buf []byte // der bisher behaltene Text
}

// Write hängt neue Daten an und wirft den Anfang weg, sobald es zu viel wird.
func (t *Tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.Max {
		// In einen neuen Speicherbereich kopieren, damit der alte große freigegeben werden kann.
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.Max:]...)
	}
	// Immer „alles geschrieben“ melden, damit der Absender weitermacht.
	return len(p), nil
}

// String gibt den behaltenen Text zurück.
func (t *Tail) String() string { return string(t.buf) }
