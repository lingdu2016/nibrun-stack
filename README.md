# nibrun-stack

一个镜像里放多个项目，按需启动（同一时间尽量只运行一个，避免内存不足）。

## 目录

1. [仓库文件与双下划线命名](#仓库文件与双下划线命名)
2. [在 nibrun 中部署](#在-nibrun-中部署)
3. [路由与内置项目](#路由与内置项目)
4. [已占用的路径、名称和端口](#已占用的路径名称和端口)
5. [环境变量](#环境变量)
6. [升级版本](#升级版本)
7. [增加项目 C](#增加项目-c)
8. [已知行为与限制](#已知行为与限制)
9. [客户端地址速查](#客户端地址速查)

---

## 仓库文件与双下划线命名

为了方便在网页上手动上传，仓库里的文件是**平铺**的。文件名里的 `__`（**双下划线**，即连续两个下划线字符）在构建镜像时会被还原成文件夹分隔符 `/`，镜像里的目录结构不变，启动器代码也不用改。

| 仓库里的文件 | 构建后在镜像里的位置 | 说明 |
| --- | --- | --- |
| `launcher__main.go` | `launcher/main.go` | 启动器源码（`launcher` 后面是双下划线） |
| `launcher__go.mod` | `launcher/go.mod` | 启动器的 Go 模块文件（`launcher` 后面是双下划线） |
| `config__projects.json` | `config/projects.json` | 项目配置、启动参数、内存登记（`config` 后面是双下划线） |
| `config__filebrowser.yaml.tmpl` | `config/filebrowser.yaml.tmpl` | File Browser 配置模板（`config` 后面是双下划线） |
| `Dockerfile` | 构建说明 | 文件名不含双下划线，不处理 |
| `versions.env` | 各项目的版本 | 文件名不含双下划线，不处理 |
| `README.md` | 本文件 | 文件名不含双下划线，不处理 |
| `.github/workflows/docker.yml` | 自动构建的工作流 | 位置固定，不能改名，也不能平铺 |

规则和注意事项：

* 凡是文件名里含**双下划线**的文件，都会被还原成文件夹路径，例如 `a__b__c.txt` 会变成 `a/b/c.txt`。
* **不要手动上传文件名带双下划线的无关文件**（比如 macOS 压缩包里的 `__MACOSX`），它们同样会被还原，可能让构建失败。
* 仓库里**不要保留**旧的 `launcher/`、`config/` 文件夹。GitHub 网页上传不会删除旧文件，新旧并存会造成混淆。
* `.github` 是隐藏文件夹，网页拖拽上传有时会漏掉。可以用 “Add file → Create new file”，文件名直接输入 `.github/workflows/docker.yml`。
* 本文后面提到的 `config/projects.json` 等路径，指的是**镜像里的位置**；在仓库里对应的是 `config__projects.json`（双下划线）。

---

## 在 nibrun 中部署

在 nibrun 的 **Container image** 表单里填写以下内容：

| 字段 | 填写内容 |
| --- | --- |
| **Image reference** | `ghcr.io/用户名/仓库名@sha256:<64位摘要>`（或 `ghcr.io/用户名/仓库名:latest`，视平台校验要求而定） |
| **Program** | `/app/launcher/launcher` |
| **Working directory** | `/app` |
| **HTTP port** | `58091`（需与容器内服务及 `LISTEN_PORT` 保持一致） |
| **HTTP access** | `Public` |

### 镜像引用与拉取注意事项

* **摘要格式要求**：如果部署平台提示 `Use a full registry/repository@sha256:digest image reference.`，请使用纯摘要格式 `ghcr.io/<用户名>/<仓库名>@sha256:<digest>`，**不要**写成 `:tag@sha256:<digest>` 的混合格式（部分解析器会直接拒绝）。
* **私有仓库凭证**：如果 `ghcr.io` 镜像为私有，需在平台配置对应的拉取凭证（Registry Secret / Token）；也可以在 GitHub 的 Packages 里把镜像设为 Public。
* **部署后先验证数据是否持久**：上传一首歌，再点一次 Update 重新部署，确认歌曲和账号还在，再批量上传。

---

## 路由与内置项目

| 地址 | 项目 |
| --- | --- |
| `/` | Slash（短链接） |
| `/app` | ntfy 网页端（发布/订阅地址仍在根路径 `/<主题>`） |
| `/music/` | Songloft |
| `/files/` | File Browser，根目录是 `/app/data`，能看到所有项目的数据 |
| `/jimily/` | Jimily 记账（需要外部 PostgreSQL） |
| `/anylisten/` | any-listen 音乐播放器（登录密码就是 `ADMIN_PASSWORD`，可访问 `files` 目录） |

---

## 已占用的路径、名称和端口

新增项目、新建 ntfy 主题、往 `/app/data` 里放文件夹之前，先查下面几张表，**避免和已占用的名称重复**。

### 根路径 `/` 按请求方法分流

| 请求 | 交给谁 | 原因 |
| --- | --- | --- |
| `GET /`（打开网页） | Slash | Slash 的首页 |
| `POST`、`PUT`、`PATCH`、`DELETE`、`OPTIONS` 发往 `/` | ntfy | ntfy 网页底部输入框用 `PUT /` 加 JSON 内容发布消息 |

### Slash 已占用的路径

| 路径 | 用途 |
| --- | --- |
| `/`（仅精确匹配） | 首页 |
| `/assets/` | 网页脚本、样式 |
| `/logo.svg` | 图标 |
| `/s/` | 短链接跳转 |
| `/c/` | 集合页面 |
| `/api` | HTTP 接口 |
| `/slash.api.v1.`（以此开头的任何路径） | gRPC-web 接口，如 `/slash.api.v1.AuthService/SignUp` |
| `/auth` | 登录、注册、回调页面 |
| `/shortcuts` | 快捷方式列表页 |
| `/collections` | 集合列表页 |
| `/shortcut/` | 单个快捷方式页 |
| `/setting/` | 设置页 |

> 以上每一个，**都不能再作为 ntfy 主题名，也不能作为新项目的路径**。

### ntfy 已占用的名称

ntfy 的主题直接写在根路径下（`/<主题名>`），所以 ntfy 自己的功能路径和主题名共用同一个位置。

| 类型 | 名称 | 说明 |
| --- | --- | --- |
| **ntfy 禁止用作主题名** | `docs`、`static`、`file`、`app`、`metrics`、`account`、`settings`、`signup`、`login`、`v1` | ntfy 自带的保留名 |
| ntfy 功能路径 | `/v1/…` | ntfy 的接口，如 `/v1/account`、`/v1/health` |
| | `/static/…`、`/app.html` | 网页资源 |
| | `/config.js`、`/manifest.webmanifest` | 网页配置 |
| | `/docs…` | 文档页 |
| | `/file/<id>` | 附件下载 |
| | `/account`、`/metrics` | 账号与监控 |
| | `/_matrix/push/v1/notify` | Matrix 推送网关 |
| 主题名格式 | 只能由字母、数字、`-`、`_` 组成，长度 1 到 64 | **不能含点号**，所以 `logo.svg` 这类带点的路径不会被误当成主题 |
| 主题下的子路径 | `/<主题>/json`、`/sse`、`/raw`、`/ws`、`/auth`、`/publish`、`/send`、`/trigger` | 订阅和发布用的路径 |
| 本项目设置 | `/app` | 网页端挪到这里（`NTFY_WEB_ROOT=/app`） |

### ntfy 主题名：还不能用这些

主题名不能和以下任何一个相同，否则请求会被别的项目抢走：

| 被谁占用 | 不能用的主题名 |
| --- | --- |
| Slash | `s`、`c`、`api`、`assets`、`auth`、`shortcuts`、`collections`、`shortcut`、`setting` |
| 其他项目的路径 | `music`、`files`、`jimily`、`anylisten`、`pwa`、`public` |
| ntfy 自带保留名 | `docs`、`static`、`file`、`app`、`metrics`、`account`、`settings`、`signup`、`login`、`v1` |

### 启动器自己占用的路径

| 路径 | 行为 |
| --- | --- |
| `/sw.js` | 启动器直接返回一段“自我注销”的 Service Worker 脚本，不交给任何项目（见下文“已知行为与限制”） |
| `/favicon.ico`、`/robots.txt`、`/.well-known/…`、`/apple-touch-icon…` | 这类请求从不唤醒休眠的项目 |

### 其他项目占用的路径

| 项目 | 占用的路径 | 说明 |
| --- | --- | --- |
| Songloft | `/music`（整个前缀） | 通过 `BASE_PATH=/music` 设置 |
| File Browser | `/files`（整个前缀） | 通过 `baseURL` 设置 |
| Jimily | `/jimily`（整个前缀） | 通过 `NUXT_APP_BASE_URL=/jimily/` 设置 |
| Jimily | `/logo.webp`、`/manifest.json`、`/pwa/`、`/jimili.png`、`/jimili2.png`、`/jimili_1024x1024.png`、`/jimili_256x256.png`、`/jimili_64x64.png`、`/jimili_64x64.webp`、`/jimili__512x512.png`、`/lang.png`、`/mini.png`、`/origin-mini.png` | Jimily 写死在根路径的静态文件，逐个转发 |
| any-listen | `/anylisten`（整个前缀） | 启动器转发时去掉这个前缀 |
| any-listen | `/public/medias/` | 播放地址写死在根路径 |
| any-listen | `/api`（仅当来源页面在 `/anylisten/` 下） | 接口写死在根路径，与 Slash 冲突，按来源页面分流；WebSocket 握手无来源页面，对它无效 |

### 端口占用

| 端口 | 谁占用 | 说明 |
| --- | --- | --- |
| `58091` | 启动器（对外入口） | 与 nibrun 的 `HTTP port`、`LISTEN_PORT` 保持一致，**新项目不要用** |
| `14580` | Songloft | 仅容器内部 |
| `14590` | ntfy | 仅容器内部 |
| `14610` | Slash | 仅容器内部 |
| `14620` | Jimily | 仅容器内部 |
| `14630` | any-listen | 仅容器内部 |
| `18081` | File Browser | 仅容器内部 |
| **`14640` 起** | **新项目从这里开始取** | 不与上面重复即可 |

### `/app/data` 下已占用的文件夹名

| 文件夹 | 用途 |
| --- | --- |
| `files` | 共享文件区，歌曲放在 `files/music/` |
| `songloft`、`filebrowser`、`ntfy`、`slash`、`jimily`、`anylisten` | 各项目自己的数据，文件夹名就是项目名 |

新项目的 `name` 就是它的数据文件夹名，**不能与上表重复**，也不能含空格、点或斜杠。

---

## 环境变量

| 变量 | 说明 |
| --- | --- |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | Songloft、File Browser、ntfy、any-listen 共用，密码至少 8 位 |
| `NTFY_BASE_URL` | `https://你的网址`。如果误写成带路径的网址（如 `https://域名/app`），启动器会自动只保留 `https://域名` |
| `DATABASE_URL` | Jimily 的 PostgreSQL 连接串（见下方数据库 SSL 验证说明） |
| `NUXT_AUTH_SECRET` | Jimily 登录密钥，至少 8 位 |
| `LISTEN_PORT` | 对外端口，默认 `58091`（需与 nibrun 的 `HTTP port` 一致） |

> 所有项目共用同一份环境变量。启动器自己为各项目设置的变量（端口、数据库位置等）不会被你的覆盖。

### 数据库连接与 SSL 验证

* **连接串结构**：确保完整格式为 `postgresql://用户名:密码@主机名/数据库名?参数`，注意用户名与密码之间不要遗漏密码段，主机名需完整（如 Neon 控制台复制的完整 `ep-...-pooler...` 地址）。
* **SSL 模式配置**：新版 `pg` / `pg-connection-string` 中 `prefer`、`require`、`verify-ca` 在未来大版本（如 `pg-connection-string v3.0.0` / `pg v9.0.0`）将回归标准 `libpq` 语义。若需维持严格证书主机名校验，建议将 `sslmode=require` 改为 `sslmode=verify-full`：

  ```text
  postgresql://用户名:密码@完整主机名/neondb?sslmode=verify-full&channel_binding=require
  ```

  仅在明确需要兼容旧版 `libpq` 行为时，才使用 `uselibpqcompat=true&sslmode=require`。

---

## 升级版本

修改 `versions.env` 后推送即可。前三项是 GitHub Release 的版本号，后三项是完整镜像引用。**升级前请先备份 `/app/data/` 目录。**

* **本地构建命令**：

  ```bash
  docker build $(sed -e '/^#/d' -e '/^$/d' -e 's/^/--build-arg /' versions.env) -t nibrun-stack .
  ```
* **防限流配置**：构建时会从 Docker Hub 拉取三个镜像。如遇拉取限流，可在仓库 Secrets 里加 `DOCKERHUB_USERNAME` 和 `DOCKERHUB_TOKEN`，工作流会自动登录。
* **只能升级、不能回退**：数据库格式会随版本升级，换回旧版本可能读不了（Navidrome 就出现过）。

---

## 增加项目 C

要改的只有 4 处，已有项目不受影响：

1. **`versions.env`**：加一行 `C_VERSION=...` 或 `C_IMAGE=...`（同时在 `Dockerfile` 里声明对应的 `ARG`）。
2. **`Dockerfile`**：把程序放到最终镜像的 `/app/apps/C/`。
   * **有程序包**：在 `apps` 阶段加一条 `curl` 下载，放到 `/apps/C/C`。
   * **有官方镜像**：顶部加 `ARG C_IMAGE` 和 `FROM ${C_IMAGE} AS c`，最后一段 `COPY --from=c /镜像里的路径 /app/apps/C/`。镜像要和最终镜像的系统一致：现在是 Alpine，静态程序和 Alpine 上的 Node 项目都可以用。
   * **两者都没有**：新增源码构建阶段。
3. **`config__projects.json`**（镜像里是 `config/projects.json`，注意 `config` 后面是双下划线）：
   * `groups` 里登记内存：`"C": {"memoryMB": 60}`（用实测值，稍留余量）。
   * `projects` 里加一段，必填：`name`、`enabled`、`group`、`port`（从 `14640` 起，不与上面的端口表重复，也不要用 `58091`）、`route`、`args`。
   * 可选：`routes`（额外路径）、`bin`、`workdir`、`env`、`requireEnv`、`ignore`、`ignoreRegex`、`wake`、`wakeWithAuth`、`files`、`dirs`、`postStart`、`templates`、`stripPrefix`、`viaReferer`、`originOnlyEnv`。
4. **`README.md`**：把地址写进路由表，把新占用的路径、端口、文件夹名补进“已占用”那几张表。

**新增之前先核对：** 路径、端口、项目名有没有出现在上面的“已占用”表里。

### `routes` 路径的写法

| 写法 | 含义 | 例子 |
| --- | --- | --- |
| `/xxx/` 或 `/xxx` | 该前缀下的所有路径 | `/music` |
| `=/xxx` | 仅精确匹配这一个路径 | `=/`、`=/logo.webp` |
| `~/xxx` | 原样前缀，后面不要求是 `/` | `~/slash.api.v1.` 匹配 `/slash.api.v1.AuthService/SignUp` |
| `@方法1,方法2:路径` | 只有这些请求方法才匹配 | `@POST,PUT:=/` |

匹配顺序：限定了方法的优先，其次精确匹配，其次路径越长越优先，`/` 最后兜底。

### 路径怎么选

* **项目支持子路径**（如 `BASE_PATH`、`baseURL`、`NUXT_APP_BASE_URL`）：`route` 填 `/C`，并把对应设置成 `/C`。
* **项目的网页用相对路径、但服务端不认前缀**：加 `"stripPrefix": true`，启动器会去掉前缀再转发（any-listen 用的这种）。
* **项目把接口写死在根路径**（如 `/api`）且和别的项目冲突：用 `viaReferer`，按来源页面分流。WebSocket 握手不带来源页面，这种方式对它无效。
* **项目的接口路径带点号**（如 gRPC 的 `/包名.服务名/方法`）：用 `~` 开头的原样前缀。
* **同一个路径要按请求方法分给不同项目**：用 `@方法:路径`（ntfy 的 `PUT /` 就是这样处理的）。
* **项目只能放根路径**：只能和现有项目分路径共存，把它的固定路径逐个写进 `routes`（参考 Slash）。网页路径不能和 ntfy 的主题名冲突。

### 检查

构建镜像时会自动运行 `launcher -check`：端口或路径重复、缺内存登记、找不到程序、模板有错误，都会让构建失败，不会产出坏镜像。**它不检查路径是否与 ntfy 的主题名冲突**，这一项要自己对照上面的表。

---

## 已知行为与限制

* **按需启动**：项目在被访问时才启动，闲置 4 分钟后停止。第一次访问要等几秒。内存预算上限 230 MB，不够时会停掉最久没用的项目。
* **ntfy 休眠时的通知延迟**：带账号的发布请求、手机下拉刷新（带 `poll=1` 的一次性查询）会唤醒 ntfy；持续订阅的长连接**不会**唤醒它，也不算活动。所以 ntfy 休眠期间，手机不会自动收到推送，要等有人发布或手动刷新。消息本身保存在数据库里，不会丢。
* **ntfy 需要登录**：匿名访问被拒绝，网页和客户端都要用 `ADMIN_USERNAME` 和 `ADMIN_PASSWORD` 登录。命令行发送要带账号：`curl -u 用户名:密码 -d "内容" https://你的网址/主题名`。
* **ntfy 的 Service Worker 被禁用**：ntfy 网页总会在 `/sw.js` 注册一个管辖整个站点的 Service Worker，会把根路径上 Slash 的页面替换成 ntfy。启动器对 `/sw.js` 返回自我注销的脚本。代价是 ntfy 网页的离线缓存和浏览器推送通知不可用，手机客户端和命令行不受影响。旧浏览器如果还残留旧的 Service Worker，清一次这个站点的数据即可。
* **ntfy 网页底部输入框**：它向根路径发送 `PUT /`，已按请求方法分给 ntfy，不会被 Slash 抢走。
* **密码会被环境变量重置**：File Browser、ntfy 的管理员密码每次启动时按 `ADMIN_PASSWORD` 重置。要改密码，请改环境变量并重新部署，不要在各项目界面里改。
* **any-listen 不一定完整可用**：它的接口和 WebSocket 写死在根路径，只有 `/public/medias/` 和来源页面分流的 `/api` 做了补救，WebSocket 是否正常需要实测。不行的话，建议把它单独部署成一个 nibrun 应用。
* **Jimily 内存偏大**：实测约 160 MB，运行时基本只能单独运行，且必须连接外部 PostgreSQL。
* **文件管理器的“隐藏”只影响界面和搜索**，管理员仍可直接下载，下载整个文件夹也会包含数据库文件。备份前最好让对应项目休眠。
* **含密码的配置不落盘**：File Browser 的配置每次启动时生成在临时目录，不写入 `/app/data`。
* **`files/music` 能浏览但不进搜索**（省内存），Songloft 有自己的搜索。
* **Songloft 的 `music` 条目显示成文件**：它是指向 `files/music` 的符号链接，实际文件夹是 `files/music`，请往 `files/music` 里上传。
* **定时任务（cron）**：平台控制台有 Cron 功能，按 UTC 时间，我没有确认免费额度是否有限制。任务在虚拟机里运行，会和当前项目抢内存，要尽量轻。

---

## 客户端地址速查

| 用途 | 地址 |
| --- | --- |
| ntfy 手机客户端、命令行的服务器地址 | `https://你的网址`（**不带 `/app`，结尾不带 `/`**） |
| ntfy 网页端 | `https://你的网址/app` |
| ntfy 发布某个主题 | `https://你的网址/主题名`（需要账号） |
| File Browser | `https://你的网址/files/` |
| WebDAV（rclone、同步软件） | `https://你的网址/files/dav/data/`，密码用 File Browser 里生成的 **API token**，不是登录密码 |
| Songloft | `https://你的网址/music/` |
| Slash | `https://你的网址/` |
| Jimily | `https://你的网址/jimily/` |
| any-listen | `https://你的网址/anylisten/` |
