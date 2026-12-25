# User manual

**As of:** 2026-12-25, version 0.1.0. For everybody who uses StackArche. The pictures show the German interface.
To try it out: [quick start](GUIDE.md). If everything is gone: [emergency](EMERGENCY.md).

## Contents

- [Overview](#overview)
- [Targets: where backups go](#targets-where-backups-go)
- [Jobs: what is backed up when](#jobs-what-is-backed-up-when)
- [Projects: one backup by hand](#projects-one-backup-by-hand)
- [Snapshots: restoring](#snapshots-restoring)
- [Full restore](#full-restore)
- [Log and messages](#log-and-messages)
- [Common questions](#common-questions)

## Overview

![Overview](../images/uebersicht.png)

The table shows all projects, those that need your attention first:

- **no backup:** never backed up
- **older than 7 days:** there is a backup, but no recent one
- **backed up:** the newest backup is at most 7 days old

A click on a row opens the project. The status bar at the bottom shows whether something is running. A **project** is an application of Container
Station (Docker Compose) or a single container. StackArche itself is not listed, its settings are stored at the target with every backup.

## Targets: where backups go

![New target](../images/neues-ziel.png)

| Type | For | What to enter |
|---|---|---|
| USB disk | disk connected to the NAS | folder below `/share/external/`, e.g. `/share/external/DEV3301_1/stackarche` |
| Folder on this NAS | quick protection against mistakes | e.g. `/share/Backup/stackarche` |
| Network share (SMB) | another QNAP, Fritzbox, Windows | IP address, share, user, password |
| WebDAV | Nextcloud and others | address, user, password |
| SFTP | another QNAP, Linux server | IP address, folder, user, password or key |

**USB disk:** StackArche puts a marker file on the disk. If the disk is missing or another one is connected, the backup fails with a clear message
instead of writing to the wrong disk. If the QNAP reports the same disk under a new device name, StackArche finds it below `/share/external/`.

**Fritzbox:** Share the storage in the Fritzbox under *Home Network > USB / Storage* and create a user with access to NAS content. In StackArche enter the
IP of the Fritzbox as server, usually `fritz.nas` as share and for example `USB-DISK/stackarche` as folder. A Fritzbox is much slower than a disk
connected directly.

**Another QNAP:** Create a share and a separate user only for backups there. The backups on the second QNAP are an independent copy. Snapshots deleted or
damaged at the first target are not passed on.

### Backup password and emergency sheet

![Emergency sheet](../images/notfallblatt.png)

StackArche suggests a strong backup password that encrypts everything at the target. Download the **emergency sheet** right away, print it or put it into
your password manager. On the NAS it will not help you when the NAS is broken.

## Jobs: what is backed up when

![New job](../images/aufgabe.png)

**Projects.** *All projects* includes future ones automatically. With *Only selected ones* you decide for every project what is saved, down to single
volumes and folders.

| Part | Content |
|---|---|
| Configuration | compose file, `.env`, files mentioned in it |
| Containers | images including changes made inside the container |
| Data | volumes and mounted folders |
| Database export | SQL export of MariaDB, MySQL and PostgreSQL |

The settings of containers and networks are part of every snapshot, even with *Data only*. With *Configuration*, all files up to 1 MB on the top level of the
compose folder are saved. Deselect large media collections, for example for Jellyfin, under *Choose parts*.

**Containers while reading.** A backup can become useless if a container changes files meanwhile.

- **Stop briefly** is safest. Images and database export are done before, so the pause stays short.
- **Pause** freezes the containers.
- **Keep running** interrupts nothing. Also choose the database export for databases.

Halted containers always start again, even after an error, a cancelled run or a crash of StackArche.

**Several targets.** The containers only stand still until the first target is done. Further targets receive a copy afterwards. If one target cannot be
reached, the others still get their backup and the run ends *with warnings*.

**Keep.** With `7 days, 4 weeks, 6 months` the last snapshot of each of these periods is kept. Only snapshots of the same job are deleted.

## Projects: one backup by hand

![Back up a single project](../images/projekt-sichern.png)

**Back up** next to a project creates a snapshot at once, for example before an update. These snapshots are never deleted automatically.

## Snapshots: restoring

![Restore a project](../images/wiederherstellen.png)

1. Under **Snapshots** click **Restore** at the state you want.
2. Choose which parts should come back.
3. Choose the place:
   - **To the original place:** replaces the project.
   - **Next to it under a new name:** leaves the original untouched. Ideal for testing a backup. Docker picks free ports, Container Station shows them.
4. **Show preview** and check it.

![Preview](../images/vorschau.png)

- **Overwritten means exactly as in the backup:** newer and additional files in these folders are lost. The suggested **safety snapshot** keeps the current
  state.
- **If something goes wrong,** the previous containers come back. Data that was already overwritten can be restored from the safety snapshot.
- **Another NAS with other volumes:** under *Put folders in another place* map for example `/share/CACHEDEV1_DATA` to `/share/CACHEDEV2_DATA`.

### Single files

![Files in a snapshot](../images/dateien.png)

**Files** opens the content of a snapshot. You can download files and folders (folders as `.tar`) or put them back to their original place.

## Full restore

![Full restore](../images/vollwiederherstellung.png)

Brings back all projects in one go. The latest state is preselected for every project, you can choose an older one or skip it. If a project fails, the others
go on. A report shows the result for every project.

![Final report](../images/abschlussbericht.png)

## Log and messages

**Log** lists every run with all steps. Running work can be cancelled there.

Under **Settings** you can have messages sent by e-mail or webhook, always or only when there are problems.

StackArche regularly checks every target for errors (default: Sundays at 4 a.m.) and reads a sample of 5 % of the data. It is also worth restoring a project
under a new name from time to time.

## Common questions

**“The backup target is locked”**
Usually a backup was interrupted hard. If nothing is running any more: *Targets > More > Remove lock*.

**After a restore the image is called `stackarche/…`**
The container had changes of its own and was therefore saved as its own image. With the next update in Container Station it uses the normal image again.

**I want to control a project restored under a new name with compose**
Run `docker compose -p NEWNAME up -d` in the new folder. Change fixed names (`container_name`) and ports in the compose file first.

**Can I change the backup password?**
Not for an existing target. Create a new target in another folder with a new password.

**Are the settings of the NAS itself saved?**
No. QNAP offers a backup of the system settings for that.
