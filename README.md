# music-stack

Songloft + FileBrowser Quantum + ntfy,一个镜像,按需启动。

| 地址 | 项目 |
|---|---|
| `/` | ntfy(发布消息、网页端) |
| `/music/` | Songloft |
| `/files/` | File Browser,根目录是 `/app/data`,能看到所有项目的数据 |
| `/files/dav/data/` | WebDAV,歌曲放在 `files/music/` 下 |

## 构建
1. 把本仓库全部文件(包括 `.github`)推送到 GitHub 的 `main` 分支。
2. 等 Actions 里的 `docker` 任务完成。
3. 在 GitHub 的 Packages 里把该镜像设为 Public。

镜像地址:`ghcr.io/<用户名小写>/<仓库名小写>:latest`

## 运行
环境变量:`ADMIN_PASSWORD`(必填,至少 8 位)、`NTFY_BASE_URL`(如 `https://你的网址`)、`ADMIN_USERNAME`(默认 admin)、`LISTEN_PORT`(默认 58091)。
持久化目录:`/app/data`。

    docker run -d -p 58091:58091 -e ADMIN_PASSWORD='请改成强密码' -v "$PWD/data:/app/data" ghcr.io/<用户名>/<仓库名>:latest

## 升级
修改 `versions.env`,推送即可。升级前先备份 `data/`。

## 按需启动
参数在 `config/projects.json` 的 `limits`:闲置 240 秒停止,总内存上限 230 MB。
`allowSingleOverLimit`:没有别的项目可停时仍允许启动(设为 false 则拒绝)。

## 注意
- File Browser 的"隐藏"只影响界面和搜索,管理员仍可通过地址直接下载,下载整个文件夹也会包含数据库文件。备份前最好让对应项目休眠。
- 含密码的 File Browser 配置每次启动时生成在临时目录,不写入 `/app/data`。
- `files/music` 能浏览但不进搜索(省内存);Songloft 有自己的搜索。

## 增加项目
0. 构建时会运行 `launcher -check`,端口或路径重复、缺少内存登记、找不到程序都会让构建失败,不会产出坏镜像。
1. `Dockerfile` 里下载到 `/apps/<名称>/<名称>`。
2. `groups` 里登记内存(MB)。要共用文件的项目,加 `files`:`{"项目内目录名":"files下的子目录"}`。
3. `projects` 里添加条目:`group`、`port`、`route`(不能重复)。项目需要支持子路径部署。
