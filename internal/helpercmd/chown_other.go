//go:build !unix

// Diese Datei gilt für alle Systeme außer Unix (Zeile 1), also zum Entwickeln unter Windows.
package helpercmd

// Nur für den Datentyp fs.FileInfo.
import "io/fs" // Dateisystem allgemein

// chown macht hier nichts. Gebraucht wird es nur in den Hilfscontainern, und die laufen unter Linux.
func chown(string, fs.FileInfo) error { return nil }
