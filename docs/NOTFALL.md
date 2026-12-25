# Notfall: StackArche oder die NAS ist weg

**Stand:** 2026-12-25, Version 0.1.0. Am besten einmal lesen, bevor du es brauchst.

Du brauchst nur zwei Dinge. Beide stehen auf dem Notfallblatt:

1. **Ort der Backups**
2. **Backup-Passwort**

## Weg 1: mit StackArche

1. StackArche [neu installieren](INSTALLATION.md) und einen Zugang anlegen.
2. **Vorhandenes Backup verbinden** wählen.
3. Ort und Backup-Passwort eintragen.
4. **Einstellungen übernehmen** bringt Aufgaben, Ziele und Zeitpläne zurück.
5. **Weiter zur Vollwiederherstellung**, Vorschau prüfen, starten.

![Willkommen](images/willkommen.png)

Hat die neue NAS andere Laufwerke, meldet die Vorschau *nicht möglich*. Dann unter *Ordner an anderer Stelle ablegen* zum Beispiel `/share/CACHEDEV1_DATA` nach `/share/CACHEDEV2_DATA` umleiten.

Hat die neue NAS eine andere Prozessorart (Intel/AMD statt ARM oder umgekehrt), lädt StackArche die Images neu herunter. Daten und Einstellungen kommen aus dem Backup.

## Weg 2: ohne StackArche, nur mit restic

Die Backups sind gewöhnliche [restic](https://restic.net)-Archive. Die folgenden Befehle laufen per SSH auf jeder NAS oder jedem Linux-Rechner mit Docker. Liegen die Backups auf einer Freigabe oder einem Server, kopiere den ganzen Ordner zuerst auf eine Festplatte. `/share/Backup/stackarche` steht hier für den Backup-Ordner.

**1. Snapshots anzeigen.** Der Projektname steht bei den Tags hinter `project=`.

```sh
docker run --rm -it -v /share/Backup/stackarche:/repo restic/restic -r /repo snapshots
```

**2. Snapshot in einen leeren Ordner holen.** `SNAPSHOT_ID` durch die ID aus Schritt 1 ersetzen.

```sh
docker run --rm -it -v /share/Backup/stackarche:/repo -v /share/Public/restore:/restore restic/restic -r /repo restore SNAPSHOT_ID --target /restore
```

**3. Danach liegt unter `/share/Public/restore/backup`:**

| Ordner | Inhalt |
|---|---|
| `meta/compose/0/` | Compose-Datei, `.env` |
| `meta/images/` | Images |
| `meta/dumps/` | Datenbank-Exporte als `.sql` |
| `meta/manifest.json` | alle Container-Einstellungen und welcher Datenordner wohin gehört |
| `data/…/content` | Inhalte der Volumes und Ordner |

**4. Images laden**

```sh
tar -C /share/Public/restore/backup/meta/images -cf - . | docker load
```

**5. Daten zurückkopieren.** Ordner an ihren alten Platz kopieren. Ein Volume füllst du so:

```sh
docker run --rm -v NAME_DES_VOLUMES:/ziel -v /share/Public/restore/backup/data/vol-NAME_DES_VOLUMES/content:/quelle:ro alpine cp -a /quelle/. /ziel/
```

**6. Projekt starten.** Im Ordner mit der Compose-Datei:

```sh
docker compose up -d
```

## Backup-Passwort verloren

Ohne Passwort gibt es keinen Weg an die Daten. Läuft StackArche noch, lade sofort unter **Ziele** ein neues Notfallblatt herunter.
