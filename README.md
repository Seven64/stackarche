<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-white.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-black.svg">
    <img src="docs/assets/logo-black.svg" alt="StackArche" height="64">
  </picture>
</h1>

<p align="center"><b>Deutsch</b> · <a href="README.en.md">English</a></p>

<p align="center">
  Docker-Backup mit Weboberfläche für die QNAP: Container, Compose-Projekte und Daten<br>
  Verschlüsselte Snapshots auf USB, SMB, WebDAV oder eine zweite NAS. Rettung auch ohne StackArche.
</p>

<p align="center">
  <a href="https://github.com/Seven64/stackarche/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Seven64/stackarche/ci.yml?branch=main&amp;label=CI&amp;labelColor=0A0A0A&amp;color=5A5A57" alt="Stand der CI"></a>
  <a href="https://github.com/Seven64/stackarche/releases/latest"><img src="https://img.shields.io/github/v/release/Seven64/stackarche?label=Release&amp;labelColor=0A0A0A&amp;color=5A5A57" alt="Aktuelles Release"></a>
  <a href="LICENSING.md"><img src="https://img.shields.io/badge/Lizenz-AGPL--3.0-5A5A57?labelColor=0A0A0A" alt="Lizenz: AGPL 3.0"></a>
  <img src="https://img.shields.io/badge/Status-in%20Entwicklung-5A5A57?labelColor=0A0A0A" alt="Status: in Entwicklung">
</p>

<p align="center">
  <a href="#quickstart">Quickstart</a> ·
  <a href="#architektur">Architektur</a> ·
  <a href="#wiederherstellen">Wiederherstellen</a> ·
  <a href="#lizenz">Lizenz</a> ·
  <a href="#roadmap">Roadmap</a>
</p>

![Übersicht von StackArche](docs/images/uebersicht.png)

> [!IMPORTANT]
> In Entwicklung. Die automatischen Tests laufen auf Linux mit Docker, **auf echter QNAP-Hardware ist diese Version noch nicht erprobt.**
> Vor dem Einsatz: [Test auf der eigenen QNAP](docs/QNAP-TEST.md) durchgehen und die [bekannten Grenzen](docs/RUNBOOK.md#6-bekannte-grenzen) lesen.

## Übersicht

| Bereich | Was StackArche kann |
|---|---|
| **Projekte** | Findet alle Compose-Projekte und einzelnen Container von selbst |
| **Alles oder Teile** | Konfiguration, Container, Daten und Datenbank-Export je Projekt wählbar, bis zum einzelnen Volume |
| **Ziele** | USB-Festplatte, Ordner auf der NAS, SMB (andere QNAP, Fritzbox, Windows), WebDAV, SFTP |
| **Aufgaben** | Zeitplan von stündlich bis monatlich, Aufbewahrung, mehrere Ziele je Aufgabe |
| **Datenbanken** | SQL-Export von MariaDB, MySQL und PostgreSQL zusätzlich zu den Dateien |
| **Speicherplatz** | Jeder Snapshot ist vollständig, gespeichert werden nur Änderungen |
| **Wiederherstellen** | Projekt, einzelne Datei, unter neuem Namen daneben oder alles auf einmal, immer mit Vorschau |
| **Notfall** | Ort und Backup-Passwort genügen für den Neuanfang, zur Not nur mit [restic](https://restic.net) |
| **Kontrolle** | Protokoll je Lauf, regelmäßige Prüfung der Backups, Meldung per E-Mail oder Webhook |
| **Oberfläche** | Im Browser am PC, Tablet oder Handy, hell und dunkel, Deutsch und Englisch |

## Quickstart

Voraussetzungen: QNAP mit Container Station und 64-Bit-Prozessor, oder ein anderer Linux-Rechner mit Docker.

**1. Installieren**

In Container Station **Anwendungen > Erstellen** wählen und den Inhalt von [docker-compose.yml](docker-compose.yml) einfügen. Oder per SSH:

```sh
docker run -d --name stackarche --restart unless-stopped --stop-timeout 120 \
  -p 8787:8787 -e TZ=Europe/Berlin \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v stackarche-data:/data \
  ghcr.io/seven64/stackarche:latest
```

**2. Zugang anlegen**

`http://<IP der NAS>:8787` im Browser öffnen und Benutzername und Passwort festlegen. Das geht nur in den ersten 15 Minuten nach dem Start.

**3. Ziel anlegen und Notfallblatt sichern**

Backup-Ziel wählen und danach das **Notfallblatt** herunterladen. Darauf steht das Backup-Passwort. Ohne dieses Passwort kann niemand die
Backups lesen, auch du nicht. [Außerhalb der NAS aufbewahren](docs/BENUTZERHANDBUCH.md#backup-passwort-und-notfallblatt).

**4. Sichern**

Aufgabe anlegen, **Jetzt sichern** anklicken, fertig. Ausführlich mit Bildern: [Rundgang in 10 Minuten](docs/GUIDE.md).

> [!WARNING]
> StackArche steuert Docker und hat damit vollen Zugriff auf die NAS. Den Port niemals ins Internet freigeben, von unterwegs per VPN zugreifen.

## Architektur

<p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/aufbau-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/aufbau-light.svg">
  <img src="docs/assets/aufbau-light.svg" alt="Der Browser spricht über HTTP oder HTTPS mit StackArche. StackArche steuert Docker über den Docker-Socket. Docker startet je Vorgang einen Hilfscontainer mit restic und rclone. Er liest die Projekte und schreibt verschlüsselt in die Backup-Ziele." width="100%">
</picture>
</p>

- **StackArche selbst sieht keine NAS-Ordner.** Lesen und Schreiben erledigen kurzlebige Hilfscontainer, die nur das Nötige eingebunden bekommen, beim
  Sichern schreibgeschützt.
- **Backups sind gewöhnliche restic-Archive.** Sie bleiben lesbar, auch wenn es StackArche nicht mehr gibt.
- **Gestoppte Container starten immer wieder**, auch nach einem Fehler, einem Abbruch oder einem Absturz.

So läuft ein Backup ab:

<p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/ablauf-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/ablauf-light.svg">
  <img src="docs/assets/ablauf-light.svg" alt="Prüfen, Vorbereiten, Anhalten, Lesen, Starten, Abschließen. Das Projekt steht nur vom Anhalten bis zum Starten still." width="100%">
</picture>
</p>

<details>
<summary><b>Aus dem Quellcode bauen und testen</b></summary>

Voraussetzungen: Docker, für die Entwicklung zusätzlich Go 1.27 und Node 24.

```sh
git clone https://github.com/Seven64/stackarche.git
cd stackarche
docker build -t stackarche:test .
```

```sh
go vet ./... && go test ./...          # Unit-Tests
go test -tags e2e ./e2e -v             # echte Abläufe gegen Docker, legt nur Objekte mit satest-… an
cd web && npm ci && npm run dev        # Oberfläche, braucht ein laufendes StackArche auf Port 8787
```

Rundgang durch die Oberfläche mit Playwright: `e2e/ui`, nur auf einem leeren Rechner ausführen. Einzelheiten: [Technik](docs/TECHNIK.md). Was jede
Datei macht: [Der Code erklärt](docs/CODE.md).

</details>

## Wiederherstellen

| Was ist passiert? | Weg |
|---|---|
| **Eine Datei ist weg** | Snapshots > Dateien: herunterladen oder an den alten Ort zurücklegen |
| **Ein Update ging schief** | Snapshots > Wiederherstellen, an den alten Ort |
| **Ich will ein Backup testen** | Wiederherstellen unter neuem Namen, das Original läuft weiter |
| **StackArche ist gelöscht** | Neu installieren, vorhandenes Backup verbinden, Einstellungen übernehmen |
| **Die ganze NAS ist neu** | Wie oben, danach Vollwiederherstellung für alle Projekte |
| **Es gibt kein StackArche mehr** | [Nur mit restic und Docker](docs/NOTFALL.md#weg-2-ohne-stackarche-nur-mit-restic) |

Schlägt bei der Vollwiederherstellung ein Projekt fehl, laufen die übrigen weiter. Am Ende steht ein Bericht.

<details>
<summary><b>Weitere Bilder der Oberfläche</b></summary>

| | |
|---|---|
| ![Aufgabe anlegen](docs/images/aufgabe.png) | ![Vorschau der Wiederherstellung](docs/images/vorschau.png) |
| Aufgabe mit Zeitplan und Auswahl | Vorschau vor der Wiederherstellung |
| ![Vollwiederherstellung](docs/images/vollwiederherstellung.png) | ![Protokoll eines Backups](docs/images/protokoll.png) |
| Vollwiederherstellung aller Projekte | Protokoll eines Laufs |

</details>

## Roadmap

Offene Punkte ohne festen Termin. Was schon fertig ist, steht im [Changelog](CHANGELOG.md) und bei den
[Releases](https://github.com/Seven64/stackarche/releases).

- **Erprobung auf echter QNAP-Hardware**, auch auf ARM-Modellen
- **Klären, wie Container Station wiederhergestellte Projekte anzeigt**
- **Backup-Passwort ändern**, ohne ein neues Ziel anzulegen
- **Weitere Ziele**, etwa S3-Speicher

## Dokumentation

| Für | Dokument |
|---|---|
| Einstieg | [Schnellstart](docs/GUIDE.md) |
| Anwender | [Benutzerhandbuch](docs/BENUTZERHANDBUCH.md), [Notfall](docs/NOTFALL.md) |
| Administration | [Installationshandbuch](docs/INSTALLATION.md), [Betrieb und Fehlersuche](docs/RUNBOOK.md), [Test auf der eigenen QNAP](docs/QNAP-TEST.md), [Änderungen je Version](CHANGELOG.md) |
| Entwicklung | [Technik und Snapshot-Format](docs/TECHNIK.md), [Der Code erklärt](docs/CODE.md), [Logo und Diagramme](docs/assets/README.md) |

## Hilfe und Sicherheit

Fehler und Wünsche: [Issue anlegen](https://github.com/Seven64/stackarche/issues/new/choose). Sicherheitslücken bitte nicht öffentlich melden,
sondern wie in [SECURITY.md](.github/SECURITY.md) beschrieben.

**Datenschutz:** StackArche überträgt keine Daten an andere Systeme, außer an die Backup-Ziele und Meldewege, die du selbst einträgst. Fehlende
Images lädt Docker bei der Wiederherstellung aus ihrer ursprünglichen Quelle.

## Lizenz

StackArche ist freie Software unter der [GNU AGPL 3.0](LICENSE).

- **Nutzen:** kostenlos für Privatpersonen, Unternehmen und andere Organisationen, auch kommerziell und ohne Anfrage.
- **Weitergeben oder geändert im Netz bereitstellen:** nur mit Quelltext unter derselben Lizenz.

Was das im Alltag heißt, steht in [LICENSING.md](LICENSING.md), fremde Bestandteile in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

QNAP und Container Station sind Marken der QNAP Systems, Inc., Docker ist eine Marke der Docker, Inc., FRITZ!Box eine Marke der FRITZ! GmbH.
StackArche ist ein eigenständiges Projekt ohne Verbindung zu diesen Unternehmen.
