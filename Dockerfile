# 版本来自 versions.env,由 CI 以 --build-arg 传入;本地构建:
#   docker build $(sed -e '/^#/d' -e '/^$/d' -e 's/^/--build-arg /' versions.env) -t nibrun-stack .
ARG SLASH_IMAGE
ARG JIMILY_IMAGE
ARG ANYLISTEN_IMAGE

# ---- 取出各项目的文件(只取文件,不运行这些镜像) ----
FROM ${SLASH_IMAGE} AS slash
FROM ${JIMILY_IMAGE} AS jimily
FROM ${ANYLISTEN_IMAGE} AS anylisten

# ---- 还原文件名:仓库里文件名中的 "__" 代表文件夹,如 config__projects.json -> config/projects.json ----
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

# ---- 启动器 ----
FROM golang:1.25-alpine AS launcher
WORKDIR /src
COPY --from=restore /out/launcher/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/launcher .

# ---- 有程序包的项目:直接下载(都是静态程序,可在 Alpine 上运行) ----
FROM alpine:3.22 AS apps
RUN apk add --no-cache curl
ARG SONGLOFT_VERSION
ARG FILEBROWSER_VERSION
ARG NTFY_VERSION
RUN set -eux; \
    : "${SONGLOFT_VERSION:?missing SONGLOFT_VERSION}"; \
    : "${FILEBROWSER_VERSION:?missing FILEBROWSER_VERSION}"; \
    : "${NTFY_VERSION:?missing NTFY_VERSION}"; \
    mkdir -p /apps/songloft /apps/filebrowser /apps/ntfy; \
    curl -fSL -o /apps/songloft/songloft \
      "https://github.com/songloft-org/songloft/releases/download/${SONGLOFT_VERSION}/songloft-linux-amd64"; \
    curl -fSL -o /apps/filebrowser/filebrowser \
      "https://github.com/gtsteffaniak/filebrowser/releases/download/${FILEBROWSER_VERSION}/linux-amd64-filebrowser"; \
    curl -fSL "https://github.com/binwiederhier/ntfy/releases/download/${NTFY_VERSION}/ntfy_${NTFY_VERSION#v}_linux_amd64.tar.gz" \
      | tar xz -C /apps/ntfy --strip-components=1 ntfy_${NTFY_VERSION#v}_linux_amd64/ntfy; \
    chmod +x /apps/songloft/songloft /apps/filebrowser/filebrowser /apps/ntfy/ntfy

# ---- 最终镜像(Alpine:Jimily 和 any-listen 的官方镜像也是 Alpine,可直接取用) ----
FROM alpine:3.22
# nodejs 供 Jimily、any-listen 使用;icu-data-full 是 any-listen 要求的
RUN apk add --no-cache nodejs icu-data-full tzdata ca-certificates libstdc++
COPY --from=apps /apps /app/apps
COPY --from=slash /usr/local/slash/slash /app/apps/slash/slash
COPY --from=jimily /app/ /app/apps/jimily/
COPY --from=anylisten /server/ /app/apps/anylisten/
COPY --from=launcher /out/launcher /app/launcher/launcher
COPY --from=restore /out/config /app/config
RUN mkdir -p /app/data && /app/launcher/launcher -check
VOLUME /app/data
WORKDIR /app
EXPOSE 58091
ENTRYPOINT ["/app/launcher/launcher"]
