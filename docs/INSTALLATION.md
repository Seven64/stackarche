# Installationshandbuch

**Stand:** 2026-12-25, Version 0.1.0. Auch ohne Vorkenntnisse in Docker.
Betrieb und Fehlersuche: [RUNBOOK.md](RUNBOOK.md) · [Bekannte Grenzen](RUNBOOK.md#6-bekannte-grenzen)

> **Lizenz:** StackArche ist freie Software unter der [GNU AGPL 3.0](../LICENSE) und darf privat wie in Unternehmen kostenlos genutzt werden.
> Pflichten bei Weitergabe und geänderten Fassungen: [LICENSING.md](../LICENSING.md).

## Voraussetzungen

- QNAP mit **Container Station** und 64-Bit-Prozessor (Intel/AMD oder ARM64). 32-Bit-ARM-Modelle werden nicht unterstützt.
- Ein Ort für die Backups, am besten außerhalb der NAS: USB-Festplatte, zweite QNAP, Fritzbox mit USB-Platte, WebDAV- oder SFTP-Server.
- Für Images braucht Docker während des Backups vorübergehend freien Platz auf der NAS, etwa so viel wie die Images des größten Projekts.

## Weg A: mit Container Station

1. **Container Station** öffnen, dann **Anwendungen > Erstellen**.
2. Als Namen `stackarche` eintragen.
3. Den Inhalt von [docker-compose.yml](../docker-compose.yml) einfügen und die Anwendung erstellen.
4. Im Browser `http://IP-DER-NAS:8787` öffnen.
5. Innerhalb von 15 Minuten einen Zugang anlegen. Danach sperrt sich die Einrichtung, bis der Container neu gestartet wird. So kann sich niemand anderes im Netz den Zugang holen.

![Zugang anlegen](images/zugang.png)

## Weg B: mit SSH

```sh
docker run -d --name stackarche --restart unless-stopped --stop-timeout 120 \
  -p 8787:8787 -e TZ=Europe/Berlin \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v stackarche-data:/data \
  ghcr.io/seven64/stackarche:latest
```

## Einstellungen beim Start

| Variable | Standard | Bedeutung |
|---|---|---|
| `TZ` | `Europe/Berlin` | Zeitzone der Zeitpläne |
| `STACKARCHE_HTTPS` | `false` | `true` schaltet HTTPS ein |
| `STACKARCHE_PORT` | `8787` | Port **im** Container, nur bei Host-Netzwerk nötig |

Alle Variablen: [Runbook, Abschnitt 5](RUNBOOK.md#5-befehle-und-umgebungsvariablen).

**Anderen Port benutzen:** in der Compose-Datei nur die linke Zahl ändern, zum Beispiel `"9000:8787"`.

**HTTPS:** StackArche erzeugt beim ersten Start ein eigenes Zertifikat. Der Browser warnt deshalb einmal. Ein eigenes Zertifikat legst du als `cert.pem` und `key.pem` in den Ordner `tls` im Volume `stackarche-data`.

## Aktualisieren

In Container Station die Anwendung neu erstellen und dabei das neueste Image laden, oder per SSH:

```sh
docker pull ghcr.io/seven64/stackarche:latest
docker rm -f stackarche
```

Danach den Startbefehl von oben noch einmal ausführen. Aufgaben und Einstellungen liegen im Volume `stackarche-data` und bleiben erhalten.

## Passwort vergessen

```sh
docker exec stackarche stackarche reset-password
```

Der Befehl zeigt ein neues Anmeldepasswort an. Das **Backup-Passwort** lässt sich nicht zurücksetzen, es steht nur auf dem Notfallblatt.

## Entfernen

Anwendung in Container Station löschen. Die Backups am Ziel bleiben liegen. Wer auch die Einstellungen löschen möchte, entfernt zusätzlich die Volumes `stackarche-data` und `stackarche-cache`.
