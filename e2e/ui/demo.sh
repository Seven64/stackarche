#!/bin/sh
# Startet Beispielprojekte und StackArche für den Oberflächentest und die Bildschirmfotos im Handbuch. Gedacht
# für einen leeren Rechner, zum Beispiel auf GitHub.
# Beim ersten Fehler abbrechen.
set -e
# Ordner und Image, beides von außen änderbar.
D=${DEMO_DIR:-/tmp/stackarche-demo}
IMAGE=${STACKARCHE_TEST_IMAGE:-stackarche:test}
mkdir -p "$D"

run() { # Projekt Dienst Image [weitere Angaben…]
  # Die ersten drei Angaben merken, der Rest geht an Docker.
  p=$1 s=$2 img=$3; shift 3
  # Projektordner mit einer einfachen Compose-Datei anlegen.
  mkdir -p "$D/$p"
  [ -e "$D/$p/docker-compose.yml" ] || printf 'services: {}\n' > "$D/$p/docker-compose.yml"
  # Container mit den Merkmalen starten, an denen StackArche ein Compose-Projekt erkennt.
  docker run -d --name "$p-$s-1" --label com.docker.compose.project="$p" --label com.docker.compose.service="$s" \
    --label com.docker.compose.project.working_dir="$D/$p" --label com.docker.compose.project.config_files="$D/$p/docker-compose.yml" "$@" "$img" >/dev/null
}

# Ordner und Dateien für die Beispielprojekte.
mkdir -p "$D/home-assistant/config" "$D/paperless/dokumente" "$D/jellyfin/config" "$D/pihole"
echo "homeassistant:" > "$D/home-assistant/config/configuration.yaml"
echo "Rechnung" > "$D/paperless/dokumente/rechnung.txt"
# Sieben Projekte. Meist läuft nur ein kleiner Webserver, das genügt für die Anzeige.
run nextcloud db postgres:16-alpine -e POSTGRES_PASSWORD=demo -v nextcloud_db:/var/lib/postgresql/data
run nextcloud app nginx:alpine -v nextcloud_html:/usr/share/nginx/html
run home-assistant core nginx:alpine -v "$D/home-assistant/config:/config"
run paperless web nginx:alpine -v "$D/paperless/dokumente:/data"
run jellyfin server nginx:alpine -v "$D/jellyfin/config:/config"
run vaultwarden app nginx:alpine -v vaultwarden_data:/data
run grafana app nginx:alpine
# pihole läuft ohne Compose, damit auch ein einzelner Container dabei ist.
docker run -d --name pihole -v "$D/pihole:/etc/pihole" nginx:alpine >/dev/null
# StackArche selbst starten.
docker run -d --name stackarche -p 8787:8787 -v /var/run/docker.sock:/var/run/docker.sock -v stackarche-data:/data "$IMAGE" >/dev/null
# Bis zu 30 Sekunden warten, bis es antwortet. Sonst das Protokoll zeigen und mit Fehler enden.
for _ in $(seq 60); do curl -fs http://127.0.0.1:8787/healthz >/dev/null && exit 0; sleep 0.5; done
docker logs stackarche; exit 1
