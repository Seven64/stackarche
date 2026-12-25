// Tests für den Docker-Zugang. Statt Docker antwortet ein kleiner nachgemachter Server.
package docker

// httptest stellt den nachgemachten Server bereit.
import (
	"bytes"             // Daten im Arbeitsspeicher
	"context"           // Abbruch und Fristen weitergeben
	"encoding/binary"   // Zahlen in Bytes umwandeln
	"net/http"          // Webserver und Anfragen
	"net/http/httptest" // Webserver für Tests
	"strings"           // Texte durchsuchen und zerlegen
	"testing"           // Testwerkzeug von Go
)

// frame baut ein Stück von Dockers gemischtem Datenstrom: 8 Byte Kopf und Inhalt.
func frame(kind byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = kind
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

// Normale Ausgabe und Fehlerausgabe werden sauber getrennt, auch bei Binärdaten.
func TestDemuxSeparatesStreams(t *testing.T) {
	in := append(append(frame(1, "out1"), frame(2, "err")...), frame(1, "\xff\x00out2")...)
	var out, errs bytes.Buffer
	if err := Demux(bytes.NewReader(in), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if out.String() != "out1\xff\x00out2" || errs.String() != "err" {
		t.Fatalf("got %q / %q", out.String(), errs.String())
	}
}

// Ein abgeschnittener Datenstrom muss als Fehler auffallen.
func TestDemuxReportsTruncatedStream(t *testing.T) {
	if err := Demux(bytes.NewReader(frame(1, "hello")[:10]), nil, nil); err == nil {
		t.Fatal("a cut-off stream must not look complete")
	}
}

// fake startet den nachgemachten Docker-Server mit einer bestimmten API-Version.
func fake(t *testing.T, version string, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			w.Header().Set("Api-Version", version)
			return
		}
		h(w, r)
	}))
	t.Cleanup(s.Close)
	c, err := New("tcp://" + strings.TrimPrefix(s.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Es gilt immer die ältere der beiden Versionen. 1.9 ist dabei älter als 1.41.
func TestVersionNegotiation(t *testing.T) {
	for server, want := range map[string]string{"1.41": "1.41", "1.52": maxAPI, "1.9": "1.9"} {
		got, err := fake(t, server, nil).APIVersion(context.Background())
		if err != nil || got != want {
			t.Errorf("server %s: got %s, %v; want %s", server, got, err, want)
		}
	}
}

// Die Fehlermeldung von Docker kommt unverändert an.
func TestErrorsCarryEngineMessage(t *testing.T) {
	c := fake(t, "1.45", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1.45/containers/nope/json" {
			t.Errorf("path %s", r.URL.Path)
		}
		w.WriteHeader(404)
		w.Write([]byte(`{"message":"No such container: nope"}`))
	})
	_, err := c.InspectContainer(context.Background(), "nope")
	if !IsNotFound(err) || err.Error() != "No such container: nope" {
		t.Fatalf("got %v", err)
	}
}

// Ein Fehler mitten in einer scheinbar erfolgreichen Antwort wird erkannt.
func TestLoadReportsErrorInsideStream(t *testing.T) {
	c := fake(t, "1.45", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"stream":"ok"}` + "\n" + `{"error":"no space left on device"}`))
	})
	if err := c.LoadImages(context.Background(), strings.NewReader("")); err == nil {
		t.Fatal("an error inside a 200 answer must be reported")
	}
}

// Tail behält nur das Ende.
func TestTailKeepsEnd(t *testing.T) {
	x := &Tail{Max: 4}
	x.Write([]byte("abc"))
	x.Write([]byte("defg"))
	if x.String() != "defg" {
		t.Fatalf("got %q", x.String())
	}
}
