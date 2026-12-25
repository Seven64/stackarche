# Technik

**Stand:** 2026-12-25, Version 0.1.0. Für alle, die mitentwickeln oder genau wissen wollen, was passiert.

## Aufbau

<p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/aufbau-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="assets/aufbau-light.svg">
  <img src="assets/aufbau-light.svg" alt="Browser, StackArche, Docker, Hilfscontainer, Projekte und Backup-Ziele" width="100%">
</picture>
</p>

| Ordner | Inhalt |
|---|---|
| `cmd/stackarche` | Programmstart und Befehle |
| `internal/engine` | Projekte finden, sichern, wiederherstellen, Aufgaben planen |
| `internal/docker` | schlanker Zugang zur Docker-API |
| `internal/helpercmd` | Schritte, die im Hilfscontainer laufen |
| `internal/server` | Anmeldung und API für die Oberfläche, Notfallblatt |
| `internal/store` | SQLite-Datenbank mit verschlüsselten Zugangsdaten |
| `web` | Oberfläche (React, TypeScript), wird ins Programm eingebettet |
| `e2e` | Tests mit echten Containern, in `e2e/ui` für die Oberfläche |

Was jede einzelne Datei macht und wie man den Code liest: [Der Code erklärt](CODE.md).

- Der Hauptcontainer selbst hat keinen Ordner der NAS eingebunden. Lesen und Schreiben erledigen kurzlebige Hilfscontainer aus demselben Image, beim Sichern mit schreibgeschützten Mounts.
- Passwörter kommen als Datei in den Hilfscontainer, nicht als Umgebungsvariable. In der Datenbank sind sie mit AES-GCM verschlüsselt, der Schlüssel liegt daneben in `/data/secret.key`. Wer das ganze Volume `stackarche-data` lesen kann, kann sie also entschlüsseln.
- Alle Vorgänge laufen nacheinander.

## Snapshot-Format

Ein restic-Snapshot je Projekt und Lauf mit den Tags `stackarche`, `project=…`, `run=…`, `job=…`:

```
/backup/meta/manifest.json         Container, Netzwerke, Volumes, Zuordnung der Daten
/backup/meta/compose/<n>/…         Compose-Dateien
/backup/meta/images/…              entpacktes `docker save`
/backup/meta/dumps/<container>.sql
/backup/data/<schlüssel>/content   Volume, Ordner oder Datei
```

StackArches eigene Einstellungen liegen daneben mit dem Tag `stackarche-config`.

## Ablauf eines Backups

1. Ziele prüfen (erreichbar, Passwort, Kennung der Platte)
2. Container-Einstellungen lesen, geänderte Container als Image festhalten, Datenbanken exportieren, Images speichern
3. Container stoppen oder pausieren und in der Datenbank vormerken
4. restic liest die Daten
5. Container wieder starten
6. Kopien an weitere Ziele, alte Snapshots löschen, Einstellungen sichern

Beim Start räumt StackArche auf: verwaiste Hilfscontainer entfernen, vorgemerkte Container starten, abgebrochene Wiederherstellungen zurückdrehen.

## Besonderheiten bei der Wiederherstellung

- Container entstehen über die Docker-API aus den gespeicherten Einstellungen. Die Compose-Labels bleiben erhalten, `docker compose` erkennt das Projekt.
- Alte Container werden umbenannt und erst nach Erfolg gelöscht.
- Liegt in einem wiederherzustellenden Ordner ein Backup-Ziel, werden dort keine zusätzlichen Dateien gelöscht. Sonst würde sich das Backup selbst zerstören.
- Nicht unterstützt: Docker Swarm, Volume-Treiber ohne installiertes Plugin.

## Entwicklung

```sh
go test ./...                                   # Unit-Tests
docker build -t stackarche:test .               # Image
go test -tags e2e ./e2e -v                      # echte Abläufe, legt nur satest-… an
cd web && STACKARCHE_URL=http://127.0.0.1:8787 npm run dev   # Oberfläche
```
