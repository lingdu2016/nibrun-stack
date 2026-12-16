# nibrun-stack

一个镜像里放多个项目，按需启动（同一时间尽量只运行一个，避免内存不足）。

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
* **私有仓库凭证**：如果 `ghcr.io` 镜像为私有，需在平台配置对应的拉取凭证（Registry Secret / Token）。

## 路由与内置项目

| 地址 | 项目 |
| --- | --- |
| `/` | Slash（短链接） |
| `/app` | ntfy 网页端（发布/订阅地址仍在根路径 `/<主题>`） |
| `/music/` | Songloft |
| `/files/` | File Browser，根目录是 `/app/data`，能看到所有项目的数据 |
| `/jimily/` | Jimily 记账（需要外部 PostgreSQL） |
| `/anylisten/` | any-listen 音乐播放器（登录密码就是 `ADMIN_PASSWORD`，可访问 `files` 目录） |

## 环境变量

| 变量 | 说明 |
| --- | --- |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | Songloft、File Browser、ntfy、any-listen 共用，密码至少 8 位 |
| `NTFY_BASE_URL` | `https://你的网址` |
| `DATABASE_URL` | Jimily 的 PostgreSQL 连接串（见下方数据库 SSL 验证说明） |
| `NUXT_AUTH_SECRET` | Jimily 登录密钥，至少 8 位 |
| `LISTEN_PORT` | 对外端口，默认 `58091`（需与 nibrun 的 `HTTP port` 一致） |

### 数据库连接与 SSL 验证

* **连接串结构**：确保完整格式为 `postgresql://用户名:密码@主机名/数据库名?参数`，注意用户名与密码之间不要遗漏密码段，主机名需完整（如 Neon 控制台复制的完整 `ep-...-pooler...` 地址）。
* **SSL 模式配置**：新版 `pg` / `pg-connection-string` 中 `prefer`、`require`、`verify-ca` 在未来大版本（如 `pg-connection-string v3.0.0` / `pg v9.0.0`）将回归标准 `libpq` 语义。若需维持严格证书主机名校验，建议将 `sslmode=require` 改为 `sslmode=verify-full`：

  ```text
  postgresql://用户名:密码@完整主机名/neondb?sslmode=verify-full&channel_binding=require
  ```

  仅在明确需要兼容旧版 `libpq` 行为时，才使用 `uselibpqcompat=true&sslmode=require`。

## 升级版本

修改 `versions.env` 后推送即可。前三项是 GitHub Release 的版本号，后三项是完整镜像引用。**升级前请先备份 `/app/data/` 目录。**

* **本地构建命令**：

  ```bash
  docker build $(sed -e '/^#/d' -e '/^$/d' -e 's/^/--build-arg /' versions.env) -t nibrun-stack .
  ```
* **防限流配置**：构建时会从 Docker Hub 拉取三个镜像。如遇拉取限流，可在仓库 Secrets 里加 `DOCKERHUB_USERNAME` 和 `DOCKERHUB_TOKEN`，工作流会自动登录。

## 增加项目 C

要改的只有 4 处，已有项目不受影响：

1. **`versions.env`**：加一行 `C_VERSION=...` 或 `C_IMAGE=...`（同时在 `Dockerfile` 里声明对应的 `ARG`）。
2. **`Dockerfile`**：把程序放到最终镜像的 `/app/apps/C/`。
   * **有程序包**：在 `apps` 阶段加一条 `curl` 下载，放到 `/apps/C/C`。
   * **有官方镜像**：顶部加 `ARG C_IMAGE` 和 `FROM ${C_IMAGE} AS c`，最后一段 `COPY --from=c /镜像里的路径 /app/apps/C/`。镜像要和最终镜像的系统一致：现在是 Alpine，静态程序和 Alpine 上的 Node 项目都可以用。
   * **两者都没有**：新增源码构建阶段。
3. **`config/projects.json`**：
   * `groups` 里登记内存：`"C": {"memoryMB": 60}`（用实测值，稍留余量）。
   * `projects` 里加一段，必填：`name`、`enabled`、`group`、`port`（`14630` 起，不与已有重复，也不要用 `58091`）、`route`、`args`。
   * 可选：`routes`（额外路径，`=` 开头为精确匹配）、`bin`、`workdir`、`env`、`requireEnv`、`ignore`、`ignoreRegex`、`wake`、`wakeWithAuth`、`files`、`dirs`、`postStart`、`templates`。
4. **`README.md`**：把地址写进上面的路由表。

### 路径怎么选

* **项目支持子路径**（如 `BASE_PATH`、`baseURL`、`NUXT_APP_BASE_URL`）：`route` 填 `/C`，并把对应设置成 `/C`。
* **项目的网页用相对路径、但服务端不认前缀**：加 `"stripPrefix": true`，启动器会去掉前缀再转发（`any-listen` 用的这种）。
* **项目把接口写死在根路径**（如 `/api`）且和别的项目冲突：用 `viaReferer`，按来源页面分流。WebSocket 握手不带来源页面，这种方式对它无效。
* **项目只能放根路径**：只能和现有项目分路径共存，把它的固定路径逐个写进 `routes`（参考 `slash`）。网页路径不能和 `ntfy` 的主题名冲突。

### 检查

推送前本地运行 `launcher -check`；构建镜像时也会自动运行，端口或路径重复、缺内存登记、找不到程序都会让构建失败。

## 注意事项

* 文件管理器的“隐藏”只影响界面和搜索，管理员仍可直接下载。备份前最好让对应项目休眠。
* 含密码的 File Browser 配置每次启动时生成在临时目录，不写入 `/app/data`。
* `files/music` 能浏览但不进搜索（省内存）。
