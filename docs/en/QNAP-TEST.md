# Test on your own QNAP

**As of:** 2026-12-25, version 0.1.0. Takes about half an hour. Only a throw-away project is deleted, not your real containers.

**Write down first:** model, QTS/QuTS version, version of Container Station.

## 1. Create a test project

In Container Station under **Applications > Create**, named `archetest`:

```yaml
services:
  web:
    image: nginx:alpine
    ports: ["18080:80"]
    volumes:
      - content:/usr/share/nginx/html
volumes:
  content: {}
```

- [ ] `http://<IP of the NAS>:18080` shows the nginx page

## 2. Installation

- [ ] StackArche installed as described [here](INSTALLATION.md), interface can be reached
- [ ] **Projects** lists all containers of the NAS

## 3. Targets

- [ ] USB disk created
- [ ] Second target created, e.g. SMB on a Fritzbox or another QNAP
- [ ] Emergency sheet downloaded and opened

## 4. Backup

- [ ] `archetest` backed up to both targets, result **Successful**
- [ ] The nginx page can be reached again afterwards
- [ ] Eject the USB disk in QTS, back up to the disk only: clear error message
- [ ] Connect the disk again, back up once more: works again

## 5. Restore

- [ ] `archetest` restored **next to it under a new name**, both are running
- [ ] Both projects deleted in Container Station, including the volume
- [ ] `archetest` restored to the original place, the page is back
- [ ] Does the project appear under **Applications** in Container Station again? (open question, please report)

## 6. Emergency

- [ ] StackArche **and the volume `stackarche-data`** deleted
- [ ] Installed again, **connected the existing backup**, settings taken over
- [ ] All snapshots and jobs are back

Something does not work? Please create an [issue](https://github.com/Seven64/stackarche/issues) with your notes and the log of the run. First check it for names and
paths that should not become public.
