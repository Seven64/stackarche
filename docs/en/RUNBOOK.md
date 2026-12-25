# Runbook

**As of:** 2026-12-25, version 0.1.0. Operation, troubleshooting, updating and going back.
Installation: [INSTALLATION.md](INSTALLATION.md) · Read before use: [known limits](#6-known-limits)

## 1. First diagnosis

| Question | Check |
|---|---|
| Is the service running? | `GET /healthz` → 200, or `docker inspect -f '{{.State.Health.Status}}' stackarche` → `healthy` |
| What does StackArche say? | `docker logs --tail 100 stackarche` |
| What happened during a backup? | Interface: **Log**, click the run |
| Can the target be reached? | Interface: **Targets > Test connection** |
| Are the backups intact? | Interface: **Targets > More > Check backups now** |
| Are helper containers still running? | `docker ps --filter label=io.stackarche.helper-of` |
| Which version is running? | `docker exec stackarche stackarche version` |

## 2. Symptoms

| Symptom | Cause | What to do |
|---|---|---|
| Setup is locked | More than 15 minutes have passed since the start | Restart the container |
| Target folder is missing | Disk ejected or path changed | Connect the disk, check the path below `/share/external` |
| StackArche marker is missing | Another disk is connected, or `.stackarche-target` was deleted | Connect the right disk. File deleted: remove the target and add it again with **Connect existing** |
| Backup target is locked | Another run uses it, or a run was killed | Wait. If certainly nothing is running: **Targets > More > Remove lock** |
| Backup target is full | No space left | Shorten the retention, delete snapshots or use a larger disk |
| Run ends “with warnings” | A part failed, such as a second target or a missing folder | Open the run in the log, the reason is next to the project |
| SMB login refused | User has no right to the share | Check share and user, for a Fritzbox “Access to NAS content” |
| Preview says “not possible” | Volume or folder does not exist on this NAS | Use **Put folders in another place** |
| Port in use after a restore | Another container uses it | Stop the other container or restore under a new name |
| Containers are down after a power cut | StackArche was not back yet | Start StackArche, it starts the noted containers by itself |
| Login password forgotten | | [Set a new password](INSTALLATION.md#forgotten-password) |

## 3. Updating

1. Check the [releases](https://github.com/Seven64/stackarche/releases) for notes on the new version.
2. Wait until the status bar says **Ready**.
3. [Update](INSTALLATION.md#updating). Jobs, targets and history stay in the volume `stackarche-data`.

## 4. Back to the previous version

Use the version instead of `latest`, for example `ghcr.io/seven64/stackarche:0.1.0`. An older version refuses snapshots of a newer one if the format has
changed. In that case update again.

## 5. Commands and environment variables

| Command | Purpose |
|---|---|
| `docker exec stackarche stackarche reset-password` | create and show a new login password |
| `docker exec stackarche stackarche version` | show the version |
| `docker exec stackarche stackarche healthcheck` | exit code 0 if the service answers |

| Variable | Default | Meaning |
|---|---|---|
| `TZ` | `Europe/Berlin` | time zone of schedules and logs |
| `STACKARCHE_HTTPS` | `false` | `true` turns on HTTPS |
| `STACKARCHE_PORT` | `8787` | port inside the container |
| `STACKARCHE_DATA` | `/data` | folder for database, key and certificate |
| `STACKARCHE_IMAGE` | own image | image of the helper containers, for development only |
| `DOCKER_HOST` | `unix:///var/run/docker.sock` | address of Docker |

| Volume | Content | If lost |
|---|---|---|
| `stackarche-data` | jobs, targets, history, key | [connect again](EMERGENCY.md), everything comes back from the backup |
| `stackarche-cache` | cache of restic | unimportant, is created again |

## 6. Known limits

- **QNAP hardware:** not tried yet, nor on ARM. Please go through the [checklist](QNAP-TEST.md) first.
- **Container Station:** It is open whether restored projects appear under “Applications” again. The containers run in any case.
- **Databases while running:** Without stopping, only the database export is reliable, not the files.
- **New name:** The content of the compose files stays unchanged, see [common questions](USER-MANUAL.md#common-questions).
- **Backup password:** cannot be changed for an existing target.
- **One task after the other:** Two jobs at the same time run one after the other.
- **Not supported:** Docker Swarm, 32-bit ARM and the settings of the NAS itself.
- **Fritzbox:** only as a backup target, StackArche does not run on it.
