FROM golang:1.25-alpine AS launcher
WORKDIR /src
COPY launcher/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/launcher .

FROM debian:bookworm-slim AS apps
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates
COPY versions.env /tmp/versions.env
RUN set -eux; . /tmp/versions.env; \
    mkdir -p /apps/songloft /apps/filebrowser /apps/ntfy; \
    curl -fSL -o /apps/songloft/songloft \
      "https://github.com/songloft-org/songloft/releases/download/${SONGLOFT_VERSION}/songloft-linux-amd64"; \
    curl -fSL -o /apps/filebrowser/filebrowser \
      "https://github.com/gtsteffaniak/filebrowser/releases/download/${FILEBROWSER_VERSION}/linux-amd64-filebrowser"; \
    curl -fSL "https://github.com/binwiederhier/ntfy/releases/download/${NTFY_VERSION}/ntfy_${NTFY_VERSION#v}_linux_amd64.tar.gz" \
      | tar xz -C /apps/ntfy --strip-components=1 ntfy_${NTFY_VERSION#v}_linux_amd64/ntfy; \
    chmod +x /apps/songloft/songloft /apps/filebrowser/filebrowser /apps/ntfy/ntfy

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata \
    && rm -rf /var/lib/apt/lists/*
COPY --from=apps /apps /app/apps
COPY --from=launcher /out/launcher /app/launcher/launcher
COPY config /app/config
RUN mkdir -p /app/data && /app/launcher/launcher -check
VOLUME /app/data
WORKDIR /app
EXPOSE 58091
ENTRYPOINT ["/app/launcher/launcher"]
