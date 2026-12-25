// Paket web baut die fertige Weboberfläche in das Programm ein. Dadurch besteht StackArche aus einer einzigen
// Datei.
package web

// embed kann Dateien beim Bauen einpacken.
import "embed" // Dateien ins Programm einbauen

// Dist enthält den Ordner dist, den `npm run build` füllt. Die Zeile mit go:embed ist eine Anweisung an Go
// und kein gewöhnlicher Kommentar.
//
//go:embed all:dist
var Dist embed.FS
