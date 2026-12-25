# Changelog

Alle wichtigen Änderungen an StackArche. Aufbau nach [Keep a Changelog](https://keepachangelog.com/de/1.1.0/). Images und Installationsdatei
stehen beim jeweiligen [Release](https://github.com/Seven64/stackarche/releases).

## [Unveröffentlicht]

### Dokumentation

- Der gesamte Quellcode ist auf Deutsch erklärt. Der Wegweiser dazu: [Der Code erklärt](https://github.com/Seven64/stackarche/blob/main/docs/CODE.md).
  Am Programm selbst ändert sich nichts.

## [0.1.0] - 2026-12-25

Erste Version. Automatisch getestet auf Linux mit Docker, **noch nicht auf echter QNAP-Hardware**. Bitte zuerst die
[Checkliste](https://github.com/Seven64/stackarche/blob/main/docs/QNAP-TEST.md) durchgehen.

### Hinzugefügt

**Sichern**

- Compose-Projekte und einzelne Container werden von selbst erkannt.
- Konfiguration, Container, Daten und Datenbank-Export je Projekt wählbar, bis zum einzelnen Volume oder Ordner.
- Ziele: USB-Festplatte mit Wiedererkennung, NAS-Ordner, SMB, WebDAV und SFTP. Mehrere Ziele je Aufgabe.
- Aufgaben mit Zeitplan und Aufbewahrung, dazu Backups von Hand.
- Container kurz stoppen, pausieren oder weiterlaufen lassen. Gestoppte Container starten auch nach einem Absturz wieder.

**Wiederherstellen**

- Ganze Projekte an den alten Ort oder unter neuem Namen daneben, mit Vorschau und Sicherheits-Snapshot.
- Einzelne Dateien und Ordner herunterladen oder zurücklegen, SQL-Export einspielen.
- Vollwiederherstellung aller Projekte mit Abschlussbericht.
- Neuanfang nach Verlust von StackArche: Backup verbinden, Aufgaben und Ziele übernehmen. Notfallblatt mit dem Weg ganz ohne StackArche.

**Betrieb**

- Weboberfläche auf Deutsch und Englisch, hell und dunkel, auch fürs Handy.
- Protokoll je Lauf, regelmäßige Prüfung der Backups, Meldungen per E-Mail und Webhook.
- HTTPS mit eigenem Zertifikat, Zurücksetzen des Anmeldepassworts.
- Images für Intel/AMD und ARM64.

[0.1.0]: https://github.com/Seven64/stackarche/releases/tag/v0.1.0
