<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-white.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-black.svg">
    <img src="docs/assets/logo-black.svg" alt="StackArche" height="64">
  </picture>
</h1>

<p align="center"><a href="README.md">Deutsch</a> · <b>English</b></p>

<p align="center">
  Docker backup with a web interface for QNAP: containers, compose projects and data<br>
  Encrypted snapshots on USB, SMB, WebDAV or a second NAS. Rescue is possible even without StackArche.
</p>

<p align="center">
  <a href="https://github.com/Seven64/stackarche/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Seven64/stackarche/ci.yml?branch=main&amp;label=CI&amp;labelColor=0A0A0A&amp;color=5A5A57" alt="CI status"></a>
  <a href="https://github.com/Seven64/stackarche/releases/latest"><img src="https://img.shields.io/github/v/release/Seven64/stackarche?label=Release&amp;labelColor=0A0A0A&amp;color=5A5A57" alt="Latest release"></a>
  <a href="docs/en/LICENSING.md"><img src="https://img.shields.io/badge/License-AGPL--3.0-5A5A57?labelColor=0A0A0A" alt="License: AGPL 3.0"></a>
  <img src="https://img.shields.io/badge/Status-in%20development-5A5A57?labelColor=0A0A0A" alt="Status: in development">
</p>

<p align="center">
  <a href="#quickstart">Quickstart</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#restoring">Restoring</a> ·
  <a href="#license">License</a> ·
  <a href="#roadmap">Roadmap</a>
</p>

![StackArche overview (interface in German, English is available)](docs/images/uebersicht.png)

> [!IMPORTANT]
> In development. The automated tests run on Linux with Docker, **this version has not been tried on real QNAP hardware yet.**
> Before you use it: go through the [test on your own QNAP](docs/en/QNAP-TEST.md) and read the [known limits](docs/en/RUNBOOK.md#6-known-limits).

## Overview

| Area | What StackArche can do |
|---|---|
| **Projects** | Finds all compose projects and single containers by itself |
| **All or parts** | Configuration, containers, data and database export per project, down to a single volume |
| **Targets** | USB disk, folder on the NAS, SMB (another QNAP, Fritzbox, Windows), WebDAV, SFTP |
| **Jobs** | Schedule from hourly to monthly, retention, several targets per job |
| **Databases** | SQL export of MariaDB, MySQL and PostgreSQL in addition to the files |
| **Space** | Every snapshot is complete, only changes are stored |
| **Restore** | Project, single file, next to the original under a new name, or everything at once, always with a preview |
| **Emergency** | Location and backup password are enough to start over, if need be with [restic](https://restic.net) only |
| **Control** | Log per run, regular check of the backups, messages by e-mail or webhook |
| **Interface** | In the browser on PC, tablet or phone, light and dark, German and English |

## Quickstart

Requirements: a QNAP with Container Station and a 64-bit processor, or any other Linux machine with Docker.

**1. Install**

In Container Station choose **Applications > Create** and paste the content of [docker-compose.yml](docker-compose.yml). Or by SSH:

```sh
docker run -d --name stackarche --restart unless-stopped --stop-timeout 120 \
  -p 8787:8787 -e TZ=Europe/Berlin \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v stackarche-data:/data \
  ghcr.io/seven64/stackarche:latest
```

**2. Create your access**

Open `http://<IP of the NAS>:8787` in a browser and choose user name and password. This only works during the first 15 minutes after the start.
“In English” at the top right switches the language.

**3. Create a target and keep the emergency sheet**

Choose a backup target and then download the **emergency sheet**. It holds the backup password. Without this password nobody can read the backups,
not even you. [Keep it outside the NAS](docs/en/USER-MANUAL.md#backup-password-and-emergency-sheet).

**4. Back up**

Create a job, click **Back up now**, done. In detail and with pictures: [tour in 10 minutes](docs/en/GUIDE.md).

> [!WARNING]
> StackArche controls Docker and therefore has full access to the NAS. Never expose the port to the internet, use a VPN on the road.

## Architecture

<p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/aufbau-en-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/aufbau-en-light.svg">
  <img src="docs/assets/aufbau-en-light.svg" alt="The browser talks to StackArche by HTTP or HTTPS. StackArche controls Docker through the Docker socket. For every task Docker starts a helper container with restic and rclone. It reads the projects and writes encrypted data to the backup targets." width="100%">
</picture>
</p>

- **StackArche itself sees no NAS folders.** Reading and writing is done by short-lived helper containers that only get what they need, read-only
  while backing up.
- **Backups are ordinary restic repositories.** They stay readable even if StackArche no longer exists.
- **Halted containers always start again**, even after an error, a cancelled run or a crash.

The course of a backup:

<p>
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/ablauf-en-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/ablauf-en-light.svg">
  <img src="docs/assets/ablauf-en-light.svg" alt="Check, prepare, halt, read, start, finish. The project only stands still from halt to start." width="100%">
</picture>
</p>

<details>
<summary><b>Build and test from source</b></summary>

Requirements: Docker, for development also Go 1.27 and Node 24.

```sh
git clone https://github.com/Seven64/stackarche.git
cd stackarche
docker build -t stackarche:test .
```

```sh
go vet ./... && go test ./...          # unit tests
go test -tags e2e ./e2e -v             # real runs against Docker, only creates objects named satest-…
cd web && npm ci && npm run dev        # interface, needs a running StackArche on port 8787
```

Walk through the interface with Playwright: `e2e/ui`, only run it on an empty machine. Details: [technical notes](docs/en/TECHNICAL.md).

</details>

## Restoring

| What happened? | Way |
|---|---|
| **A file is gone** | Snapshots > Files: download it or put it back |
| **An update went wrong** | Snapshots > Restore, to the original place |
| **I want to test a backup** | Restore under a new name, the original keeps running |
| **StackArche was deleted** | Install it again, connect the existing backup, take over the settings |
| **The whole NAS is new** | As above, then a full restore of all projects |
| **StackArche no longer exists** | [With restic and Docker only](docs/en/EMERGENCY.md#way-2-without-stackarche-with-restic-only) |

If one project fails during a full restore, the others go on. A report closes the run.

<details>
<summary><b>More pictures of the interface</b></summary>

| | |
|---|---|
| ![Create a job](docs/images/aufgabe.png) | ![Preview of a restore](docs/images/vorschau.png) |
| Job with schedule and selection | Preview before a restore |
| ![Full restore](docs/images/vollwiederherstellung.png) | ![Log of a backup](docs/images/protokoll.png) |
| Full restore of all projects | Log of a run |

</details>

## Roadmap

Open points without a fixed date. What is done can be found in the [changelog](CHANGELOG.md) and in the
[releases](https://github.com/Seven64/stackarche/releases).

- **Trial on real QNAP hardware**, including ARM models
- **Find out how Container Station shows restored projects**
- **Change the backup password** without creating a new target
- **More targets**, such as S3 storage

## Documentation

| For | Document |
|---|---|
| Getting started | [Quick start](docs/en/GUIDE.md) |
| Users | [User manual](docs/en/USER-MANUAL.md), [emergency](docs/en/EMERGENCY.md) |
| Administration | [Installation manual](docs/en/INSTALLATION.md), [operation and troubleshooting](docs/en/RUNBOOK.md), [test on your own QNAP](docs/en/QNAP-TEST.md), [changes per version](CHANGELOG.md) (German) |
| Development | [Technical notes and snapshot format](docs/en/TECHNICAL.md), [the code explained](docs/en/CODE.md) |

## Help and security

Bugs and wishes: [create an issue](https://github.com/Seven64/stackarche/issues/new/choose). Please do not report vulnerabilities in public, but as
described in [SECURITY.md](.github/SECURITY.md).

**Privacy:** StackArche sends no data to other systems, except to the backup targets and message channels you enter yourself. During a restore Docker
downloads missing images from their original source.

## License

StackArche is free software under the [GNU AGPL 3.0](LICENSE).

- **Use:** free of charge for individuals, companies and other organisations, also commercially and without asking.
- **Pass on, or offer a changed version over a network:** only with the source code under the same license.

What this means in practice: [LICENSING.md](docs/en/LICENSING.md). Components of others: [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

QNAP and Container Station are trademarks of QNAP Systems, Inc., Docker is a trademark of Docker, Inc., FRITZ!Box is a trademark of FRITZ! GmbH.
StackArche is an independent project and not affiliated with these companies.
