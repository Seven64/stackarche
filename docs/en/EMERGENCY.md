# Emergency: StackArche or the NAS is gone

**As of:** 2026-12-25, version 0.1.0. Best read once before you need it.

You only need two things. Both are on the emergency sheet:

1. **Location of the backups**
2. **Backup password**

## Way 1: with StackArche

1. [Install](INSTALLATION.md) StackArche again and create your access.
2. Choose **Connect an existing backup**.
3. Enter location and backup password.
4. **Take over settings** brings back jobs, targets and schedules.
5. **Continue to full restore**, check the preview, start.

If the new NAS has other volumes, the preview says *not possible*. Then map for example `/share/CACHEDEV1_DATA` to `/share/CACHEDEV2_DATA` under *Put folders
in another place*.

If the new NAS has another kind of processor (Intel/AMD instead of ARM or vice versa), StackArche downloads the images again. Data and settings come from the
backup.

## Way 2: without StackArche, with restic only

The backups are ordinary [restic](https://restic.net) repositories. The following commands run by SSH on any NAS or Linux machine with Docker. If the backups are
on a share or server, first copy the whole folder to a disk. `/share/Backup/stackarche` stands for the backup folder.

**1. List snapshots.** The project name is in the tags after `project=`.

```sh
docker run --rm -it -v /share/Backup/stackarche:/repo restic/restic -r /repo snapshots
```

**2. Get a snapshot into an empty folder.** Replace `SNAPSHOT_ID` with the ID from step 1.

```sh
docker run --rm -it -v /share/Backup/stackarche:/repo -v /share/Public/restore:/restore restic/restic -r /repo restore SNAPSHOT_ID --target /restore
```

**3. `/share/Public/restore/backup` then contains:**

| Folder | Content |
|---|---|
| `meta/compose/0/` | compose file, `.env` |
| `meta/images/` | images |
| `meta/dumps/` | database exports as `.sql` |
| `meta/manifest.json` | all container settings and which data folder belongs where |
| `data/…/content` | contents of volumes and folders |

**4. Load the images**

```sh
tar -C /share/Public/restore/backup/meta/images -cf - . | docker load
```

**5. Copy the data back.** Copy folders to their old place. Fill a volume like this:

```sh
docker run --rm -v VOLUME_NAME:/to -v /share/Public/restore/backup/data/vol-VOLUME_NAME/content:/from:ro alpine cp -a /from/. /to/
```

**6. Start the project.** In the folder with the compose file:

```sh
docker compose up -d
```

## Backup password lost

There is no way to the data without the password. If StackArche still runs, download a new emergency sheet under **Targets** right away.
