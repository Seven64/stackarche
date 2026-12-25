# Runbook

**Stand:** 2026-12-25, Version 0.1.0. Betrieb, Fehlersuche, Aktualisieren und Zurückgehen.
Installation: [INSTALLATION.md](INSTALLATION.md) · Vor dem Einsatz lesen: [Bekannte Grenzen](#6-bekannte-grenzen)

## 1. Erste Diagnose

| Frage | Prüfung |
|---|---|
| Läuft der Dienst? | `GET /healthz` → 200, oder `docker inspect -f '{{.State.Health.Status}}' stackarche` → `healthy` |
| Was sagt StackArche selbst? | `docker logs --tail 100 stackarche` |
| Was ist beim Backup passiert? | Oberfläche: **Protokoll**, Lauf anklicken |
| Ist das Ziel erreichbar? | Oberfläche: **Ziele > Verbindung testen** |
| Sind die Backups unversehrt? | Oberfläche: **Ziele > Mehr > Backups jetzt prüfen** |
| Laufen noch Hilfscontainer? | `docker ps --filter label=io.stackarche.helper-of` |
| Welche Version läuft? | `docker exec stackarche stackarche version` |

## 2. Fehlerbilder

| Symptom | Ursache | Vorgehen |
|---|---|---|
| Einrichtung ist gesperrt | Seit dem Start sind mehr als 15 Minuten vergangen | Container neu starten |
| „Der Zielordner ist nicht da. Ist die Festplatte angeschlossen?“ | Platte ausgeworfen oder Pfad geändert | Platte anstecken, Pfad unter `/share/external` prüfen |
| „Am Zielordner fehlt die StackArche-Kennung“ | Andere Platte angesteckt, oder `.stackarche-target` wurde gelöscht | Richtige Platte anstecken. Datei gelöscht: Ziel entfernen und über **Vorhandenes verbinden** neu anlegen |
| „Das Backup-Ziel ist gerade gesperrt“ | Ein anderer Lauf nutzt das Ziel, oder ein Lauf wurde hart beendet | Warten. Läuft sicher nichts mehr: **Ziele > Mehr > Sperre aufheben** |
| „Das Backup-Ziel ist voll“ | Kein Platz mehr | Aufbewahrung verkürzen, Snapshots löschen oder größere Platte |
| Lauf endet „mit Warnungen“ | Ein Teil ging nicht, etwa ein zweites Ziel oder ein fehlender Ordner | Lauf im Protokoll öffnen, der Grund steht beim Projekt |
| SMB: Anmeldung abgelehnt | Benutzer ohne Recht auf die Freigabe | Freigabe und Benutzer prüfen, bei der Fritzbox „Zugang zu NAS-Inhalten“ |
| Vorschau zeigt „nicht möglich“ | Laufwerk oder Ordner gibt es auf dieser NAS nicht | **Ordner an anderer Stelle ablegen** nutzen |
| Port nach der Wiederherstellung belegt | Ein anderer Container nutzt ihn | Anderen Container stoppen oder unter neuem Namen wiederherstellen |
| Container stehen nach einem Stromausfall | StackArche war noch nicht wieder da | StackArche starten, es holt vorgemerkte Container von selbst zurück |
| Anmeldepasswort vergessen | | [Neues Passwort setzen](INSTALLATION.md#passwort-vergessen) |

## 3. Aktualisieren

1. Unter [Releases](https://github.com/Seven64/stackarche/releases) nachlesen, ob es Hinweise zur neuen Version gibt.
2. Warten, bis unten in der Statuszeile **Bereit** steht.
3. [Aktualisieren](INSTALLATION.md#aktualisieren). Aufgaben, Ziele und Verlauf bleiben im Volume `stackarche-data`.

## 4. Zurück zur vorigen Version

Beim Start statt `latest` die Version angeben, zum Beispiel `ghcr.io/seven64/stackarche:0.1.0`. Snapshots einer neueren Version lehnt eine ältere
ab, wenn sich das Format geändert hat. In diesem Fall wieder aktualisieren.

## 5. Befehle und Umgebungsvariablen

| Befehl | Zweck |
|---|---|
| `docker exec stackarche stackarche reset-password` | neues Anmeldepasswort erzeugen und anzeigen |
| `docker exec stackarche stackarche version` | Version anzeigen |
| `docker exec stackarche stackarche healthcheck` | Exit-Code 0, wenn der Dienst antwortet |

| Variable | Vorgabe | Bedeutung |
|---|---|---|
| `TZ` | `Europe/Berlin` | Zeitzone der Zeitpläne und Protokolle |
| `STACKARCHE_HTTPS` | `false` | `true` schaltet HTTPS ein |
| `STACKARCHE_PORT` | `8787` | Port im Container |
| `STACKARCHE_DATA` | `/data` | Ordner für Datenbank, Schlüssel und Zertifikat |
| `STACKARCHE_IMAGE` | eigenes Image | Image der Hilfscontainer, nur für die Entwicklung |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | Adresse von Docker |

| Volume | Inhalt | Verlust |
|---|---|---|
| `stackarche-data` | Aufgaben, Ziele, Verlauf, Schlüssel | [Neu verbinden](NOTFALL.md), alles kommt aus dem Backup zurück |
| `stackarche-cache` | Zwischenspeicher von restic | unwichtig, entsteht neu |

## 6. Bekannte Grenzen

- **QNAP-Hardware:** noch nicht erprobt, auch nicht auf ARM. Bitte zuerst die [Checkliste](QNAP-TEST.md) durchgehen.
- **Container Station:** Ob wiederhergestellte Projekte dort wieder unter „Anwendungen“ stehen, ist offen. Die Container laufen in jedem Fall.
- **Datenbanken im laufenden Betrieb:** Ohne Stoppen ist nur der Datenbank-Export verlässlich, nicht die Dateien.
- **Neuer Name:** Der Inhalt der Compose-Dateien bleibt unverändert, siehe [Häufige Fragen](BENUTZERHANDBUCH.md#häufige-fragen).
- **Backup-Passwort:** lässt sich für ein bestehendes Ziel nicht ändern.
- **Ein Vorgang nach dem anderen:** Zwei Aufgaben zur selben Zeit laufen nacheinander.
- **Nicht unterstützt:** Docker Swarm, 32-Bit-ARM und die Einstellungen der NAS selbst.
- **Fritzbox:** nur als Backup-Ziel, StackArche läuft nicht darauf.
