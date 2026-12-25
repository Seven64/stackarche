# Schnellstart: vom Installieren bis zum geprüften Backup

**Stand:** 2026-12-25, Version 0.1.0. Dauer: etwa 10 Minuten. Alles Weitere steht im [Benutzerhandbuch](BENUTZERHANDBUCH.md).

Du installierst StackArche, sicherst deine Projekte und stellst eines davon zur Probe wieder her. Deine laufenden Container bleiben dabei, wie
sie sind. Sie stehen nur kurz still, während ihre Daten gelesen werden.

**Das brauchst du:** eine QNAP mit Container Station und einen Ort für die Backups, am einfachsten eine USB-Festplatte an der NAS.

## 1. Installieren

In Container Station **Anwendungen > Erstellen** wählen, als Namen `stackarche` eintragen, den Inhalt von
[docker-compose.yml](../docker-compose.yml) einfügen und erstellen. Danach `http://<IP der NAS>:8787` im Browser öffnen.

## 2. Zugang anlegen

![Zugang anlegen](images/zugang.png)

Benutzername und ein Passwort mit mindestens 10 Zeichen festlegen. Sind seit dem Start mehr als 15 Minuten vergangen, den Container einmal neu
starten.

## 3. Ziel anlegen

![Willkommen](images/willkommen.png)

**Neues Backup einrichten** wählen.

| Feld | Eingabe |
|---|---|
| Art | USB-Festplatte |
| Name | `USB-Platte` |
| Ordner auf der NAS | `/share/external/<Name der Platte>/stackarche` |
| Backup-Passwort | den Vorschlag übernehmen |

Den Namen der Platte zeigt die File Station oder per SSH `ls /share/external`. **Ziel anlegen** prüft die Verbindung sofort.

## 4. Notfallblatt sichern

![Notfallblatt](images/notfallblatt.png)

Mit deinem Anmeldepasswort herunterladen und ausdrucken oder im Passwort-Manager ablegen. **Nicht überspringen:** Geht die NAS kaputt, ist dieses
Blatt der Schlüssel zu deinen Backups.

## 5. Aufgabe anlegen und sichern

![Neue Aufgabe](images/aufgabe.png)

1. **Aufgaben > Neue Aufgabe**, Name eintragen, etwa `Nächtliches Backup`.
2. **Alle Projekte** oder **Nur ausgewählte** wählen. Der vorgeschlagene Zeitplan ist täglich um 03:00.
3. **Aufgabe speichern**, dann **Jetzt sichern**.

Am Ende steht **Erfolgreich**. Der erste Lauf dauert am längsten, danach werden nur noch Änderungen gespeichert.

## 6. Zur Probe wiederherstellen

Ein Backup ist erst gut, wenn es sich zurückspielen lässt.

1. Unter **Snapshots** bei einem kleinen Projekt **Wiederherstellen** wählen.
2. **Unter neuem Namen daneben** wählen, das Original bleibt unberührt.
3. **Vorschau zeigen**, prüfen, **Wiederherstellen**.

![Vorschau](images/vorschau.png)

Die Kopie läuft jetzt neben dem Original, die Ports siehst du in Container Station. Nach dem Ansehen kannst du sie dort löschen.

## Wie geht es weiter?

- Zweites Ziel außerhalb der NAS anlegen: [Ziele](BENUTZERHANDBUCH.md#ziele-wohin-gesichert-wird)
- Einmal den Ernstfall lesen, bevor er eintritt: [Notfall](NOTFALL.md)
- Gründlich prüfen: [Test auf der eigenen QNAP](QNAP-TEST.md)
