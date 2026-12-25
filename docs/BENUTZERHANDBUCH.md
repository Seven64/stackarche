# Benutzerhandbuch

**Stand:** 2026-12-25, Version 0.1.0. Für alle, die StackArche bedienen, auch ohne Vorkenntnisse.
Zum Ausprobieren: [Schnellstart](GUIDE.md). Wenn alles weg ist: [Notfall](NOTFALL.md).

## Inhalt

- [Übersicht](#übersicht)
- [Ziele: wohin gesichert wird](#ziele-wohin-gesichert-wird)
- [Aufgaben: was wann gesichert wird](#aufgaben-was-wann-gesichert-wird)
- [Projekte: einmal von Hand sichern](#projekte-einmal-von-hand-sichern)
- [Snapshots: wiederherstellen](#snapshots-wiederherstellen)
- [Vollwiederherstellung](#vollwiederherstellung)
- [Protokoll und Meldungen](#protokoll-und-meldungen)
- [Häufige Fragen](#häufige-fragen)

## Übersicht

![Übersicht](images/uebersicht.png)

Die Tabelle zeigt alle Projekte. Oben stehen die, um die du dich kümmern solltest:

- **kein Backup:** noch nie gesichert
- **älter als 7 Tage:** es gibt ein Backup, aber kein frisches
- **gesichert:** das neueste Backup ist höchstens 7 Tage alt

Ein Klick auf eine Zeile öffnet das Projekt. In der Statuszeile ganz unten siehst du, ob gerade etwas läuft. Ein **Projekt** ist eine Anwendung aus Container Station (Docker Compose) oder ein einzelner Container. StackArche selbst erscheint nicht. Seine Einstellungen landen automatisch bei jedem Backup mit am Ziel.

## Ziele: wohin gesichert wird

![Neues Ziel anlegen](images/neues-ziel.png)

| Art | Wofür | Was eintragen |
|---|---|---|
| USB-Festplatte | Platte direkt an der NAS | Ordner unter `/share/external/`, z. B. `/share/external/DEV3301_1/stackarche` |
| Ordner auf dieser NAS | schneller Schutz vor Versehen | z. B. `/share/Backup/stackarche` |
| Netzwerkfreigabe (SMB) | andere QNAP, Fritzbox, Windows | IP-Adresse, Freigabe, Benutzer, Passwort |
| WebDAV | Nextcloud und andere | Adresse, Benutzer, Passwort |
| SFTP | andere QNAP, Linux-Server | IP-Adresse, Ordner, Benutzer, Passwort oder Schlüssel |

**USB-Festplatte:** StackArche legt eine Kennungsdatei auf die Platte. Ist die Platte nicht oder eine andere angeschlossen, schlägt das Backup mit einer klaren Meldung fehl, statt auf die falsche Platte zu schreiben. Meldet die QNAP dieselbe Platte unter einem neuen Gerätenamen, findet StackArche sie unter `/share/external/` selbst wieder.

**Fritzbox:** In der Fritzbox unter *Heimnetz > USB / Speicher* den Speicher freigeben und einen Benutzer mit Zugriff auf NAS-Inhalte anlegen. In StackArche als Server die IP der Fritzbox und als Freigabe meist `fritz.nas` eintragen, als Ordner zum Beispiel `USB-PLATTE/stackarche`. Fritzboxen sind dabei deutlich langsamer als eine direkt angeschlossene Platte.

**Andere QNAP:** Dort eine Freigabe und einen eigenen Benutzer nur für Backups anlegen. Die Backups auf der zweiten QNAP sind eine eigenständige Kopie. Gelöschte oder beschädigte Snapshots am ersten Ziel werden nicht übertragen.

### Backup-Passwort und Notfallblatt

![Notfallblatt](images/notfallblatt.png)

StackArche schlägt ein sicheres Backup-Passwort vor, mit dem alles am Ziel verschlüsselt wird. Lade direkt danach das **Notfallblatt** herunter, drucke es aus oder lege es in deinen Passwort-Manager. Auf der NAS hilft es dir nicht, wenn die NAS kaputt ist.

## Aufgaben: was wann gesichert wird

![Neue Aufgabe](images/aufgabe.png)

**Projekte.** *Alle Projekte* nimmt künftige automatisch mit. Bei *Nur ausgewählte* lässt sich für jedes Projekt einzeln bestimmen, was gesichert wird, bis hinunter zu einzelnen Volumes und Ordnern.

| Teil | Inhalt |
|---|---|
| Konfiguration | Compose-Datei, `.env`, darin genannte Dateien |
| Container | Images samt Änderungen, die im Container gemacht wurden |
| Daten | Volumes und eingebundene Ordner |
| Datenbank-Export | SQL-Export von MariaDB, MySQL und PostgreSQL |

Die Einstellungen der Container und Netzwerke sind in jedem Snapshot enthalten, auch bei *Nur Daten*. Bei *Konfiguration* landen aus dem Compose-Ordner alle Dateien bis 1 MB aus der obersten Ebene im Backup. Große Mediensammlungen, zum Beispiel für Jellyfin, solltest du unter *Teile auswählen* abwählen.

**Container während des Lesens.** Während ein Container Dateien ändert, kann ein Backup unbrauchbar werden.

- **Kurz stoppen** ist am sichersten. Images und Datenbank-Export werden vorher erledigt, damit die Pause kurz bleibt.
- **Pausieren** friert die Container ein.
- **Weiterlaufen lassen** unterbricht nichts. Für Datenbanken bitte zusätzlich den Datenbank-Export wählen.

Gestoppte Container starten immer wieder, auch nach einem Fehler, einem Abbruch oder einem Absturz von StackArche.

**Mehrere Ziele.** Die Container stehen nur, bis das erste Ziel fertig ist. Weitere Ziele erhalten danach eine Kopie. Ist ein Ziel nicht erreichbar, bekommen die übrigen trotzdem ihr Backup, und der Lauf endet *mit Warnungen*.

**Aufbewahren.** Mit `7 Tage, 4 Wochen, 6 Monate` bleibt für jeden dieser Zeiträume der jeweils letzte Snapshot. Gelöscht werden nur Snapshots derselben Aufgabe.

## Projekte: einmal von Hand sichern

![Einzelnes Projekt sichern](images/projekt-sichern.png)

Mit **Sichern** neben einem Projekt entsteht sofort ein Snapshot, zum Beispiel vor einem Update. Diese Snapshots werden nie automatisch gelöscht.

## Snapshots: wiederherstellen

![Projekt wiederherstellen](images/wiederherstellen.png)

1. Unter **Snapshots** beim gewünschten Stand auf **Wiederherstellen** klicken.
2. Auswählen, welche Teile zurückkommen sollen.
3. Ort wählen:
   - **An den alten Ort:** ersetzt das Projekt.
   - **Unter neuem Namen daneben:** lässt das Original unberührt. Ideal, um ein Backup zu testen. Docker sucht freie Ports aus, du findest sie in Container Station.
4. **Vorschau zeigen** und prüfen.

![Vorschau](images/vorschau.png)

- **Überschrieben heißt exakt wie im Backup:** Neuere und zusätzliche Dateien in diesen Ordnern gehen verloren. Der vorgeschlagene **Sicherheits-Snapshot** hält den jetzigen Stand fest.
- **Geht etwas schief,** kommen die bisherigen Container zurück. Bereits überschriebene Daten holst du über den Sicherheits-Snapshot zurück.
- **Andere NAS mit anderen Laufwerken:** Unter *Ordner an anderer Stelle ablegen* zum Beispiel `/share/CACHEDEV1_DATA` nach `/share/CACHEDEV2_DATA` umleiten.

### Einzelne Dateien

![Dateien im Snapshot](images/dateien.png)

**Dateien** öffnet den Inhalt eines Snapshots. Du kannst Dateien und Ordner herunterladen (Ordner als `.tar`) oder direkt an den alten Ort zurücklegen.

## Vollwiederherstellung

![Vollwiederherstellung](images/vollwiederherstellung.png)

Holt alle Projekte in einem Durchgang zurück. Für jedes Projekt ist der neueste Stand vorausgewählt, du kannst einen älteren nehmen oder es auslassen. Schlägt ein Projekt fehl, laufen die übrigen weiter. Am Ende steht ein Bericht mit dem Ergebnis für jedes Projekt.

![Abschlussbericht](images/abschlussbericht.png)

## Protokoll und Meldungen

Unter **Protokoll** steht jeder Lauf mit allen Schritten. Laufende Vorgänge lassen sich dort abbrechen.

Unter **Einstellungen** kannst du dich per E-Mail oder Webhook benachrichtigen lassen, wahlweise immer oder nur bei Problemen.

StackArche prüft jedes Ziel regelmäßig auf Fehler (Standard: sonntags um 4 Uhr) und liest dabei eine Stichprobe von 5 % der Daten. Zusätzlich lohnt es sich, ab und zu ein Projekt testweise unter neuem Namen wiederherzustellen.

## Häufige Fragen

**„Das Backup-Ziel ist gerade gesperrt“**
Meist wurde ein Backup hart unterbrochen. Wenn wirklich nichts mehr läuft: *Ziele > Mehr > Sperre aufheben*.

**Nach der Wiederherstellung heißt das Image `stackarche/…`**
Der Container enthielt eigene Änderungen und wurde deshalb als eigenes Image gesichert. Beim nächsten Aktualisieren in Container Station nutzt er wieder das normale Image.

**Ich möchte ein unter neuem Namen wiederhergestelltes Projekt mit Compose steuern**
Im neuen Ordner `docker compose -p NEUERNAME up -d` ausführen. Fest eingetragene Namen (`container_name`) und Ports in der Compose-Datei vorher ändern.

**Kann ich das Backup-Passwort ändern?**
Für ein bestehendes Ziel nicht über StackArche. Lege ein neues Ziel in einem anderen Ordner mit neuem Passwort an.

**Werden Einstellungen der NAS selbst gesichert?**
Nein. Dafür bietet QNAP die Sicherung der Systemeinstellungen an.
