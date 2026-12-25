# Der Code erklärt

**Stand:** 2026-12-25, Version 0.1.0. Für alle, die verstehen wollen, welche Datei was macht und wie die Teile zusammenspielen. Vorkenntnisse in Go
oder React sind nicht nötig.

Die Erklärungen zu den einzelnen Zeilen stehen **direkt im Code**, jeweils über der Zeile oder der kleinen Gruppe, zu der sie gehören, oder am Ende
der Zeile. Diese Seite ist der Wegweiser dazu. Den Aufbau im Großen und das Snapshot-Format beschreibt [Technik](TECHNIK.md).

## In welcher Reihenfolge lesen?

1. [cmd/stackarche/main.go](../cmd/stackarche/main.go): Hier startet alles.
2. [internal/model/model.go](../internal/model/model.go): die Begriffe, mit denen das ganze Programm arbeitet, etwa Aufgabe, Ziel und Lauf.
3. [internal/engine/backup.go](../internal/engine/backup.go): eine Sicherung von Anfang bis Ende.
4. [internal/engine/restore.go](../internal/engine/restore.go): der Weg zurück.
5. [web/src/App.tsx](../web/src/App.tsx): der Rahmen der Weboberfläche.

## Was passiert, wenn …

### … StackArche startet?

1. `main` in `main.go` sieht nach, welcher Befehl gewünscht ist. Ohne Angabe ist das `serve`, der Webserver.
2. `store.Open` öffnet die Datenbank in `/data`, `docker.New` verbindet sich mit Docker, `engine.New` baut den Kern auf.
3. `Start` in `queue.go` räumt nach einem Absturz auf: Container wieder starten, halbe Wiederherstellungen zurücknehmen. Danach laufen die
   Zeitpläne.
4. `Handler` in `server.go` liefert ab jetzt die Weboberfläche und beantwortet ihre Anfragen.

### … man auf „Jetzt sichern“ klickt?

1. Die Seite `Jobs.tsx` schickt über `api.post` eine Anfrage an `/api/jobs/<Kennung>/run`.
2. `server.go` prüft die Anmeldung, `handlers.go` reicht den Auftrag an `StartJob` in `queue.go` weiter.
3. Der Auftrag kommt in die Warteschlange. Es läuft immer nur einer zur gleichen Zeit.
4. `backup` in `queue.go` prüft die Ziele und ruft je Projekt `backupProject` in `backup.go` auf.
5. `backupProject` liest die Einstellungen, exportiert Datenbanken (`dumps.go`), hält die Container an (`halt`), lässt restic in einem
   Hilfscontainer lesen (`helper.go`, `repo.go`) und startet die Container wieder (`bringBack`).
6. Der Browser fragt alle 1,5 Sekunden nach dem Stand und zeigt Fortschritt und Protokoll.

### … man wiederherstellt?

1. `Snapshots.tsx` holt zuerst eine Vorschau. `Preview` in `restore.go` verändert dabei nichts.
2. `makePlan` in `plan.go` übersetzt Namen, Ordner und Ports, zum Beispiel für eine Kopie unter neuem Namen.
3. `restoreProject` in `restore.go` sichert den jetzigen Stand, legt die alten Container beiseite, schreibt die Daten zurück und legt die neuen
   Container an.
4. Geht etwas schief, holt `undo` die alten Container zurück. Erst nach Erfolg werden sie gelöscht.

## Alle Dateien

### Programm in Go

| Datei | Aufgabe |
|---|---|
| [cmd/stackarche/main.go](../cmd/stackarche/main.go) | Programmstart, Befehle `serve`, `healthcheck`, `reset-password`, Hilfsbefehle, eigenes HTTPS-Zertifikat |
| [internal/model/model.go](../internal/model/model.go) | gemeinsame Datentypen: Auswahl, Aufgabe, Ziel, Lauf, Beschreibung eines Snapshots, Einstellungen |
| [internal/store/store.go](../internal/store/store.go) | SQLite-Datenbank, Passwörter darin verschlüsselt |
| [internal/docker/client.go](../internal/docker/client.go) | Verbindung zu Docker, Fehlermeldungen |
| [internal/docker/objects.go](../internal/docker/objects.go) | die einzelnen Docker-Funktionen: Container, Volumes, Netzwerke, Images |
| [internal/docker/stream.go](../internal/docker/stream.go) | trennt normale Ausgabe und Fehlerausgabe eines Containers |
| [internal/engine/engine.go](../internal/engine/engine.go) | der Kern, der alle Teile verbindet, und die Umschaltung zwischen Deutsch und Englisch |
| [internal/engine/discover.go](../internal/engine/discover.go) | findet Projekte, ihre Volumes und Ordner und die Startreihenfolge |
| [internal/engine/queue.go](../internal/engine/queue.go) | Warteschlange, Zeitpläne, Abbrechen, Aufräumen nach einem Absturz |
| [internal/engine/backup.go](../internal/engine/backup.go) | Ablauf einer Sicherung |
| [internal/engine/dumps.go](../internal/engine/dumps.go) | Datenbanken exportieren und wieder einspielen |
| [internal/engine/helper.go](../internal/engine/helper.go) | kurzlebige Hilfscontainer anlegen, benutzen und entfernen |
| [internal/engine/repo.go](../internal/engine/repo.go) | alles rund um Ziele und restic: Zugang, Prüfung, Snapshots, Dateien ansehen |
| [internal/engine/plan.go](../internal/engine/plan.go) | übersetzt gesicherte Einstellungen in neue Container |
| [internal/engine/restore.go](../internal/engine/restore.go) | Vorschau, Wiederherstellung, Rückgängigmachen |
| [internal/engine/full.go](../internal/engine/full.go) | Vollwiederherstellung, Sicherung und Übernahme der eigenen Einstellungen |
| [internal/helpercmd/helpercmd.go](../internal/helpercmd/helpercmd.go) | Schritte, die im Hilfscontainer laufen: Festplatten wiedererkennen, Compose-Dateien sammeln |
| [internal/helpercmd/chown_unix.go](../internal/helpercmd/chown_unix.go), [chown_other.go](../internal/helpercmd/chown_other.go) | Besitzer einer Datei übernehmen, unter Windows ohne Wirkung |
| [internal/notify/notify.go](../internal/notify/notify.go) | Meldungen per Webhook und E-Mail |
| [internal/server/server.go](../internal/server/server.go) | Webserver, Anmeldung, Schutz vor fremden Zugriffen |
| [internal/server/handlers.go](../internal/server/handlers.go) | die Adressen der API, prüft jede Eingabe |
| [internal/server/emergency.go](../internal/server/emergency.go) | das Notfallblatt |
| [web/embed.go](../web/embed.go) | baut die fertige Weboberfläche in das Programm ein |

### Weboberfläche

| Datei | Aufgabe |
|---|---|
| [web/index.html](../web/index.html) | leeres Grundgerüst der Seite |
| [web/src/main.tsx](../web/src/main.tsx) | startet React |
| [web/src/App.tsx](../web/src/App.tsx) | Anmeldung, Menü, Statusleiste, Auswahl der Seite |
| [web/src/api.ts](../web/src/api.ts) | Sprache, Datentypen, Anfragen an den Server, Datum und Größen |
| [web/src/ui.tsx](../web/src/ui.tsx) | Bausteine: Schaltflächen, Fenster, Felder, Fortschritt |
| [web/src/styles.css](../web/src/styles.css) | Farben, Schriften, Abstände, helles und dunkles Design |
| [web/src/pages/Overview.tsx](../web/src/pages/Overview.tsx) | Übersicht und die Starthilfe „Wohin sollen die Backups?“ |
| [web/src/pages/Projects.tsx](../web/src/pages/Projects.tsx) | Projekte ansehen und von Hand sichern |
| [web/src/pages/Jobs.tsx](../web/src/pages/Jobs.tsx) | Aufgaben mit Zeitplan und Aufbewahrung |
| [web/src/pages/Targets.tsx](../web/src/pages/Targets.tsx) | Ziele anlegen, verbinden, prüfen |
| [web/src/pages/Snapshots.tsx](../web/src/pages/Snapshots.tsx) | Snapshots durchsuchen und wiederherstellen |
| [web/src/pages/Settings.tsx](../web/src/pages/Settings.tsx) | Protokoll, Einstellungen, Passwort ändern |
| [web/vite.config.ts](../web/vite.config.ts), [web/tsconfig.json](../web/tsconfig.json) | Regeln zum Bauen und Prüfen |

### Tests

| Datei | Aufgabe |
|---|---|
| `internal/*/*_test.go` | schnelle Prüfungen ohne Docker, eine Datei je Paket |
| [e2e/e2e_test.go](../e2e/e2e_test.go) | sichert, zerstört und wiederherstellt echte Container |
| [e2e/ui/ui.mjs](../e2e/ui/ui.mjs) | klickt sich durch die Oberfläche und macht die Bildschirmfotos |
| [e2e/ui/demo.sh](../e2e/ui/demo.sh), [fonts.conf](../e2e/ui/fonts.conf) | Beispielprojekte und Schrift für diesen Test |

### Bauen, Installieren, GitHub

| Datei | Aufgabe |
|---|---|
| [Dockerfile](../Dockerfile) | Bauplan für das Docker-Image |
| [docker-compose.yml](../docker-compose.yml) | Installation in Container Station |
| [.github/workflows/ci.yml](../.github/workflows/ci.yml) | automatische Prüfung bei jeder Änderung |
| [.github/workflows/release.yml](../.github/workflows/release.yml) | veröffentlicht eine neue Version |
| [.github/ISSUE_TEMPLATE](../.github/ISSUE_TEMPLATE) | Formulare für Fehler und Wünsche |
| [go.mod](../go.mod) | benutzte Go-Pakete |
| [.gitignore](../.gitignore), [.dockerignore](../.dockerignore), [.gitattributes](../.gitattributes), [.editorconfig](../.editorconfig) | was nicht gespeichert oder mitgebaut wird, Zeilenenden, Schreibregeln |
| [docs/assets/render.py](assets/render.py), [render-png.mjs](assets/render-png.mjs) | erzeugen Logo, Banner und Schaubilder |

### Dateien ohne Erklärung im Inneren

In diesen Dateien sind Kommentare nicht möglich oder nicht sinnvoll:

| Datei | Inhalt |
|---|---|
| [web/package.json](../web/package.json) | Pakete der Weboberfläche und zwei Befehle: `dev` startet sie zum Entwickeln, `build` prüft und baut sie |
| [e2e/ui/package.json](../e2e/ui/package.json) | das Paket Playwright für den Oberflächentest |
| `web/package-lock.json`, `go.sum` | genaue Versionen und Prüfsummen aller Pakete, von npm und Go selbst geschrieben |
| `web/dist/.gitkeep`, `web/public/.gitkeep` | leere Dateien, damit die Ordner im Repository vorhanden sind |
| [LICENSE](../LICENSE) | Lizenztext, darf nicht verändert werden |
| `*.svg`, `*.png` | Bilder, beschrieben in [docs/assets](assets/README.md) |

Auch das Notfallblatt in `emergency.go` und die Compose-Datei in `e2e_test.go` sind zusammenhängende Texte im Programm. Ihre Erklärung steht deshalb
gesammelt darüber.

## Muster, die ständig vorkommen

Diese Zeilen werden im Code nicht jedes Mal erklärt.

| In Go | Bedeutung |
|---|---|
| `if err != nil { return err }` | Ging der Schritt davor schief? Dann aufhören und den Fehler weitergeben |
| `defer …` | am Ende der Funktion ausführen, auch nach einem Fehler. So wird immer aufgeräumt |
| `ctx` | gibt „Abbrechen“ und Zeitgrenzen an alle folgenden Schritte weiter |
| `func (e *Engine) Name(…)` | Funktion, die zum Kern gehört und mit `e` auf ihn zugreift |
| `x := …` | neue Variable anlegen |
| `_` | diesen Wert absichtlich nicht benutzen |
| `for _, x := range liste` | der Reihe nach jedes Element der Liste |
| `go func() { … }()` | läuft nebenher weiter |
| `mu.Lock()`, `mu.Unlock()` | nur einer darf gleichzeitig an diese Daten |
| `` `json:"name"` `` | unter diesem Namen steht der Wert in JSON |
| `e.T("deutsch", "english")` | Text in der eingestellten Sprache |

| In der Weboberfläche | Bedeutung |
|---|---|
| `useState(…)` | Wert, dessen Änderung die Anzeige aktualisiert |
| `useEffect(…, [x])` | wird ausgeführt, sobald sich `x` ändert |
| `useApi('/pfad', 3000)` | Daten laden und alle 3 Sekunden erneuern |
| `act(async () => …)` | Aktion ausführen, solange die Schaltfläche sperren, Fehler anzeigen |
| `t('deutsch', 'english')` | Text in der eingestellten Sprache |
| `bedingung && <Teil />` | Teil nur anzeigen, wenn die Bedingung stimmt |
| `{...x, name: 'neu'}` | Kopie von `x` mit geändertem Namen |

## Beim Ändern beachten

- Ändert sich der Code, gehört die Erklärung darüber mit angepasst.
- In den Seiten der Oberfläche stehen Erklärungen innerhalb der Anzeige als `{/* … */}`. Mit `//` würden sie als Text auf der Seite erscheinen.
