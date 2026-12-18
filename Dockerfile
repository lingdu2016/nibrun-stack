# 版本来自 versions.env,由 CI 以 --build-arg 传入;本地构建:
#   docker build $(sed -e '/^#/d' -e '/^$/d' -e 's/^/--build-arg /' versions.env) -t nibrun-stack .
ARG SLASH_IMAGE
ARG JIMILY_IMAGE
ARG ANYLISTEN_IMAGE

# ---- 取出各项目的文件(只取文件,不运行这些镜像) ----
FROM ${SLASH_IMAGE} AS slash
FROM ${JIMILY_IMAGE} AS jimily
FROM ${ANYLISTEN_IMAGE} AS anylisten

# ---- 还原文件名:仓库里文件名中的 "__" 代表文件夹 ----
FROM alpine:3.22 AS restore
WORKDIR /in
COPY *__* ./
RUN mkdir -p /out/launcher /out/config && \
    for f in *__*; do \
      [ -e "$f" ] || continue; \
      rel="$(printf '%s' "$f" | sed 's#__#/#g')"; \
      dest="/out/${rel}"; \
      mkdir -p "$(dirname "$dest")"; \
      cp -r "$f" "$dest"; \
    done

# ---- 编译 Go 启动器(静态二进制) ----
FROM golang:1.25-alpine AS launcher
WORKDIR /src
COPY --from=restore /out/launcher/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/launcher .

# ---- 下载静态项目 ----
FROM alpine:3.22 AS apps
RUN apk add --no-cache curl unzip
ARG SONGLOFT_VERSION
ARG FILEBROWSER_VERSION
ARG NTFY_VERSION
ARG RCLONE_VERSION
RUN set -eux; \
    : "${SONGLOFT_VERSION:?missing SONGLOFT_VERSION}"; \
    : "${FILEBROWSER_VERSION:?missing FILEBROWSER_VERSION}"; \
    : "${NTFY_VERSION:?missing NTFY_VERSION}"; \
    : "${RCLONE_VERSION:?missing RCLONE_VERSION}"; \
    mkdir -p /apps/songloft /apps/filebrowser /apps/ntfy /apps/rclone; \
    curl -fSL -o /apps/songloft/songloft \
      "https://github.com/songloft-org/songloft/releases/download/${SONGLOFT_VERSION}/songloft-linux-amd64"; \
    curl -fSL -o /apps/filebrowser/filebrowser \
      "https://github.com/gtsteffaniak/filebrowser/releases/download/${FILEBROWSER_VERSION}/linux-amd64-filebrowser"; \
    curl -fSL "https://github.com/binwiederhier/ntfy/releases/download/${NTFY_VERSION}/ntfy_${NTFY_VERSION#v}_linux_amd64.tar.gz" \
      | tar xz -C /apps/ntfy --strip-components=1 ntfy_${NTFY_VERSION#v}_linux_amd64/ntfy; \
    archive="rclone-${RCLONE_VERSION}-linux-amd64.zip"; \
    curl -fSL -o "/tmp/${archive}" "https://downloads.rclone.org/${RCLONE_VERSION}/${archive}"; \
    curl -fSL -o /tmp/rclone-SHA256SUMS "https://downloads.rclone.org/${RCLONE_VERSION}/SHA256SUMS"; \
    (cd /tmp && grep " ${archive}$" rclone-SHA256SUMS | sha256sum -c -); \
    mkdir -p /tmp/rclone; \
    unzip -q "/tmp/${archive}" "rclone-${RCLONE_VERSION}-linux-amd64/rclone" -d /tmp/rclone; \
    install -m 0755 "/tmp/rclone/rclone-${RCLONE_VERSION}-linux-amd64/rclone" /apps/rclone/rclone; \
    chmod +x /apps/songloft/songloft /apps/filebrowser/filebrowser /apps/ntfy/ntfy

# ---- 单独准备 Node.js 运行依赖,不把 Alpine/BusyBox 带入最终镜像 ----
FROM alpine:3.22 AS runtime
RUN apk add --no-cache nodejs icu-data-full tzdata ca-certificates libstdc++ && \
    mkdir -p /rootfs/usr/bin && \
    cp /usr/bin/node /rootfs/usr/bin/node && \
    ldd /usr/bin/node | awk '{ for (i = 1; i <= NF; i++) if ($i ~ /^\//) print $i }' | sort -u | while read -r f; do \
      [ -f "$f" ] || continue; \
      mkdir -p "/rootfs$(dirname "$f")"; \
      cp -L "$f" "/rootfs$f"; \
    done && \
    mkdir -p /rootfs/usr/share /rootfs/etc && \
    cp -a /usr/share/icu /rootfs/usr/share/icu && \
    cp -a /usr/share/zoneinfo /rootfs/usr/share/zoneinfo && \
    cp -a /etc/ssl /rootfs/etc/ssl

# ---- 在 Alpine 构建阶段执行原有配置检查 ----
FROM alpine:3.22 AS validate
COPY --from=runtime /rootfs/ /
COPY --from=apps /apps /app/apps
COPY --from=slash /usr/local/slash/slash /app/apps/slash/slash
COPY --from=jimily /app/ /app/apps/jimily/
COPY --from=anylisten /server/ /app/apps/anylisten/
COPY --from=launcher /out/launcher /app/launcher/launcher
COPY --from=restore /out/config /app/config
RUN /app/apps/rclone/rclone version && mkdir -p /app/data && /app/launcher/launcher -check

# ---- 最终镜像不包含 Alpine/BusyBox,由 Nibrun 基础环境提供 crontab ----
FROM scratch
COPY --from=validate /app /app
COPY --from=runtime /rootfs/ /

ENV PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
WORKDIR /app
VOLUME /app/data
EXPOSE 58091
ENTRYPOINT ["/app/launcher/launcher"]
