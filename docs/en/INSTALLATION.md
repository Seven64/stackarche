# Installation manual

**As of:** 2026-12-25, version 0.1.0. No knowledge of Docker needed.
Operation and troubleshooting: [RUNBOOK.md](RUNBOOK.md) · [Known limits](RUNBOOK.md#6-known-limits)

> **License:** StackArche is free software under the [GNU AGPL 3.0](../../LICENSE), free of charge for private and company use. Duties when passing it
> on or changing it: [LICENSING.md](LICENSING.md).

## Requirements

- QNAP with **Container Station** and a 64-bit processor (Intel/AMD or ARM64). 32-bit ARM models are not supported.
- A place for the backups, best outside the NAS: USB disk, second QNAP, Fritzbox with USB disk, WebDAV or SFTP server.
- During a backup Docker temporarily needs free space on the NAS for images, about as much as the images of the largest project.

## Way A: with Container Station

1. Open **Container Station**, then **Applications > Create**.
2. Enter `stackarche` as the name.
3. Paste the content of [docker-compose.yml](../../docker-compose.yml) and create the application.
4. Open `http://<IP of the NAS>:8787` in a browser.
5. Create your access within 15 minutes. After that the setup is locked until the container is restarted, so nobody else in the network can take it.

## Way B: by SSH

```sh
docker run -d --name stackarche --restart unless-stopped --stop-timeout 120 \
  -p 8787:8787 -e TZ=Europe/Berlin \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v stackarche-data:/data \
  ghcr.io/seven64/stackarche:latest
```

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `TZ` | `Europe/Berlin` | time zone of the schedules |
| `STACKARCHE_HTTPS` | `false` | `true` turns on HTTPS |
| `STACKARCHE_PORT` | `8787` | port **inside** the container, only needed with host networking |

All variables: [runbook, section 5](RUNBOOK.md#5-commands-and-environment-variables).

**Use another port:** only change the left number in the compose file, for example `"9000:8787"`.

**HTTPS:** StackArche creates its own certificate at the first start, so the browser warns once. To use your own certificate, put `cert.pem` and
`key.pem` into the folder `tls` of the volume `stackarche-data`.

## Updating

Create the application again in Container Station and let it load the latest image, or by SSH:

```sh
docker pull ghcr.io/seven64/stackarche:latest
docker rm -f stackarche
```

Then run the start command from above again. Jobs and settings are kept in the volume `stackarche-data`.

## Forgotten password

```sh
docker exec stackarche stackarche reset-password
```

The command shows a new login password. The **backup password** cannot be reset, it is only on the emergency sheet.

## Removing

Delete the application in Container Station. The backups at the target stay. To delete the settings as well, also remove the volumes
`stackarche-data` and `stackarche-cache`.
