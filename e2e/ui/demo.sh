#!/bin/sh
# Starts sample projects and StackArche for the interface test and the
# screenshots of the manual. Meant for a clean machine such as a CI runner.
set -e
D=${DEMO_DIR:-/tmp/stackarche-demo}
IMAGE=${STACKARCHE_TEST_IMAGE:-stackarche:test}
mkdir -p "$D"

run() { # project service image [options…]
  p=$1 s=$2 img=$3; shift 3
  mkdir -p "$D/$p"
  [ -e "$D/$p/docker-compose.yml" ] || printf 'services: {}\n' > "$D/$p/docker-compose.yml"
  docker run -d --name "$p-$s-1" --label com.docker.compose.project="$p" --label com.docker.compose.service="$s" \
    --label com.docker.compose.project.working_dir="$D/$p" --label com.docker.compose.project.config_files="$D/$p/docker-compose.yml" "$@" "$img" >/dev/null
}

mkdir -p "$D/home-assistant/config" "$D/paperless/dokumente" "$D/jellyfin/config" "$D/pihole"
echo "homeassistant:" > "$D/home-assistant/config/configuration.yaml"
echo "Rechnung" > "$D/paperless/dokumente/rechnung.txt"
run nextcloud db postgres:16-alpine -e POSTGRES_PASSWORD=demo -v nextcloud_db:/var/lib/postgresql/data
run nextcloud app nginx:alpine -v nextcloud_html:/usr/share/nginx/html
run home-assistant core nginx:alpine -v "$D/home-assistant/config:/config"
run paperless web nginx:alpine -v "$D/paperless/dokumente:/data"
run jellyfin server nginx:alpine -v "$D/jellyfin/config:/config"
run vaultwarden app nginx:alpine -v vaultwarden_data:/data
run grafana app nginx:alpine
docker run -d --name pihole -v "$D/pihole:/etc/pihole" nginx:alpine >/dev/null
docker run -d --name stackarche -p 8787:8787 -v /var/run/docker.sock:/var/run/docker.sock -v stackarche-data:/data "$IMAGE" >/dev/null
for _ in $(seq 60); do curl -fs http://127.0.0.1:8787/healthz >/dev/null && exit 0; sleep 0.5; done
docker logs stackarche; exit 1
