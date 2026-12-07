# Urestic 使用说明

Urestic 是一个 Docker 优先的 restic 辅助 Web 工具，用来管理仓库配置、生成备份脚本、配置通知并查询快照。

登录后可通过侧栏底部的 GitHub 图标，在新标签页打开[项目仓库](https://github.com/jiemo9527/Urestic)。移动端入口位于顶部导航栏右侧。

## 准备

需要先安装：

- Docker
- Docker Compose

Urestic 容器内置官方发布的 `restic v0.20.0` 和 `rclone v1.76.0`，构建时按版本和 SHA-256 校验。

## 启动

直接使用 Docker Hub 镜像启动：

```bash
docker compose up -d
```

也可以手动创建 `docker-compose.yml`：

```yaml
services:
  urestic:
    image: ghcr.io/jiemo9527/urestic:latest
    container_name: urestic
    ports:
      - "127.0.0.1:8085:8085"
    environment:
      - TZ=Asia/Shanghai
    volumes:
      - ./data:/app/data
      - ./backups:/backups
      - ./sources:/sources:ro
      - ./restore:/restore
    restart: unless-stopped
```

打开 Web UI：

```text
http://localhost:8085
```

端口默认只绑定 `127.0.0.1`，不对公网开放。Urestic 保存着仓库密码和云存储密钥，且 Docker 发布的端口会绕过 ufw 等主机防火墙，所以不建议改成 `"8085:8085"` 直接暴露。远程服务器上可以用 SSH 隧道访问：

```bash
ssh -L 8085:127.0.0.1:8085 <server>
```

保持连接后在本机浏览器打开 `http://localhost:8085`。确实需要公网访问时，请放在带 HTTPS 的反向代理后面，并只把 `127.0.0.1:8085` 作为上游。

默认管理员账号是 `admin`。首次启动如果没有设置管理员密码，Urestic 会自动生成初始密码并写入 `/app/data/admin_password.sha256`，明文初始密码只会打印到容器日志：

```bash
docker logs urestic
```

如果要预先指定密码，可以通过环境变量设置 `URESTIC_ADMIN_PASSWORD`，否则不需要 `.env`。

## 重置管理员密码

如果忘记 Web UI 管理员密码，可以在容器内重置：

```bash
docker compose exec urestic urestic reset-admin-password 'new-strong-password'
```

也可以通过标准输入传入，避免密码进入 shell history：

```bash
printf '%s' 'new-strong-password' | docker compose exec -T urestic urestic reset-admin-password --stdin
```

重置会写入 `/app/data/admin_password.sha256`。服务端会在登录时重新读取该文件，通常无需重启容器。

## 数据目录

默认持久化目录：

```text
./data -> /app/data
./backups -> /backups
./sources -> /sources:ro
./restore -> /restore
```

不要把 `.env`、`data/`、`backups/`、`sources/`、`restore/` 提交到公开仓库。

## 基本使用流程

1. 登录 Web UI。
2. 进入“存储对象”，添加云存储账号凭证（R2 的 account id / access key / secret，B2 的 account id / key，S3 的 endpoint / key）。同一类型可以添加多个，例如不同的 Cloudflare 账号。
3. 进入“仓库管理”，点击右上角“新建仓库”，在侧边抽屉中选择存储对象，填写 repository URL、restic password 和桶/前缀，不需要再输入云存储密钥。rclone 可选择保存 remote 名称的存储对象，再填写 rclone_path；凭据仍在 rclone.conf。也兼容不关联存储对象、直接填写完整 rclone URL。已创建的仓库可在“卡片 / 列表”两种视图间切换（选择会记住），并可按名称、地址、存储对象搜索或按类型筛选；双击卡片或行直接打开快照。
4. 点击“检测”或“检测全部”确认仓库和凭据可用。
5. 进入“通知插入”，按需添加 Telegram、Email 或 Webhook。
6. 进入“脚本管理”，选择仓库、脚本类型、备份源、tag、保留策略和通知渠道。备份源目录必填，每项须为绝对路径（如 `/var/www`、`D:\data`、`\\nas\share`），不接受相对路径、`~`、`..` 路径段或换行等控制字符；前后端都会校验。
7. 生成备份脚本，下载脚本和配置文件。
8. 把生成文件放到实际需要备份的服务器上运行。
9. 回到“仓库管理”，打开仓库快照列表查看备份结果。

## 存储对象

- 存储对象支持 R2/B2/S3 云存储账号凭证，以及 rclone remote 名称；仓库保存桶/前缀或 rclone_path、仓库地址和 restic 密码，并引用同类型存储对象。
- rclone 存储对象只填写 `rclone_remote`（例如 `my-drive`，不带冒号和路径），不保存或展示 rclone 密钥。请先在设置页导入 `rclone.conf`，目标服务器也要配置同名 remote。仓库 URL 使用 `rclone:<remote>:<path>`，`rclone_path` 例如 `backups/app`；查询和生成的各类型脚本都会替换占位符。现有完整 URL 仓库无需迁移，删除存储对象不会删除 rclone.conf 中的 remote。
- 修改存储对象的凭证（例如轮换 R2 key）会立即作用于所有使用它的仓库，Urestic 的快照查询和占用统计随之使用新凭证；已经部署到各服务器的脚本和配置文件不会自动更新，需要在脚本管理中重新生成并重新部署。
- 被仓库使用的存储对象不能删除，也不能更改类型；密钥输入框留空会保留原值。
- 升级到此版本时，已有仓库里的凭证会在启动时自动迁移：凭证相同的仓库合并到同一个存储对象（名称为“类型 + 账号 ID 前 8 位”，可改名），迁移在一个事务内完成，失败则不做任何修改。迁移后仓库表中不再保存账号密钥。
- 恢复包同时包含存储对象和每个仓库的完整凭证；导入旧版本恢复包时同样自动合并成存储对象。

## 总览与仓库占用

“总览”页按仓库列出快照数、最近备份时间、实际占用、压缩前大小和压缩比，并汇总所有仓库的总占用；“仓库管理”的已创建仓库卡片上也显示实际占用、压缩比、最近备份和快照数：

- 占用来自 `restic stats --mode raw-data --no-lock`，只读仓库索引、不下载备份数据，表示去重和压缩后实际存放在云存储的字节数。云厂商控制台的数字可能因未 prune 的数据、元数据或计费延迟略有不同。
- 各仓库并发查询（最多 4 个），单仓库超时 2 分钟；某个仓库失败不影响其他仓库显示。
- 页面打开或刷新时立即返回上一次的统计结果，不等待 restic；结果超过 5 分钟或仓库有变化（删除快照、增删改仓库、导入恢复包）时在后台重新统计，页面显示“后台更新中…”并在完成后自动更新。占用结果缓存 30 分钟。服务启动后会在后台预先统计一次。点击“重新统计”会等待最新结果。
- 首屏只发一个请求 `GET /api/v1/bootstrap`（仓库、存储对象、通知、模板、版本和已缓存的总览一次返回），脚本列表随后在后台加载，rclone 状态只在打开设置的 rclone 页时读取。同一标签页内刷新会先显示上次的首屏数据（存于 sessionStorage，只含 API 已脱敏的内容，退出登录即清除），再用新数据替换。
- 查询快照使用 `--no-lock`，restic 元数据缓存保存在 `/app/data/restic-cache`（可用 `URESTIC_RESTIC_CACHE_DIR` 修改），容器重建后不必重新下载索引。
- 超过过期阈值没有新快照的仓库、主机和标签会标红。默认阈值 48 小时，可在“设置 → 过期阈值”修改，也可以为每周备份的仓库单独设置更长阈值；同一主机出现在多个仓库时取最宽松的阈值。阈值随恢复包迁移（按仓库名对应）。

## 登录保护

- 同一来源 IP 连续 5 次密码错误后开始锁定，锁定时间从 30 秒起逐次翻倍，最长 15 分钟；登录成功后清零。全局 15 分钟内超过 100 次失败时暂停所有登录尝试，防止换 IP 暴力破解。修改密码时校验当前密码也计入同一限制。被限制时返回 `429` 和 `Retry-After`，并记入操作日志。
- 计数保存在服务进程内存中，重启容器会清零。
- 会话 Cookie 为 `HttpOnly`、`SameSite=Lax`。经本机/Docker 私网反向代理访问且代理声明 HTTPS（Cloudflare `CF-Visitor` 或 `X-Forwarded-Proto: https`）时自动加 `Secure`；公网直连无法伪造该判断。代理不发送这些头时可设置环境变量 `URESTIC_COOKIE_SECURE=always`，只用 HTTP 本地访问时可设为 `never`。

## 版本号

镜像版本号按发布日期自动生成，格式 `YYMMDD`（台北时间），同一天的第二次及以后发布为 `YYMMDD.2`、`YYMMDD.3`……。CI 会在对应提交上打 `vYYMMDD` git tag，并额外推送同名镜像 tag 以及短 commit 与 `latest` tag。版本显示在侧边栏和“设置 → 系统”中；本地自行编译未注入版本时显示 `dev`。

## 快照批量删除与清空

在“仓库管理”打开仓库快照列表后：

- 勾选快照后点击“删除所选”；选择会跨分页保留。
- “全选筛选结果（跨页）”选择所有符合搜索条件的快照，不仅是当前页。
- “清空当前仓库快照”针对当前仓库全部快照，不受搜索或分页影响，需再次输入完整仓库名确认。不会删除仓库配置或备份源文件，但删除的备份无法再恢复。
- 一批快照统一执行一次 `forget` 和一次 `prune`，任务在后台运行，页面显示核对、删除、空间回收及最终结果；同一仓库不能重复提交并行删除。
- 服务端只删除明确确认的快照 ID，不使用无条件 `--all`。若清空前发现快照列表变化，任务失败并要求刷新确认；若删除期间新增快照，保留新增快照并在最终核验时提示未清空。通过全选删除全部快照同样要求输入仓库名。
- 页面断开不会取消后台任务；同一标签页刷新后会尝试恢复状态查询。提交响应丢失时，重新打开仓库快照窗口可找回该仓库最新任务。任务状态保存在服务进程内，服务重启后不自动重跑删除；应重新查询快照和仓库锁。
- 原单快照 DELETE 接口改为返回 `202` 和任务信息，调用方必须查询任务状态，不能把响应视作删除已完成；批量接口只接受完整 64 位十六进制快照 ID。
- 后台任务有 1 小时时限，Linux 容器超时先尝试中断 restic 并等待 30 秒退出，再强制终止。Windows 不支持该中断信号，会直接终止，且每批最多 400 个快照；Linux 每批最多 10,000 个。不要在清理期间重启容器；容器异常退出仍可能留下锁。
- 如果删除完成但 `prune` 失败，界面会明确提示空间尚未清理，不能把快照消失视为回收完成。共享数据不会被删除，B2 容量统计也可能稍后更新。

开发验证：后端 `go test ./...`；设置 `URESTIC_TEST_RESTIC` 为 restic 可执行文件路径可启用临时本地仓库集成测试。前端 `npm run build` 和 `npm run test:e2e`（先 `npx playwright install chromium`，或用 `PLAYWRIGHT_CHROMIUM_EXECUTABLE` 指定测试浏览器）。浏览器测试使用明确的模拟 API，不接触生产仓库。

## 生成脚本

支持脚本类型：

- `python`
- `js`
- `sh`
- `ps1`
- `cron`

默认是备份模式。`python` 和 `js` 会生成备份脚本和 `repo-config.json`。

`sh` 勾选通知渠道时仍是单个纯 bash 脚本，通过 `curl` 发送 Telegram、Webhook 和 Email（SMTP，465 端口走 SMTPS，其余端口要求 STARTTLS），只依赖 bash、curl 和 restic，不需要 Python；含 token 的 curl 参数经标准输入传递，不出现在进程列表。`ps1` 用 PowerShell 内置的 `Invoke-RestMethod` 和 `SmtpClient` 发送通知，不需要 Python（Windows 内置 SmtpClient 不支持 465 隐式 TLS，请用 587）。`js` 只依赖 Node.js 18+ 内置模块。

生成的脚本不会自动安装任何软件：找不到 restic 时直接退出并提示从 [restic 官方发布页](https://github.com/restic/restic/releases) 下载（建议 0.17 及以上）放入 PATH。

备份脚本的执行顺序：`restic unlock`（只清理已失效的锁）→ 可选 `init` → `backup` → 按保留策略 `forget`（可选 `--prune`）→ 可选 `check`。每一步都检查退出码，失败时按勾选的事件发送通知并以非零状态退出，便于 cron/systemd 发现失败。

`restic check` 默认不执行，在“保留策略与通知”中勾选“备份后执行 restic check（可选）”后才会加入脚本，同时出现“check 异常通知”选项。

可选通知事件：备份成功、备份失败、forget/prune 成功、forget/prune 失败、check 失败（仅在开启 check 时显示）、清理残留锁。新建脚本时默认勾选全部 Telegram 通知渠道；编辑已保存的脚本保留原有选择。`check` 的“抽检数据”对应 `--read-data-subset`（如 `5%`、`1/10`、`500M`），会下载部分数据，可能产生云存储流量费用。

表单在生成前会校验：备份源目录必须是绝对路径、不含 `..` 段或控制字符；标签不能含逗号、双引号或控制字符；Cron 必须是 5 段表达式或 `@daily` 等宏；keepWithin、大小上限、抽检比例按 restic 格式校验。服务端执行同样校验，不合法时返回 `400`。

`cron` 只生成一行 crontab 命令，不生成脚本或配置文件。

开启“恢复模式”后会生成恢复脚本，文件名为 `repo-restore.*`，配置文件为 `repo-restore-config.json`。恢复脚本只执行 `restic restore`，不会执行 backup、forget/prune、cron 或通知。

恢复模式字段：

- Snapshot ID：默认 `latest`，也可以填写具体快照 ID。
- 恢复目标目录：默认 `/restore`。
- 只恢复这些路径：可选，逗号分隔，会生成 `--include` 参数。
- Host 名称和标签：仅在 Snapshot ID 为 `latest` 时作为筛选条件写入恢复命令。

## 在目标服务器运行脚本

Python 示例：

```bash
python3 repo-backup.py
```

Shell 示例：

```bash
chmod +x repo-backup.sh
./repo-backup.sh
```

PowerShell 示例：

```powershell
pwsh ./repo-backup.ps1
```

运行脚本的服务器需要能访问对应的备份源目录和 restic 仓库。

恢复脚本示例：

```bash
python3 repo-restore.py
```

恢复脚本会把数据恢复到配置里的目标目录，不会覆盖 Urestic Web 服务的数据目录，除非你手动把目标目录指向那里。

## rclone 配置

容器默认包含 `rclone v1.76.0`。

Urestic 默认使用容器内隔离配置：

```text
/app/data/rclone/rclone.conf
```

Docker Compose 默认把宿主机 rclone 配置只读挂载到：

```text
/host-rclone/rclone.conf
```

需要导入时，进入“设置”页面点击“复制/新建 conf”。Urestic 只展示 remote 数量和名称，不在页面编辑 remote secret。

## 恢复包导入导出

进入“设置”页面可以导出或导入 Urestic 加密恢复包。导出和导入都必须输入恢复包密码。

恢复包包含：

- 仓库配置和 restic password。
- 存储对象（云存储账号凭证）。
- 云存储 key。
- 通知渠道和通知 token。
- 默认变量。
- `/app/data/rclone/rclone.conf` 内容。
- 服务器保存的全部脚本记录（旧版恢复包中的浏览器脚本导入后会上传到服务器）。
- 主题、语言等前端偏好。
- 过期阈值设置。

恢复包不包含 Web UI 管理员密码。需要恢复管理员密码时使用 `urestic reset-admin-password`。

导出的文件是 `formatVersion=3` 加密包，内部 payload 解密后是 `formatVersion=2` 配置。Urestic 不保存恢复包密码，忘记密码将无法导入该恢复包。

导入恢复包时会覆盖同名仓库和通知，并删除恢复包中不存在的仓库、通知、默认变量和 rclone.conf，以尽量恢复到导出时状态。

恢复包内含加密凭据，请按敏感文件保存，不要上传到公开仓库或发给不可信对象。

## 修改已保存的仓库和脚本

- **仓库管理 → 修改**：原表单会回填名称、地址和普通参数。同一后端下，密码和密钥留空会保留原值；切换后端时需要重新填写仓库密码，并核对地址和新后端凭据。修改的是 Urestic 保存的配置，不会修改远端仓库的密码或数据。
- **脚本管理 → 修改配置**：按生成记录回填仓库、脚本类型、路径、标签、保留策略、通知等选项。保存会重新生成这条记录的文件，不影响其他记录；已部署的副本需重新下载并替换。重新生成会覆盖同一记录的手工源码修改。
- 旧版生成文件仍可下载和手工编辑；有配套 JSON 的旧脚本可尝试回填表单后另存。仅有旧版 cron 命令时只回填可识别的调度时间，其余参数需要核对和重填。脚本记录和生成文件加密保存在 Urestic 服务器的 SQLite 中，换浏览器或清理浏览器数据不会丢失，并随加密恢复包迁移。升级后首次登录时，浏览器中旧版保存的脚本会自动上传到服务器并从浏览器移除；同一 ID 已存在时保留服务器上的版本。

## 操作与异常日志

登录后进入 **设置 → 日志**，可按关键词、类别和结果查询。日志存于 Urestic 的 SQLite 数据库，随数据卷保留，容器重建不会清空；网页只读。日志保留最近 90 天，最多 10,000 条（登录失败独立保留最多 1,000 条，其他事件最多 9,000 条）。升级前的运行日志不会补录，恢复包也不会导入或导出这份历史。

日志覆盖管理员登录、仓库和通知配置、通知测试、脚本生成、恢复包导入/导出、rclone 和密码变更等操作。快照删除和清空会记录任务 ID、仓库、数量和失败阶段，区分删除失败与快照已删除但 `prune` 失败。只有开始记录而没有完成结果时，不代表任务仍在运行；服务重启不会重跑任务，请检查仓库实际状态。

网页日志不采集请求内容、令牌、密码和 restic 原始输出，也不收集备份服务器上的脚本日志。服务启动等运行诊断仍通过容器日志查看。

来源 IP 在日志面板中单独成列，关键词搜索也能按 IP 查找；所有网页请求触发的事件都会记录，快照删除任务的各阶段记录提交者的 IP。升级前的旧记录没有 IP，显示为“—”。请求来自本机或 Docker 内网地址（即本机反向代理）时，记录 Cloudflare 传入的 `CF-Connecting-IP`；其他来源一律记录 TCP 直连地址，并忽略 `X-Forwarded-For`。因此 8085 端口只应绑定 `127.0.0.1`，由本机 Nginx 转发，且 Nginx 应只接受 Cloudflare 回源。这时 Nginx 自己的访问日志只能看到 Cloudflare 节点 IP；要记录访客 IP，请新增一个包含 `$http_cf_connecting_ip` 的 `log_format` 给该站点使用，不要开启 `real_ip_header`，否则按 Cloudflare IP 段放行的规则会拒绝所有访客。

## 常用命令

查看容器状态：

```bash
docker compose ps
```

查看日志：

```bash
docker compose logs -f urestic
```

停止服务：

```bash
docker compose down
```

更新 Docker Hub 镜像并重启：

```bash
docker compose pull
docker compose up -d
```
