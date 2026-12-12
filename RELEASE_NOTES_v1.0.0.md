# 传言 Chuanyan v1.0.0 发布说明

- **发布日期**：2026-12-12
- **版本**：v1.0.0
- **定位**：个人单用户通知与消息桥梁，支持 Apprise 的 `ntfy://` / `ntfys://` 投递地址，单二进制 + SQLite
- **状态**：v1 范围（Apprise 投递入口）已完成；原规格中的官方 ntfy 订阅/回放能力已从范围中移除，投递契约以 `chuanyan://` 为准（见 [docs/protocol.md](docs/protocol.md)）

## 概览

传言把分散在各应用、脚本和自托管服务里的提醒，汇聚到同一个个人信号台：在第三方应用中沿用 Apprise 的 `ntfy://` / `ntfys://` 地址即可投递，传言负责持久化、实时接收、统一查看、保留清理，以及按规则转发到 Webhook 或其他主题。

v1.0.0 是首个正式版本，包含 Apprise 投递入口、管理 API、React 前端、规则投递、安全加固、容器化与运维收口。

## 版本亮点

- **Apprise 零改造迁移**：现有 `ntfy://` / `ntfys://` 配置直接指向传言即可发送文本、Markdown 与附件。
- **完整个人消息中心**：主题、搜索、优先级、标签、未读、钉住、删除、附件预览、实时新消息与多标签页同步。
- **默认永久保留**：全局 / 主题 / 钉住三级保留策略，启动与定时清理，附件随消息回收。
- **单用户安全模型**：管理员令牌引导 Web 会话；应用令牌按 `publish|subscribe` 和主题模式授权，可独立撤销并识别消息来源。
- **规则桥梁**：条件匹配后 Webhook 或主题转发，异步 worker、指数退避、投递记录、人工重试、深度与规则路径环路保护。
- **交付与运维就绪**：内嵌前端单二进制、`--version`、`/healthz`、结构化日志、Dockerfile / Compose、数据卷与备份说明。

## 功能说明

### 投递入口

- 无附件投递：`POST /` JSON，字段为 `topic`、`title`、`message`；远程附件使用 `attach`、`filename`。
- 附件投递：`POST /<topic>?filename=...`，请求体为附件原始字节，标题与正文通过 query 传递。
- 投递头：`X-Priority`、`X-Tags`、`X-Click`、`X-Icon`、`X-Markdown`、`X-Actions`，与 Apprise 的 ntfy 插件一致。
- 认证：`Authorization: Bearer` 或 Basic（凭据位于 URL 用户名/密码位），按令牌权限与主题模式授权。
- 附件：原子落盘、SHA-256 记录、认证下载、Range、图片内联预览；远程附件仅保存 URL。

### 消息中心

- 主题导航与未读徽标，关键词搜索、状态 / 优先级 / 标签 / 钉住筛选，筛选条件写入 URL。
- 游标分页与无限加载，已读 / 未读、钉住、删除、全部已读、清空主题。
- 详情支持 Markdown 安全渲染（跳过原始 HTML、链接安全属性）、附件预览与下载、`view/copy/http` 动作；HTTP 动作需用户确认并展示状态码与摘要。
- 管理端 SSE 实时刷新，断线状态与重连补拉，BroadcastChannel 多标签页同步。
- 三态外观（跟随系统 / 浅色 / 深色）与四套强调色；桌面、平板、手机三档响应式布局。

### 认证与授权

- 首次启动引导管理员令牌，数据库只保存哈希；之后仅可通过令牌登录 Web。
- 应用令牌支持权限组合与精确 / 前缀主题模式，一次性展示秘密，撤销立即生效，记录最近使用时间。
- 支持 `Authorization: Bearer`、Basic（密码或用户名承载令牌，兼容 Apprise）、Web 同源 Cookie。
- 会话 Cookie 为 `HttpOnly`、`SameSite=Strict`，代理 HTTPS 场景自动加 `Secure`。

### 规则与投递

- 按来源主题、最低优先级、必需标签匹配，动作支持 Webhook 与主题转发。
- Webhook 自定义请求头与 HMAC 签名密钥使用 AES-256-GCM 加密存储，API 不回显密钥；规则可启停、测试匹配与测试目标。
- 出站签名按 `HMAC-SHA256(secret, timestamp+"."+body)` 计算，经 `X-Chuanyan-Timestamp` 与 `X-Chuanyan-Signature` 传递；接收端验签约定见 README。
- 投递状态机 `pending / retry / success / dead`，超时、指数退避、最大尝试次数、人工重试与重启恢复。
- 桥接深度最多 8，已执行规则路径不重复，避免规则环路。

### 保留与清理

- 全局、主题继承、永久、自定义时长四种策略；钉住消息受保护。
- 启动时立即清理，随后按 `CHUANYAN_CLEANUP_INTERVAL` 周期执行。
- 清理会删除到期事件、当前投影与附件文件，并持久化最近一次清理计数。
- 附件总占用配额可选，超限上传返回 413 且不影响已有附件。

### 管理 API 与前端

- `/api/v1` 覆盖 `auth`、`overview`、`topics`、`messages`、`tokens`、`rules`、`deliveries`、`settings`、`events`、`maintenance`。
- 统一响应形状：成功 `{data: ...}`，失败 `{error: {code, message}}`；未知管理 API 返回 JSON 404。
- 设置页展示环境变量只读项、全局保留可写项、清理统计、附件占用与健康状态。

## 兼容范围

### 已支持

- Apprise 1.9.6 的 `ntfy://` 与 `ntfys://`：文本、Markdown、优先级、标签、点击、图标、本地附件、远程附件。
- 投递地址中的 Bearer / Basic 凭据，以及 Web 同源会话。
- 管理端实时事件、消息分页查询与附件下载。

真实互操作验证使用 Apprise 1.9.6 经 `ntfy://` / `ntfys://` 投递，并通过管理 API 断言消息字段与附件 SHA-256。

### v1 明确不支持

- 账号注册、多用户、组织、套餐与计费。
- 定时发送、模板渲染、邮件 / 短信 / 电话 / Firebase / APNs / Web Push / UnifiedPush。
- Matrix、S3、Postgres、集群与多节点同步。
- 官方 ntfy 服务的订阅/回放协议与公共实例限额策略；投递入口只接受 Apprise 实际发出的请求形状，未知参数会被忽略。
- `?token=` 与 `X-Chuanyan-Token` 认证方式：客户端统一使用 `Authorization: Bearer` 或 Basic（Apprise 走 Basic），Web 侧使用同源会话 Cookie。

## 安全说明

- 无公开注册入口；默认只监听 `127.0.0.1:8090`。
- 管理员令牌在引导时校验形态：必须以 `tk_` 开头且至少 16 个字符；未提供时自动生成高熵令牌并仅在启动日志显示一次。
- 附件按不可信内容处理：仅安全光栅图片允许内联，SVG / HTML 等强制下载，所有附件响应附带 CSP 沙箱与同源限制。
- 管理 API 非安全方法校验 Origin / Sec-Fetch-Site；Cookie 会话为 `SameSite=Strict`。
- 登录限流仅信任回环反向代理传入的 `X-Forwarded-For`，公网客户端无法伪造来源 IP 绕过。
- 访问日志只记录方法、路径、状态与耗时，不记录查询参数、正文、令牌或附件内容；投递与动作错误中的 URL 会脱敏。
- 远程 `Attach` 只保存 URL、不主动抓取；Webhook 仅管理员可配置且限制为 `http(s)`。若部署在不可信网络，建议通过防火墙限制出站地址。

## 性能与稳定性

- 10,000 条消息、5 个主题：概览、主题统计、关键词搜索、游标分页与未读统计结果正确；常规列表接口本机平均 **0.4–10ms**，低于 200ms 目标。
- 游标分页完整遍历 10,000 条消息，无重复、无遗漏。
- 20 个并发写入者发布 500 条消息，同时以 1 秒周期清理过期数据：零失败、零 `database is locked`、消息无丢失。
- 管理端事件订阅重复关闭后 Hub 订阅者数量回到基线；慢消费者被安全断开；`go test -race ./...` 全量通过。

## 安装与升级

### 单二进制

```bash
make build
CHUANYAN_DATA_DIR=/path/to/data \
CHUANYAN_ADMIN_TOKEN=tk_你的管理员令牌 \
./bin/chuanyan
```

构建时可通过 `VERSION`、`COMMIT` 注入发布版本：

```bash
VERSION=v1.0.0 make build
./bin/chuanyan --version
```

### Docker / Compose

```bash
CHUANYAN_ADMIN_TOKEN=tk_你的管理员令牌 docker compose up -d --build
```

- 数据卷 `chuanyan-data` 挂载到 `/app/data`，包含数据库、附件与 `secret.key`（旧版挂载在 `/data` 的卷需手工迁移内容）。
- 镜像为装配式：公共基镜按 `PUID`/`PGID`（默认 `1000:1000`）对数据目录 chown 后降权运行，内置健康检查。
- 镜像不含 Node/Go 工具链：先 `make build` 产出 `bin/chuanyan`，再 `docker build -t chuanyan:local .`（`make docker` 等价）；跳过前置构建会因 `COPY bin/chuanyan` 失败。

### 数据与备份

数据目录包含三部分，备份时必须同时覆盖：

```text
chuanyan.db (+ -wal/-shm)   SQLite 数据库
secret.key                  规则敏感头加密密钥
attachments/                本地附件文件
```

在线一致性备份使用 `./bin/chuanyan backup > backup.zip`（容器内 `docker exec chuanyan /app/chuanyan backup > backup.zip`），导出包含 `chuanyan.db`（`VACUUM INTO` 快照）、`secret.key` 与 `attachments/`；恢复时替换数据库并删除旧的 `-wal` / `-shm`。丢失 `secret.key` 将无法解密已保存的 Webhook 敏感头。

### 版本确认

- `./bin/chuanyan --version`
- `GET /api/v1/overview` 的 `version` / `commit` 字段
- `GET /healthz` 返回 `{"status":"ok"}`（不暴露版本与内部细节）

## 验收对照

| 验收项 | 结果 |
|---|---|
| AC-1 Apprise 零改造文本与附件 | 通过，真实 Apprise 1.9.6 互操作 |
| AC-2 Apprise 投递参数与错误行为 | 通过，表驱动测试覆盖 |
| AC-3 管理端实时事件与分页查询 | 通过，含断线重连 |
| AC-4 消息中心查看与管理 | 通过，API 与浏览器断言 |
| AC-5 永久保留与可配置清理 | 通过，含边界时间与附件回收 |
| AC-6 单用户认证、授权与撤销 | 通过，认证矩阵与 Cookie 属性 |
| AC-7 规则转发、重试与环路保护 | 通过，状态机与持久化投递 |
| AC-8 持久化、迁移与单二进制交付 | 通过，重启与容器构建验证 |
| AC-9 个人规模响应速度与稳定性 | 通过，10k 数据与 race 测试 |
| AC-10 跨应用接入体验 | 通过，令牌与可复制示例 |
| AC-11 视觉、响应式与可访问性 | 通过，三档视口与浏览器端到端断言 |
| AC-12 运维可观测性与错误诊断 | 通过，健康检查、结构化日志与投递详情 |

## 已知限制

- 仅支持单用户与单进程部署，不提供集群、多节点同步或应用内 TLS；需要外部访问时请置于 TLS 反向代理之后。
- 附件总配额采用写入前后校验，极端并发上传可能短暂超出配额，随后由清理与拒绝策略收敛。
- 不提供官方 ntfy 订阅端点；历史消息请使用管理端分页查询。
- v1 不承接官方 ntfy 的过滤器与公共实例限额行为。

## 验证命令

```bash
go vet ./...
go test ./...
go test -race ./...
make build
make interop
```

详细部署、环境变量、备份与安全边界见 [README.md](README.md)。
