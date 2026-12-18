# Nibrun Stack rclone 配置说明

- 定时：`0 19 * * *`，平台 UTC，对应北京时间每天 03:00。
- 远端：`koofr:nibrun-backup`。
- 方式：`rclone copy`，只新增/覆盖，不会删除远端多余文件。
- 备份源：`${DATA}`，即启动器的数据根目录；自动包含各项目数据目录和共享 files 目录。
- 排除：`rclone-backup/**`，避免把自己的日志和 Cron 锁文件再次备份。
- rclone 版本：`v1.76.1`，官方 Linux AMD64 预编译二进制，并在构建时校验官方 SHA256SUMS。

## Nibrun 环境变量

需要设置：

- `KOOFR_USER`：Koofr 登录用户名/邮箱。
- `KOOFR_PASSWORD`：Koofr 为 rclone 创建的应用密码，必须填写 rclone 已 obfuscate 的值。若已有旧 `rclone.conf`，复制 `[koofr]` 区块中的 `password = ...` 右侧值即可；不要填明文应用密码。

项目通过 `RCLONE_CONFIG_KOOFR_*` 环境变量提供 remote 配置，不需要把含凭据的 `rclone.conf` 放进镜像或数据备份目录。

## 重要说明

这是对运行中的 `${DATA}` 目录执行文件级复制。若某个项目正在写入 SQLite 数据库，单纯复制数据库文件及 WAL 文件不能保证得到事务一致的数据库备份。此版本先完成文件级备份；若要求数据库可恢复性，需要再针对实际使用的 SQLite 数据库增加一致性备份步骤。
