# syntax=docker/dockerfile:1

# Bauplan für das Docker-Image. Gebaut wird in mehreren Stufen, ins fertige Image kommt nur das Nötigste.
# Stufe 1: Weboberfläche bauen. BUILDPLATFORM ist der bauende Rechner, das ist schneller als eine Nachbildung.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
# Arbeitsordner.
WORKDIR /src/web
# Zuerst nur die Paketlisten kopieren. Solange sie gleich bleiben, muss Docker die Pakete nicht neu laden.
COPY web/package.json web/package-lock.json ./
# Genau die festgelegten Paketversionen installieren.
RUN npm ci --no-audit --no-fund
# Restlichen Quelltext kopieren und die Oberfläche bauen, Ergebnis in web/dist.
COPY web/ ./
RUN npm run build

# Stufe 2: das Go-Programm bauen.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
# Auch hier zuerst nur die Paketlisten, dann herunterladen.
COPY go.mod go.sum ./
RUN go mod download
# Quelltext und die fertige Oberfläche dazu. Sie wird in das Programm eingebaut.
COPY . .
COPY --from=web /src/web/dist ./web/dist
# Werte von außen: Betriebssystem, Prozessorart und Versionsnummer.
ARG TARGETOS TARGETARCH VERSION=dev
# Ein einziges Programm ohne weitere Abhängigkeiten bauen. -trimpath entfernt Pfade des Baurechners, -s -w
# verkleinert, -X trägt die Version ein.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/stackarche ./cmd/stackarche

# Stufe 3: restic und rclone aus ihren offiziellen Images holen, mit fester Version.
FROM restic/restic:0.20.0 AS restic
FROM rclone/rclone:1.76.1 AS rclone

# Endgültiges Image auf Grundlage des kleinen Alpine-Linux.
FROM alpine:3.21
# Zertifikate für HTTPS und Zeitzonen für die Zeitpläne.
RUN apk add --no-cache ca-certificates tzdata
# Die drei Programme hineinkopieren.
COPY --from=restic /usr/bin/restic /usr/local/bin/restic
COPY --from=rclone /usr/local/bin/rclone /usr/local/bin/rclone
COPY --from=build /out/stackarche /usr/local/bin/stackarche
# Lizenztexte mitliefern.
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/licenses/stackarche/
# Vorgabe für die Zeitzone, lässt sich beim Start ändern.
ENV TZ=Europe/Berlin
# Hinweis auf den Port der Weboberfläche.
EXPOSE 8787
# Docker fragt alle 30 Sekunden, ob StackArche antwortet.
HEALTHCHECK --interval=30s --timeout=6s --start-period=20s CMD ["stackarche", "healthcheck"]
# Gestartet wird stackarche, ohne weitere Angabe mit dem Befehl serve.
ENTRYPOINT ["stackarche"]
CMD ["serve"]
# Angaben zum Image für die Anzeige auf GitHub.
LABEL org.opencontainers.image.title="StackArche" \
      org.opencontainers.image.description="Docker backup and restore with a web interface, made for QNAP" \
      org.opencontainers.image.source="https://github.com/Seven64/stackarche" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
