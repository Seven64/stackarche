//go:build unix

// Diese Datei gilt für Linux und andere Unix-Systeme (Zeile 1).
package helpercmd

// syscall liefert die Besitzerangaben einer Datei.
import (
	"io/fs"   // Dateisystem allgemein
	"os"      // Dateien, Umgebung, Programmende
	"syscall" // Aufrufe des Betriebssystems
)

// chown gibt der Datei path denselben Besitzer und dieselbe Gruppe wie dem Original.
func chown(path string, info fs.FileInfo) error {
	// Die Besitzerangaben stecken in den systemabhängigen Dateidaten. Fehlen sie, bleibt alles, wie es ist.
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	return os.Chown(path, int(st.Uid), int(st.Gid))
}
