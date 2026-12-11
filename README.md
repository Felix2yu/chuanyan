# 传言 · chuanyan

个人单用户的信号台：兼容 ntfy 的发送与订阅协议，把 `~/Git` 下的几十个开发应用汇入一个收件箱，并负责留存、搜索、固定与跨应用转发。

它不是公共推送基础设施，也不做多租户：一个实例、一个管理令牌、一套消息库。Apprise 不需要二次开发，把 host 换过来即可继续发送。

## 快速开始

```bash
make build
./bin/chuanyan serve
```

默认监听 `127.0.0.1:8787`，数据写入 `./data`。首次启动会在 `data/token` 生成管理令牌，`./bin/chuanyan token` 可随时打印。

Apprise 接入（替换 host / token / topic）：

```
ntfys://你的域名/主题?token=你的令牌&auth=token
```

本机访问默认允许匿名（`CHUANYAN_ALLOW_LOCAL_ANON=1`）；通过公网或反向代理访问时请设置 `CHUANYAN_TOKEN`，或把反向代理限制为内网。

### 环境变量

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `CHUANYAN_LISTEN` | `127.0.0.1:8787` | HTTP 监听地址 |
| `CHUANYAN_DATA_DIR` | `./data` | SQLite、令牌与附件目录 |
| `CHUANYAN_BASE_URL` | `http://127.0.0.1:8787` | 生成附件链接、Apprise 示例使用 |
| `CHUANYAN_TOKEN` | 自动生成 | 管理令牌；也可用 `--token` |
| `CHUANYAN_RETENTION` | `720h` | 全局默认保留；`forever` / `0` 表示永久 |
| `CHUANYAN_APPS_ROOT` | 空 | 本机应用发现目录，如 `~/Git` |
| `CHUANYAN_ALLOW_LOCAL_ANON` | `1` | 回环地址免令牌 |
| `CHUANYAN_ATTACHMENT_MAX_MB` | `25` | 单个附件上限 |
| `CHUANYAN_MESSAGE_MAX_KB` | `64` | 单条消息正文上限 |
| `CHUANYAN_PRUNE_INTERVAL` | `30s` | 过期清理扫描周期 |
| `CHUANYAN_KEEPALIVE` | `45s` | SSE/WS 心跳 |
| `CHUANYAN_CORS_ORIGIN` | `*` | CORS 来源 |

## 核心模块

| 模块 | 位置 | 职责 |
| --- | --- | --- |
| 配置 | `internal/config` | 环境变量、时长解析（`30d` / `forever`） |
| 数据模型 | `internal/model` | ntfy 线格式、管理侧扩展字段、Action/Attachment |
| 存储 | `internal/store` | SQLite：消息、主题、来源、路由、投递、设置、清理 |
| ntfy 边缘 | `internal/server/publish*.go`、`subscribe.go` | 发布、订阅、历史、已读/清空、附件 |
| 管理 API | `internal/server/admin.go` | 收件箱、主题、设置、SSE 管理流 |
| 桥接 | `internal/server/bridge_api.go`、`internal/bridge` | 来源、路由、入站、投递重试、Webhook 签名 |
| 备份 | `internal/backup` | `backup` 子命令：`VACUUM INTO` 快照 + 附件，打 zip 到 stdout |
| 实时 | `internal/realtime` | 进程内 SSE/WS 订阅广播 |
| 发现 | `internal/discovery` | 只读扫描 `~/Git` 的 go.mod、compose、README 等通知痕迹 |
| 前端 | `web/` | React 19 + Vite；收件箱 / 桥接网络 / 设置 |
| 嵌入 | `internal/web` | 生产构建嵌入单二进制 |

## 数据模型

- **messages**：`id`、`seq`（游标）、`topic`、`title/body`、`priority`、`tags`、`click/icon`、`actions`、附件元数据、`source/source_kind`、`sequence_id`、`created_at/deliver_at/delivered_at`、`expires_at`、`pinned`、`read_at`。
- **topics**：`id`、`description`、`color`、`retention_seconds`（`-1` 跟随全局、`0` 永久、`>0` TTL）、`max_messages`、统计计数。
- **sources**：应用的独立身份，`token` 只能发布到 `default_topic`；同时用于桥接入站与拉取。
- **routes**：`match_topic`（精确 / `*` / glob）、`match_source`、`min_priority`、`target_type`（`webhook` / `ntfy`）、`target_url`、`secret`。
- **deliveries**：每次出站投递的状态、尝试次数、下次重试、响应码与错误。
- **settings**：实例名、全局保留、全局条数上限、管理令牌。

附件按 `data/attachments/<id 的 sha256 首字节 hex>/<id>.bin` 存放，数据库只存相对路径与公开 URL；消息删除或过期时一并清除。

## 接口兼容范围

已兼容（Apprise 与常见 ntfy 客户端可直接使用）：

- `POST /`、`POST/PUT /{topic}`、`POST/PUT /{topic}/{publish|send|trigger}`
- 认证：`Authorization: Bearer`、Basic（token 作密码或用户名）、`?token=`、`X-Chuanyan-Token`
- 头：`X-Title`（含 `Title`/`ti`/`t`）、`X-Priority`（含 `Priority`/`prio`/`p`）、`X-Tags`、`X-Click`、`X-Icon`、`X-Actions`、`X-Delay`、`X-Retain`、`X-Cache`、`X-Filename`、`X-Message`
- 正文：裸文本、JSON、`PUT ?filename=` 原始文件上传
- 订阅：`/{topic}/{json|sse|raw|ws}`，支持逗号分隔多主题、`poll=1`、`since=`（时间戳/时长/消息 ID/`all`/`latest`）、`scheduled=1`、按 `id`/`message`/`title`/`priority`/`tags` 过滤
- 检索与操作：`GET /v1/topics`、`GET /v1/search`、`/{topic}/{id}/read|clear|delete`
- 附件：`GET /file/{id}`（支持 `?token=`）

内容语义与 ntfy 对齐，并有测试锁定：

- **优先级**：`1`–`5` 与 `min`/`low`/`default`/`high`/`max`/`urgent` 一一对应，非法值返回 400；同时忽略反代注入的 RFC 9218 `Priority: u=*, i`。
- **Markdown**：`X-Markdown: yes|true|1`、`Markdown`/`md` 别名、`Content-Type: text/markdown`（含 charset 参数）、JSON `markdown: true` 四种入口都会输出 `content_type: text/markdown`；渲染支持粗体、斜体、行内代码、代码块、链接、图片、标题、列表、引用与分隔线。
- **标签与 emoji**：按 ntfy 文档使用完整 gemoji 短码表（约 1800 个）；匹配短码的标签转成 emoji 前置到标题，无标题时前置到正文；未匹配标签才以文字 chips 展示。支持 RFC 2047 编码的非 ASCII 标签/标题。
- **动作按钮**：`X-Actions` 与 JSON `actions` 均支持，header 中带逗号/分号的值可用单/双引号包裹；`copy` 动作输出 `value` 而非 `url`。
- **订阅过滤**：`tags` 为 AND（必须全部命中），`message`/`title` 为精确匹配，`priority` 支持逗号分隔的多值 OR；查询参数大小写不敏感。

明确未覆盖或刻意不同：

- 不做邮件、电话、Firebase/APNS、UnifiedPush、模板消息与 poll request（个人实例的非目标）。
- 定时支持 Unix 时间戳、RFC3339 与 `30m`/`3h`/`2 days` 这类时长；ntfy 的英文自然语言时间（`10am`、`tomorrow, 3pm`）与 `X-Timezone` 尚未实现。
- 个人策略取代 ntfy 公共实例限制：消息 64 KB、附件 25 MB、附件随消息保留策略过期，而不是 4 KB / 15 MB / 3 小时。
- `X-Icon` 接受任意 http(s) 图片地址（ntfy 仅 JPEG/PNG），当前前端详情不展示 icon。

管理侧（仅本前端与桥接使用）：`/api/v1/bootstrap`、`/messages`、`/topics`、`/settings`、`/stream`、`/bridge/*`。

刻意不做：注册与多用户 ACL、计费、集群、邮件/短信、Firebase/APNS、iOS/Android 官方 App 的完整协议面。个人场景下这些只会增加攻击面。

## 消息流转

1. 发布请求被归一化：主题、优先级、标签、定时、保留、动作按钮、附件。
2. 计算到期时间（单条 `retain` > 主题 > 全局），写入 SQLite；定时消息先存为未投递。
3. 立即消息广播到管理 SSE 与 ntfy 订阅端（`json/sse/raw/ws`）。
4. 路由匹配（主题、来源、最低优先级）生成待投递记录。
5. 投递器按 10s 起指数退避最多 6 次；Webhook 带 `X-Chuanyan-Timestamp` 与 HMAC-SHA256（签名内容 `timestamp.body`），ntfy 目标直接按协议转发。
6. 清理器每 30 秒删除过期消息与超出主题条数上限的旧消息；固定消息永不参与自动清理。永久保留通过 `retention_seconds=0` 或 `retain=forever` 表达。

## 前端

- **收件箱**：列表 + 详情双栏；未读、已固定、定时投递、主题、搜索；批量已读/固定/删除；Markdown、附件预览、动作按钮；SSE 实时流入；深色模式；移动端抽屉与单栏详情。
- **桥接网络**：应用（source）卡片、路由、投递日志、本机应用发现与一键接入；每个应用可直接跳到对应主题收件箱。
- **设置**：实例名、全局保留、令牌查看/轮换、Apprise 接入示例、清理触发、外观、兼容范围。
- 快捷键：`C` 新消息、`/` 搜索、`J/K` 上下切换、`Esc` 关闭。

开发时分两个终端：`make dev` 起后端（`go run ./cmd/chuanyan serve`），另开一个终端 `cd web && pnpm dev` 起 Vite（已代理 `/api`、`/v1`、`/file` 到 `:8787`）。

生产 `make build` 调 `scripts/build.sh`：构建前端 → 把 `web/dist` 同步到 `internal/web/dist`（`go:embed` 位）→ 编出 `bin/chuanyan`。不要在仓库根直接 `go build .`，main 包在 `cmd/chuanyan/`。

## 部署

镜像由 GitHub Actions 在推送到 `main` 后构建并发布到 GHCR，amd64 / arm64 合成同一 manifest，公开仓库可直接匿名拉取：

```bash
docker compose pull && docker compose up -d
```

| 项 | 值 |
| --- | --- |
| 镜像 | `ghcr.io/felix2yu/chuanyan:latest`，或钉版本 `:v1.2.3` |
| 监听 | 容器内 `:8787`（由 `CHUANYAN_LISTEN` 控制，默认已是 `:8787`） |
| 数据目录 | `/app/data` 卷：`chuanyan.db`、`attachments/`、`token` |
| 必须设置 | `CHUANYAN_BASE_URL` 为客户端可达地址 —— 附件链接与 Apprise 示例都用它拼绝对地址 |
| 降权 | 基镜按 `PUID`/`PGID`（默认 1000:1000）chown 数据目录；绑定挂载时把它改成宿主目录属主即可 |
| 探活 | `GET /v1/health`（免鉴权，配了令牌也不会 401） |

前面挂反向代理时，`CHUANYAN_BASE_URL` 必须写外部地址，否则附件链接会指向容器内的 `127.0.0.1`。

## 备份与恢复

内嵌 SQLite 的应用要提供自导出（契约见 `Felix2yu/.github` 的 `docs/backup.md`），本仓库实现了 `backup` 子命令：

```bash
./bin/chuanyan backup > chuanyan-backup.zip
# 容器内：docker exec chuanyan /app/chuanyan backup > chuanyan-backup.zip
```

- 产物是 zip，含 `chuanyan.db` 与 `attachments/`。数据库用 `VACUUM INTO` 取事务一致快照，而不是复制 `.db`/`-wal`/`-shm`（活跃写入下直接复制会周期性产出损坏副本）。
- stdout 只承载备份数据，进度与错误一律走 stderr；数据库不存在时报错并退出 1，不会静默创建空库。
- `docker-compose.yml` 已声明 `BACKUP_SQLITE_CMD=/app/chuanyan backup` 与 `BACKUP_SQLITE_EXT=zip`，`docker-db-auto-backup` 可直接识别。
- **只备份数据库不备份附件是错的**：消息里的附件引用指向 `attachments/`，所以这里把两者打成一个包。

恢复：停服务 → 把 zip 解压覆盖到数据目录（`chuanyan.db` 与 `attachments/`）→ 修属主与 PUID/PGID 一致 → 启动。

## 实现优先级

1. **P0 已完成**：ntfy 发布/订阅、消息落库与收件箱、管理 API、SSE 实时、附件、令牌。
2. **P1 已完成**：桥接来源与路由、投递重试与日志、本机应用发现、拉取式收件、结构化入站。
3. **P2 已完成**：三层保留、永久保留、定时投递、固定、动作按钮、Markdown、批量管理、搜索。
4. **P3 持续**：前端细节、移动端密度、更多应用接入模板、可观测性。
