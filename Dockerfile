# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/stackarche ./cmd/stackarche

FROM restic/restic:0.20.0 AS restic
FROM rclone/rclone:1.76.1 AS rclone

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=restic /usr/bin/restic /usr/local/bin/restic
COPY --from=rclone /usr/local/bin/rclone /usr/local/bin/rclone
COPY --from=build /out/stackarche /usr/local/bin/stackarche
COPY LICENSE THIRD_PARTY_NOTICES.md /usr/share/licenses/stackarche/
ENV TZ=Europe/Berlin
EXPOSE 8787
HEALTHCHECK --interval=30s --timeout=6s --start-period=20s CMD ["stackarche", "healthcheck"]
ENTRYPOINT ["stackarche"]
CMD ["serve"]
LABEL org.opencontainers.image.title="StackArche" \
      org.opencontainers.image.description="Docker backup and restore with a web interface, made for QNAP" \
      org.opencontainers.image.source="https://github.com/Seven64/stackarche" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
