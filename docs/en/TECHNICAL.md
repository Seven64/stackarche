# Technical notes

**As of:** 2026-12-25, version 0.1.0. For contributors and everybody who wants to know exactly what happens.

## Structure

| Folder | Content |
|---|---|
| `cmd/stackarche` | program start and commands |
| `internal/engine` | find projects, back up, restore, plan jobs |
| `internal/docker` | slim access to the Docker API |
| `internal/helpercmd` | steps that run inside the helper container |
| `internal/server` | login and API for the interface, emergency sheet |
| `internal/store` | SQLite database with encrypted credentials |
| `web` | interface (React, TypeScript), embedded into the program |
| `e2e` | tests with real containers, `e2e/ui` for the interface |

What each part of the code does: [the code explained](CODE.md).

- The main container has no NAS folder mounted. Reading and writing is done by short-lived helper containers from the same image, with read-only mounts while
  backing up.
- Passwords reach the helper container as a file, not as an environment variable. In the database they are encrypted with AES-GCM, the key is next to it in
  `/data/secret.key`. Whoever can read the whole volume `stackarche-data` can therefore decrypt them.
- All tasks run one after the other.

## Snapshot format

One restic snapshot per project and run with the tags `stackarche`, `project=…`, `run=…`, `job=…`:

```
/backup/meta/manifest.json         containers, networks, volumes, mapping of the data
/backup/meta/compose/<n>/…         compose files
/backup/meta/images/…              unpacked `docker save`
/backup/meta/dumps/<container>.sql
/backup/data/<key>/content         volume, folder or file
```

The settings of StackArche are stored next to it with the tag `stackarche-config`.

## Course of a backup

1. Check the targets (reachable, password, marker of the disk)
2. Read container settings, keep changed containers as an image, export databases, save images
3. Stop or pause the containers and note them in the database
4. restic reads the data
5. Start the containers again
6. Copies to further targets, delete old snapshots, save the settings

At its start StackArche cleans up: it removes orphaned helper containers, starts noted containers and rolls back interrupted restores.

## Restoring

- Containers are created through the Docker API from the saved settings. The compose labels are kept, so `docker compose` recognises the project.
- Old containers are renamed and only deleted after success.
- If a folder to be restored contains a backup target, no additional files are deleted there. Otherwise the backup would destroy itself.
- Not supported: Docker Swarm, volume drivers without an installed plugin.

## Development

```sh
go test ./...                                   # unit tests
docker build -t stackarche:test .               # image
go test -tags e2e ./e2e -v                      # real runs, only creates satest-… objects
cd web && STACKARCHE_URL=http://127.0.0.1:8787 npm run dev   # interface
```
