# The code explained

**As of:** 2026-12-25, version 0.1.0. A short map of the source. The comments inside the code are written in German, right above the lines they
explain. The [German version](../CODE.md) of this page lists every single file.

## Where to start

1. [cmd/stackarche/main.go](../../cmd/stackarche/main.go): program start
2. [internal/model/model.go](../../internal/model/model.go): the terms used everywhere, such as job, target and run
3. [internal/engine/backup.go](../../internal/engine/backup.go): a backup from start to finish
4. [internal/engine/restore.go](../../internal/engine/restore.go): the way back
5. [web/src/App.tsx](../../web/src/App.tsx): frame of the web interface

## What does what

| Part | Purpose |
|---|---|
| `internal/engine/queue.go` | queue, schedules, canceling, clean-up after a crash |
| `internal/engine/discover.go` | finds projects, volumes, folders and the start order |
| `internal/engine/backup.go`, `dumps.go` | course of a backup, database exports |
| `internal/engine/plan.go`, `restore.go`, `full.go` | translate saved settings, preview, restore, undo, full restore |
| `internal/engine/repo.go`, `helper.go` | targets and restic, short-lived helper containers |
| `internal/docker` | access to the Docker API |
| `internal/helpercmd` | steps that run inside a helper container |
| `internal/server` | login, API and emergency sheet |
| `internal/store` | SQLite database with encrypted credentials |
| `internal/notify` | webhook and e-mail |
| `web/src/api.ts`, `ui.tsx` | requests, types and formats; building blocks |
| `web/src/pages` | one file per page |
| `e2e` | tests with real containers and a real browser |

Structure, snapshot format and course of a backup: [technical notes](TECHNICAL.md).
