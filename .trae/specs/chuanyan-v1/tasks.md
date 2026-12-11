# 传言 Chuanyan v1 - 实施计划

## 技术设计基线

### 核心模块

```text
cmd/chuanyan/                 入口、配置、优雅退出、依赖装配
internal/config/              环境变量/启动参数、数据目录与密钥文件
internal/model/               与 ntfy 线协议无关的领域类型、校验和优先级
internal/store/               SQLite 迁移、事务、消息投影、令牌/规则/投递/设置查询
internal/auth/                管理员初始化、令牌哈希、Bearer/Basic/Cookie、主题授权
internal/ntfy/                ntfy DTO、发布参数解析、action 解析、JSON/SSE/raw/WS handler
internal/message/             发布/更新/已读/删除/查询/保留策略等用例服务
internal/stream/              单进程实时事件枢纽、订阅者生命周期与有界通道
internal/attachment/          附件落盘、原子写入、哈希、读取与清理
internal/bridge/              规则匹配、异步 worker、Webhook/主题转发、退避与环路保护
internal/server/              /api/v1 管理 API、会话、CSRF/Origin 防护、统一错误与静态资源路由
internal/retention/           启动及定时清理、策略计算、附件与控制事件回收
internal/static/              go:embed 前端产物与 SPA fallback
web/                          React + TypeScript + Vite 单页应用
```

依赖方向：`server/ntfy -> message/auth/bridge/store`，`message -> store/model/stream/attachment`，`bridge -> message/store/model/secret`，`app` 负责装配并持有各服务生命周期；`store/model` 不依赖 HTTP。实时枢纽只传递已提交事件，不直接修改数据库。

### 数据模型（SQLite）

所有时间字段使用 Unix 秒；内部 `seq` 为自增整数，仅用于稳定排序和断线恢复，不暴露为 ntfy 消息 ID。

| 表 | 关键字段与约束 | 用途 |
|---|---|---|
| `schema_migrations` | `version PK`, `applied_at` | 有序迁移；启动时执行未应用版本 |
| `settings` | `key PK`, `value_json NOT NULL`, `updated_at` | 运行时设置与最近清理统计；仅 `retention_seconds` 可写，正文/附件上限、总配额与清理间隔来自环境变量并在管理端只读展示 |
| `topics` | `id PK`, `name TEXT UNIQUE`, `display_name`, `description`, `retention_mode`, `retention_seconds`, `created_at`, `updated_at`, `last_message_at` | 协议主题及显示/保留配置；`name` 匹配 `^[-_A-Za-z0-9]{1,64}$` |
| `messages` | `seq INTEGER PK AUTOINCREMENT`, `id TEXT UNIQUE`, `topic_id FK`, `sequence_id`, `event`, `time`, `expires_at`, `title`, `body`, `priority`, `tags_json`, `click`, `icon`, `actions_json`, `content_type`, `attachment_json`, `cacheable`, `origin_token_id`, `bridge_depth`, `bridge_path_json`, `root_message_id`, `created_at`；`(topic_id, sequence_id)`、`(topic_id,time)`、`(expires_at)`、`(event,seq)` 索引 | 不可变事件日志：普通消息、更新、已读/删除控制事件；用于回放与审计 |
| `message_state` | `topic_id`, `sequence_id`, `current_message_id`, `read_at`, `pinned`, `deleted_at`, `updated_at`；PK `(topic_id,sequence_id)`；`(current_message_id)` 唯一 | 每个逻辑消息的当前投影和单用户状态；列表默认只看 `deleted_at IS NULL` 的当前版本 |
| `attachments` | `id PK`, `message_id`（事件 ID）, `storage_key`, `name`, `mime_type`, `size`, `sha256`, `created_at`, `deleted_at`；`storage_key UNIQUE` | 本地文件元数据；消息更新/删除/过期后由清理器回收 |
| `tokens` | `id PK`, `name`, `prefix`, `token_hash UNIQUE`, `permissions_json`, `topic_patterns_json`, `is_admin`, `created_at`, `last_used_at`, `revoked_at` | 应用/管理员令牌；只存 SHA-256，主题模式支持精确与末尾 `*` |
| `sessions` | `id PK`, `session_hash UNIQUE`, `expires_at`, `created_at`, `last_seen_at` | 管理员 Web 会话；Cookie 只带随机原始会话 ID |
| `rules` | `id PK`, `name`, `enabled`, `source_pattern`, `min_priority`, `required_tags_json`, `action_type`, `target_topic`, `webhook_url`, `method`, `headers_enc`, `created_at`, `updated_at` | 转发规则；Webhook 自定义头整体加密，API 只返回掩码 |
| `deliveries` | `id PK`, `rule_id`, `message_id`, `status`, `attempts`, `max_attempts`, `next_attempt_at`, `last_http_status`, `last_error`, `idempotency_key`, `created_at`, `updated_at`, `completed_at`；`UNIQUE(rule_id,message_id)`、`(status,next_attempt_at)` | 规则匹配与投递状态机；`message_id` 为文本，允许不缓存消息的即时记录，不设强制外键 |

`message_state` 不按用户复制。钉住/已读属于逻辑 `sequence_id`，不属于某次修订。永久消息的 `expires_at` 为 `NULL`；有限消息为创建/更新时计算的 Unix 秒。控制事件也有保留期限，但不作为消息卡片展示。

### 接口兼容范围

**必须兼容的 ntfy 接口**

| 能力 | v1 范围 |
|---|---|
| 发布 | `POST/PUT /<topic>`；`POST /` JSON；`GET /<topic>/publish|send|trigger`；query/header/JSON 字段；短别名；成功返回消息 JSON |
| 发布字段 | `topic,title,message,priority,tags,click,icon,actions,attach,filename,markdown,content_type,cache,sequence_id`；`delay/email/call/firebase/unifiedpush/template/poll_id` 不支持并返回明确错误 |
| 更新/状态 | `PUT/POST /<topic>/<sequence-id>`；`DELETE /<topic>/<sequence-id>`；`GET /<topic>/<sequence-id>/delete`；`GET/PUT /<topic>/<sequence-id>/read|clear` |
| 订阅 | `/<topic>/json|sse|raw|ws`；逗号分隔多主题；`poll=1`、`since`、`scheduled=1` 以外的常用过滤不承诺 |
| 认证 | `Authorization: Bearer tk_...`；Basic 密码为令牌，或用户名承载令牌；Web 管理员会话用于同源 SSE/附件/管理 API |
| 附件 | 原始请求体 + `filename`；远程 `Attach` URL 仅保存；认证下载；图片预览 |
| Action | 最多 3 个；解析并返回 `view/http/copy`；`broadcast` 不支持；HTTP 动作由用户在界面确认后执行 |

**v1 不提供**：账号注册/登录密码、邮件/电话、Firebase/APNs/Web Push、UnifiedPush、定时发送、模板、Matrix、S3、集群、完整过滤器（如 `priority=`、`tags=`、`message=`）及 ntfy 公共实例限额响应。未知字段不得被静默解释为成功：对已知但不支持的发布参数返回 `400`/`501`，对可忽略的未知 query 参数保持宽容。

**管理 API（`/api/v1`）**：`auth/login|logout|me`；`overview`；`topics` 及单个主题配置；`messages` 查询/详情/已读/钉住/删除/全部已读；`tokens`；`rules` 与测试；`deliveries` 与重试；`settings`；`events`（管理端 SSE）；`healthz` 位于根路径。统一响应为 `{data:...}` 或 `{error:{code,message}}`，ntfy 路由继续使用 ntfy 错误形状。

### 消息流转机制

1. HTTP 认证得到令牌与来源应用，校验主题模式和 `publish|subscribe|manage` 权限。
2. 解析 header/query/JSON/原始字节，规范化 UTF-8、优先级、标签、URL、动作和大小限制。
3. 解析/创建主题，计算 `expires_at`；普通消息和 sequence 更新写入 `messages`，同步 upsert `message_state`，同一事务提交。
4. 本地附件先写临时文件并 fsync/原子 rename，再提交消息；若数据库失败则删除新文件。消息提交后才允许下载和转发。
5. 向实时枢纽发布已提交事件；订阅者按主题过滤，有界通道满时断开慢消费者并要求其用 `since` 恢复，避免阻塞发布。
6. 发布接口返回 ntfy JSON；随后 bridge 异步匹配规则。持久化消息的任务在重启后从 `deliveries` 恢复，`cache=no` 只在当前进程内执行且不重试。
7. Webhook 发送结构化 ntfy 形状 JSON + `source`/`bridge` 元数据；主题转发走内部发布用例，增加 `bridge_depth` 和已执行规则路径。同一规则路径不重复执行，深度最多 8。
8. 已读/删除先更新投影并写控制事件，再广播；清理器删除到期事件、投影和附件，同时输出不含正文的计数日志。

### 实现优先级

- **P0（先打通可靠收发）**：T1–T7，数据库、认证、ntfy 发布/订阅、附件、保留和管理查询。
- **P1（形成可用产品与桥梁）**：T8–T12（含 T8.5），规则投递、后端收口、完整 Web UI、真实 Apprise 验证。
- **P2（交付与长期运行）**：T13，性能/并发/安全加固、打包和运维验收。

### 当前实现快照（T1–T13 完成后）

| 领域 | 已实现能力 |
|---|---|
| 发布兼容 | `POST/PUT /<topic>`、`POST /` JSON、GET publish/send/trigger、sequence 更新、header/query/JSON 字段、优先级/标签/动作/Markdown、`cache=no` |
| 订阅兼容 | json/sse/raw/ws、多主题、`poll=1`、`since`（all/latest/none/时长/Unix/ID）、Last-Event-ID、慢消费者断开 |
| 消息管理 | 已读/未读、钉住、删除、主题清空、控制事件、游标分页、关键词/优先级/标签/状态筛选、详情与来源应用 |
| 保留清理 | 全局/主题继承/永久/自定义时长、钉住保护、启动+定时清理、附件回收、最近清理统计持久化 |
| 认证授权 | 管理员引导、Bearer/Basic/Apprise token-in-username、Cookie 会话、令牌 CRUD/撤销、主题模式授权、登录限流、CSRF/Origin |
| 规则投递 | 条件匹配、Webhook/主题转发、AES-256-GCM 请求头加密与掩码、异步 worker、超时/指数退避/dead/人工重试/重启恢复、深度与规则路径环路保护、`cache=no` 即时投递 |
| 管理 API | overview/topics/messages/tokens/rules/deliveries/settings/events/maintenance、规则 test-match/test-target、受控 action 执行 |
| 运维收口 | HTTP 动作按 `message_id + action_index` 执行（无任意 URL）、最近清理统计、附件总占用配额、环境配置只读标记 |
| 前端外壳 | React Router + 统一 API client（`{data,error}` 解析、401 全局清理）、登录/退出与路由守卫、响应式侧边栏与移动底部导航、连接状态与未读概览、三态外观（跟随系统/浅色/深色）+ 四套强调色、设置页与模块路由 |
| 前端收件箱 | 主题导航与未读徽标、搜索/状态/优先级/标签/钉住筛选（写入 URL）、无限加载、未读与优先级视觉、三栏/抽屉/单栏响应式；详情 Markdown 安全渲染（跳过原始 HTML、链接安全属性）、附件预览/下载、view/copy/http 动作（HTTP 需确认并展示状态码与摘要）、已读/钉住/删除/全部已读/清空主题、测试发送对话框；管理 SSE 实时刷新、断线状态与重连补拉、BroadcastChannel 多标签页同步 |
| 前端管理页 | 主题显示名/说明/保留策略编辑与清空确认；令牌创建（权限/主题模式）、一次性秘密、可复制的 Apprise/curl/JSON/SSE 示例、撤销与最近使用；规则编辑器与敏感头掩码（未修改提交 null、显式清空提交 `{}`）、启停、测试匹配/目标、删除；投递状态筛选、详情（规则/消息/HTTP 状态/尝试次数/脱敏错误）与人工重试；设置页全局保留可写、环境项只读标注、清理统计/附件占用/健康状态与 SSE 自动刷新 |
| 交付基础 | SQLite 迁移 0002、结构化访问日志与 `request_id`、优雅退出、单二进制嵌入 SPA、健康检查、`--version` 与管理端版本字段、多阶段 Dockerfile 与 Compose 数据卷、`README.md` 部署/备份说明 |
| 性能与安全加固 | 10,000 条消息规模下的统计/搜索/分页基准与并发发布+清理测试；Hub 订阅者生命周期与慢消费者断开测试；附件内联白名单 + CSP 沙箱、管理 API 未知路径统一 404、管理员令牌形态校验、仅信任回环代理的 `X-Forwarded-For` |
| 外部互操作 | `interop/` 独立 Go module 引用官方 `heckel.io/ntfy/v2` 客户端；`interop/run.sh`（`make interop`）在临时端口/数据目录/令牌下运行固定版本 Apprise 1.9.6 与官方客户端，覆盖 `ntfy://`/`ntfys://`、文本/Markdown/优先级/标签/点击/图标/本地与远程附件、JSON/SSE 订阅与 since 恢复 |

已验证：`go test ./...`、`go vet ./...`、`make build`、关键包 `go test -race`，以及真实二进制“创建规则→发布→主题转发→投递成功”冒烟；T8.5 另有动作执行、清理统计、配额与设置边界的单测；T9 用无头 Chromium 在 1440/1024/390 视口验证登录跳转、主题持久化、无横向溢出与首屏无闪烁；T10 另以 36 项浏览器断言覆盖筛选/搜索、Markdown 安全、自动已读、复制、HTTP 动作取消与执行、钉住、测试发送、SSE 实时新增、删除、全部已读与三档视口，并单测验证 BroadcastChannel 收发两个方向。T11 以 52 项无头 Chromium 断言覆盖令牌创建/一次性秘密/示例复制与真实 curl 发布、主题与全局设置持久化、规则掩码头保存、启停/测试/增删改、投递详情与重试、环境项只读、附件上传后维护统计自动刷新，并复核 1440/1024/390 无横向溢出。T12 以 `interop/run.sh` 完成外部互操作验证：Apprise 1.9.6 经 `ntfy://` 发送文本、Markdown、远程附件与本地附件，经 `ntfys://`（临时 TLS 终止代理 + 自签 CA）发送消息；断言标题/正文/优先级/标签/click/icon/content_type、附件名/大小与下载内容 SHA-256；官方 ntfy Go 客户端完成发布、JSON 轮询/订阅、实时消息与 `since=消息 ID`/`since=Unix` 恢复；另以真实 SSE 客户端验证 `since=all`、`since=消息 ID` 与时间戳回放。T13 以 `internal/server/scale_test.go` 在 10,000 条消息、5 个主题下验证概览/主题统计/搜索/游标分页遍历与未读统计，列表接口本机平均 0.4–10ms；`internal/retention/concurrency_test.go` 并发 20 写入者×25 条发布与 1s 周期清理无失败、无锁错误且订阅者归零；`internal/stream/hub_test.go` 覆盖订阅/关闭/慢消费者断开；`go test -race ./...` 通过。安全审计修复并回归：SVG/HTML 附件不再内联（CSP 沙箱）、管理员令牌形态校验、仅回环代理可信 `X-Forwarded-For`、未知管理 API 统一 JSON 404；另以真实二进制完成重启恢复、DB+attachments+secret.key 备份恢复、配额 413 与清理统计一致性演练，并完成多阶段镜像构建与容器重启持久化冒烟。

**尚未实现 / 需要收口**：

- 无（T13 已收口）。v1 范围外的集群、多用户、应用内 TLS、邮件/推送等仍按规格不提供。

## Task 1: 项目骨架、配置、迁移与嵌入式静态资源

- **Status**: `completed`
- **Priority**: high
- **Depends On**: None
- **Description**:
  - 初始化 Go module、pnpm/React/TypeScript 工程、Makefile、`.gitignore` 和数据目录隔离。
  - 实现环境配置、SQLite WAL/外键/busy timeout、迁移框架与全部 v1 表结构、健康检查和优雅退出。
  - 建立 `internal/static` 嵌入约定；前端未构建时开发模式仍可运行，构建后单二进制可提供 SPA。
- **Acceptance Criteria Addressed**: AC-8, AC-9
- **Test Requirements**:
  - `rule` TR-1.1: 在临时数据目录连续执行两次启动/迁移，表结构版本一致且无重复迁移错误；`PRAGMA journal_mode=WAL`、`foreign_keys=ON` 生效。
  - `rule` TR-1.2: `/healthz` 返回 200 且不含令牌、路径或 SQL；SIGTERM 后 HTTP 服务和 worker 在限定时间内退出。
  - `rule` TR-1.3: `go test ./...`、`go build ./...` 和前端 `pnpm build` 成功；嵌入构建产物的二进制可返回首页。
- **Notes**: 默认监听 `127.0.0.1:8090`，默认数据目录为用户配置目录下 `chuanyan`；测试一律使用 `t.TempDir()`。

## Task 2: 单用户认证、应用令牌与主题授权

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T1
- **Description**:
  - 首次启动引导管理员令牌，数据库仅保存哈希；实现 Web 登录会话、退出和 Cookie 属性。
  - 实现应用令牌 CRUD、一次性展示、撤销、最近使用时间和 `publish|subscribe|manage` 权限。
  - 实现 Bearer、Basic、Apprise token-in-username、同源 Cookie；精确/前缀主题授权和统一 401/403。
  - 生成独立 `secret.key`（0600）用于后续规则敏感头加密。
- **Acceptance Criteria Addressed**: AC-6, AC-8
- **Test Requirements**:
  - `rule` TR-2.1: 管理员、只读、只写、限定主题和撤销令牌的认证矩阵全部符合预期；无凭据访问管理 API 返回 401，越权返回 403。
  - `rule` TR-2.2: 数据库中不存在完整原始令牌；服务重启后原令牌仍可用，撤销后立即失效。
  - `rule` TR-2.3: 非安全方法的跨 Origin/非同源 Cookie 请求被拒绝；会话 Cookie 为 HttpOnly、SameSite=Strict，生产 HTTPS 配置下带 Secure。
  - `rule` TR-2.4: 除首次引导和新建令牌响应外，任何 API/日志均不返回完整令牌。

## Task 3: 领域模型、主题与 ntfy 发布兼容

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T2
- **Description**:
  - 实现消息 DTO、字段校验、优先级/标签/布尔值解析、action 简单格式与 JSON 解析。
  - 实现主题自动创建、消息事件+当前投影事务、sequence 更新、`cache=no` 和发布响应。
  - 注册 `/<topic>`、`POST /` JSON、GET publish/send/trigger 和 sequence 更新路由。
  - 对不支持的已知参数返回明确错误，补齐 ntfy `{code,error}` 错误形状。
- **Acceptance Criteria Addressed**: AC-2, AC-7
- **Test Requirements**:
  - `rule` TR-3.1: 所有必须支持的 header/query/JSON/别名/优先级用例通过表驱动测试，响应字段与持久化值一致。
  - `rule` TR-3.2: 无效主题、标题超长、优先级非法、标签超长、超过 3 个动作和非法 URL 返回 4xx；不支持参数不得静默成功。
  - `rule` TR-3.3: 同一 sequence ID 的更新产生新事件并更新当前投影；`cache=no` 不写消息表但返回可实时使用的消息。
  - `rule` TR-3.4: 发布成功响应后即可通过管理查询读到消息；事务失败不会留下半个当前投影。

## Task 4: 本地/远程附件与动作持久化

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T3
- **Description**:
  - 接收原始字节上传和 `filename`，限制大小/MIME，计算 SHA-256，原子落盘并记录附件元数据。
  - 生成认证下载 URL，支持 Range/流式下载、图片 MIME 和文件原名；远程 Attach 仅保存 URL。
  - 持久化并返回 `view/http/copy` 动作；提供用户确认后的受控 HTTP action 执行端点（或明确由前端直接发起并提示风险）。
- **Acceptance Criteria Addressed**: AC-1, AC-2, AC-4
- **Test Requirements**:
  - `rule` TR-4.1: 原始字节附件上传后可通过授权 URL 下载，响应字节和 SHA-256 与上传一致；越权令牌不能下载。
  - `rule` TR-4.2: 超限请求返回 413 且不残留临时文件；数据库失败时不残留已提交文件。
  - `rule` TR-4.3: `X-Attach`、`X-Filename`、`X-Actions` 和 JSON actions 均可 round-trip；`broadcast` 返回明确不支持错误。
  - `rule` TR-4.4: 下载支持 Range 和正确的 Content-Type/Content-Disposition，不执行 HTML 附件中的脚本。
- **Notes**: 受控 HTTP action 执行端点未在 T4 落地；v1 计划由 T8.5 提供“按消息与动作索引执行”的管理端点，T10 接入用户确认交互。

## Task 5: 实时枢纽与 ntfy 订阅协议

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T3
- **Description**:
  - 实现单进程 Hub、主题匹配、有界订阅通道、慢消费者断开和连接清理。
  - 实现 JSON Lines、SSE、raw、WebSocket、多主题、open/keepalive 和 ping/pong。
  - 实现 `poll`、`since` 各标记、稳定排序、回放与实时衔接、Last-Event-ID；输出 ntfy 消息/控制事件形状。
  - 增加管理端 `/api/v1/events`，只发送数据变更通知，不替代完整 ntfy 协议。
- **Acceptance Criteria Addressed**: AC-3, AC-9
- **Test Requirements**:
  - `rule` TR-5.1: 四种订阅格式的首帧、消息帧、心跳/保活、Content-Type 和结束行为符合兼容矩阵；raw 仅输出正文。
  - `rule` TR-5.2: `since=all/latest/none`、时长、Unix、ID 和 `poll=1` 结果正确；多主题不串消息，回放后实时消息不重复。
  - `rule` TR-5.3: 客户端主动断开后订阅者被移除，持续发布不会阻塞其他连接；`go test -race` 无数据竞争。
  - `rule` TR-5.4: 慢消费者被关闭并可通过 since 恢复，单个连接不能占满全局发布路径。

## Task 6: 已读、删除、钉住与保留清理

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T4, T5
- **Description**:
  - 实现单条已读/未读、全部已读、钉住、删除、主题清空及对应控制事件。
  - 实现全局永久/有限保留、主题继承/永久/自定义、钉住保护和策略追溯。
  - 实现启动+定时清理、过期控制事件和附件回收、清理计数日志。
- **Acceptance Criteria Addressed**: AC-5, AC-4, AC-3
- **Test Requirements**:
  - `rule` TR-6.1: `retention=0` 时任意年龄的未钉住消息均保留；钉住消息在有限策略下不删除，取消钉住后按原时间和当前策略到期。
  - `rule` TR-6.2: 主题级 inherit/forever/duration 优先级正确；修改全局或主题策略后已有未钉住消息重新计算 expires。
  - `rule` TR-6.3: 恰好到期、未到期和手动删除三类行为正确；数据库事件、投影、附件记录和实际文件最终一致。
  - `rule` TR-6.4: read/clear/delete 控制事件能通过实时和回放订阅获得，当前消息列表不再显示已删除项。

## Task 7: 管理 API、搜索、分页与统计

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T6
- **Description**:
  - 实现概览统计、主题列表/显示配置、消息游标分页、关键词/优先级/标签/状态筛选和详情。
  - 实现设置、令牌、规则、投递的管理端点；规则执行器在 T8 接入，本任务先建立 CRUD 契约。
  - 统一管理 API 错误、输入校验、限流登录尝试和访问日志关联 ID。
- **Acceptance Criteria Addressed**: AC-4, AC-6, AC-12
- **Test Requirements**:
  - `rule` TR-7.1: 多条件筛选可组合，游标分页稳定且不重复/遗漏；详情返回完整 actions、attachment、来源应用和保留信息。
  - `rule` TR-7.2: 全部已读、单条状态和未读统计在事务提交后一致；重启后仍保持。
  - `rule` TR-7.3: 管理 API 不返回令牌哈希、完整令牌或解密后的 Webhook 头；非法 JSON、超大请求体和未知字段得到 400。
  - `rule` TR-7.4: 关键词搜索覆盖标题和正文；查询计划使用合理索引，不通过全表扫描完成主题+时间列表。
- **Notes**: 设置端点当前只允许修改全局保留秒数；正文/附件上限和清理间隔来自环境变量，管理端只读展示。清理统计与设置边界的剩余工作见 T8.5/T11。

## Task 8: 跨应用规则、异步投递与重试

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T7
- **Description**:
  - 实现规则匹配、CRUD 启停、测试匹配和目标测试；敏感请求头加密存储与掩码更新。
  - 实现有界 worker、超时、状态机、指数退避、dead、人工重试和重启恢复。
  - 实现 Webhook JSON、主题转发、来源应用元数据、幂等键、深度与已执行规则路径、环路保护。
  - 对 `cache=no` 仅执行即时投递，不提供历史重试。
- **Acceptance Criteria Addressed**: AC-7, AC-12
- **Test Requirements**:
  - `rule` TR-8.1: 来源主题模式、最低优先级和标签 AND 条件匹配准确；发布响应不等待慢速 Webhook，其他规则独立执行。
  - `rule` TR-8.2: 成功、非 2xx、超时、重试、达到上限 dead、人工重试和重启恢复均有状态与错误摘要；错误摘要限制长度且不含敏感头。
  - `rule` TR-8.3: 相互成环规则在深度 8 或重复规则路径处停止；转发保留消息内容、元数据和附件引用。
  - `rule` TR-8.4: 同一 `(rule_id,message_id)` 不重复创建投递；Webhook 密钥在数据库中为密文，API 仅返回掩码。
- **Notes**: 迁移 `0002_bridge_path.sql` 增加 `bridge_path_json`；`internal/bridge` 实现匹配、worker、Webhook、主题转发与退避；请求头使用 `secret.key` 派生 AES-256-GCM 加密，API 返回 `headers_configured` 与 `******` 掩码。

## Task 8.5: 后端收口（受控动作、清理统计与附件配额）

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T8
- **Description**:
  - 增加受控 HTTP action 执行端点：按 `message_id + action_index` 读取已持久化动作，校验为 `http` 类型后由服务端执行，返回状态码与截断后的响应摘要；只允许执行消息中已存在的动作，不接受任意 URL，避免管理端变成开放代理。
  - 增加清理统计：记录最近一次清理时间与投影/控制事件/附件计数，提供 `GET /api/v1/maintenance` 返回最近结果与当前附件占用。
  - 增加附件总磁盘占用上限配置（如 `CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES`，0 表示不限），上传前检查、删除/清理后释放；管理端设置视图返回该值。
  - 明确设置边界：全局保留可写，正文/附件/清理间隔等环境配置只读展示来源。
- **Acceptance Criteria Addressed**: AC-4, AC-5, AC-12
- **Test Requirements**:
  - `rule` TR-8.5.1: 非 `http` 动作、非法消息/索引返回 4xx；执行超时与非 2xx 返回可诊断摘要且不泄露请求头。
  - `rule` TR-8.5.2: 清理后维护统计递增且重启保持；无到期数据时计数为 0。
  - `rule` TR-8.5.3: 超过总配额的上传返回 413 且不残留文件；删除或清理后配额可再次使用。
- **Notes**: `POST /api/v1/actions/execute` 仅接受消息中已持久化的 `http` 动作（索引寻址、超时、不跟随重定向、4KB 读取/512 字预览）；`GET /api/v1/maintenance` 返回 `cleanup_last_run` 与附件占用；总配额由 `CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES` 控制（0 不限，超限错误码 41303），上传前预检并保留流式回滚；设置响应新增 `retention_editable` 与 `environment_controlled`。

## Task 9: 前端基础、登录与应用外壳

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T7
- **Description**:
  - 建立 React Router、API client、类型、错误/加载/空状态、主题变量和外观设置：跟随系统（默认）、浅色、深色三种模式与强调色；手动选择持久化到 localStorage，跟随系统模式监听 `prefers-color-scheme` 实时切换并在首屏前应用，避免闪烁。
  - 实现管理员登录/退出、路由守卫、响应式侧边栏/移动底部导航、顶部连接状态和未读概览。
  - 形成“个人信号台”视觉方向：纸张/墨色背景、清晰信号色、等宽时间/ID、纯色层级与克制动效。
- **Acceptance Criteria Addressed**: AC-10, AC-11
- **Test Requirements**:
  - `rubric` TR-9.1: 视觉方向与基础组件质量；scale 1-5；anchors 1 = 通用模板且状态缺失，3 = 整洁但缺乏统一语言，5 = 排版/色彩/图标/间距/动效一致且有辨识度；threshold >= 4；证据为桌面/移动截图和代码检查。
  - `rule` TR-9.2: 未登录访问受保护页面跳转登录，登录后恢复原路径；401 统一清理会话，网络错误可重试。
  - `rule` TR-9.3: 390px 移动视口无横向溢出，键盘可导航，尊重 `prefers-reduced-motion`。
  - `rule` TR-9.4: 首次访问默认“跟随系统”；切换浅色/深色后刷新保持；系统外观变化时“跟随系统”模式即时切换；页面加载时无主题闪烁。
- **Notes**: 路由为 `ThemeProvider > BrowserRouter > AuthProvider`，`/login` 独立、其余经 `RequireAuth + AppShell`；`web/src/api/client.ts` 统一解析 `{data,error}` 并在 401 时派发 `chuanyan:unauthorized`，`AuthProvider` 据此清会话回登录页。主题用 `html[data-theme]` + `html[data-accent]`，存储键 `chuanyan.theme.mode`/`chuanyan.theme.accent`，`index.html` 内联脚本在首帧前应用。`WorkspaceProvider` 以 30s 轮询 overview、15s 轮询 `/healthz` 提供连接状态与未读数。`InboxPage` 目前只有概览卡与空状态，真实消息列表、SSE 与动作执行留到 T10；主题/规则/投递/令牌仍是 `PlaceholderPage` 骨架，完整界面在 T11。验证证据：无头 Chromium 在 1440/1024/390 视口断言 `scrollWidth === clientWidth`、深色刷新保持、首次访问未预写 localStorage，并人工审阅桌面/移动/深色截图。

## Task 10: 消息收件箱、详情与实时交互

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T9, T8, T8.5
- **Description**:
  - 实现主题侧栏、消息列表、筛选/搜索/分页/无限加载、未读与优先级视觉、批量已读。
  - 实现详情抽屉/分栏、Markdown 安全渲染、标签、来源、时间、过期、附件预览/下载、复制，以及 `view/copy/http` 动作（HTTP 动作经 T8.5 受控端点执行并需用户确认）。
  - 接入管理 SSE，处理新消息、更新、删除、断线重连和多标签页同步；实现钉住/删除/清空确认。
  - 提供手动发送测试消息对话框。
- **Acceptance Criteria Addressed**: AC-4, AC-11
- **Test Requirements**:
  - `rule` TR-10.1: 浏览器完成筛选、搜索、详情、已读/未读、钉住、删除、全部已读、清空和测试发送，刷新后状态一致。
  - `rule` TR-10.2: 新消息无需刷新即可出现并更新未读数；删除/更新事件不会留下幽灵卡片；断线显示明确状态并在恢复后补拉。
  - `rule` TR-10.3: Markdown 原始 HTML 默认不执行，链接使用安全属性；附件需授权且图片/文件状态正确。
  - `rubric` TR-10.4: 信息密度与响应式可用性；scale 1-5；anchors 1 = 错位/关键操作不可见，3 = 可用但滚动和间距粗糙，5 = 桌面三栏/移动单栏自然切换、操作反馈明确、长正文和空状态均精致；threshold >= 4；证据为 1440/1024/390 视口走查。
  - `rule` TR-10.5: `view` 在新窗口安全打开，`copy` 写入剪贴板并提示，`http` 仅在确认后经受控端点执行并展示状态码/错误摘要；取消确认不得发起请求。
- **Notes**: 筛选状态写入 URL（`topic/q/status/priority/tag/pinned/id`），刷新与前进后退保持一致；`web/src/hooks/useInbox.ts` 负责分页与变更补丁，`useEventStream.ts` 提供 SSE 状态与 BroadcastChannel 同步。SSE 只承载变更通知，收到后重新拉取权威数据，因此删除/更新不会留下幽灵卡片；已加载多页时改为“N 条新信号”提示，避免打断阅读。详情打开即标记已读（手动改回未读后不再覆盖），404 自动关闭面板。Markdown 使用 `react-markdown + remark-gfm` 并开启 `skipHtml`，链接仅放行 http(s)/mailto 且强制 `noopener noreferrer`，附件地址统一改写为同源 `/file/` 路径。测试发送复用 `POST /` 的 ntfy JSON 发布端点，确保与真实客户端同路径。验证证据：无头 Chromium 36 项断言（含 HTTP 动作取消不发请求、执行后显示 200、SSE 外部发布自动出现、删除后行消失、390/1024 无横向溢出）与桌面/移动/深色截图。

## Task 11: 主题、令牌、规则、投递、设置与接入页面

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T10, T8, T8.5
- **Description**:
  - 主题显示名/说明/保留策略编辑；全局保留可写，正文/附件上限与清理间隔只读展示并标注环境变量来源。
  - 应用令牌创建、权限/主题范围、一次性秘密、撤销和最近使用；提供真实可复制的 Apprise、curl、JSON、SSE 示例。
  - 规则编辑器、条件与目标配置、敏感头掩码、启停/测试；投递列表、状态筛选、错误详情和人工重试。
  - 展示 T8.5 的清理统计、附件总占用、健康状态与脱敏运行信息。
- **Acceptance Criteria Addressed**: AC-10, AC-11, AC-12
- **Test Requirements**:
  - `rule` TR-11.1: 新建令牌后页面生成的 Apprise/curl 配置可直接用于向选定主题发送；复制按钮成功，关闭一次性秘密后无法再次查看。
  - `rule` TR-11.2: 主题策略、全局设置、规则启停/编辑/删除和投递重试均与 API 状态一致；掩码头在编辑时不会被空值意外覆盖。
  - `rubric` TR-11.3: 接入引导清晰度；scale 1-5；anchors 1 = 需读文档才能拼配置，3 = 有示例但权限/主题不直观，5 = 从应用命名到令牌权限和可复制示例形成连贯流程并说明撤销；threshold >= 4；证据为实际浏览器操作。
  - `rubric` TR-11.4: 错误可诊断性；scale 1-5；anchors 1 = 只显示失败，3 = 有状态和时间，5 = 可关联规则、消息、HTTP 状态、尝试次数、脱敏错误并直接重试；threshold >= 4；证据为故障注入后的投递详情。
  - `rule` TR-11.5: 设置页不得把只读环境配置伪装成可写；清理统计与附件总占用在上传/清理后刷新，并与健康检查一起展示。
- **Notes**: 新增 `web/src/api/admin.ts` 与主题/令牌/规则/投递/设置/维护类型；`TopicsPage` 行内编辑显示名、说明与 inherit/forever/duration 保留策略；`TokensPage` 创建时一次性返回秘密，示例按当前站点地址与所选主题生成 Apprise/curl/JSON/SSE，关闭后秘密从状态清除；`RulesPage` 对已加密请求头只回显 `******`，未修改时提交 `headers:null` 保留密文，显式清空才提交 `{}`，改动请求头则要求重新填写值；`DeliveriesPage` 按状态与规则筛选，详情关联规则/消息/HTTP 状态/尝试次数/脱敏错误并提供重试；`SettingsPage` 仅全局保留可写，环境项以只读卡片展示变量名，维护面板展示最近清理、附件占用与健康状态，并通过管理 SSE、窗口聚焦和手动刷新保持最新。验证证据：无头 Chromium 52 项断言（含复制示例后执行 curl 成功发布并以令牌名记录来源、掩码头保存后仍为密文、附件上传后设置页占用从 0 自动刷新为 1）与 1440/1024/390 截图。

## Task 12: 真实 Apprise 与 ntfy 客户端兼容认证

- **Status**: `completed`
- **Priority**: high
- **Depends On**: T11
- **Description**:
  - 在仓库外的临时 Python venv 安装/运行固定版本 Apprise，不修改其源码，对运行中的传言实例发送文本、Markdown、优先级、标签、点击/图标和附件。
  - 使用官方 ntfy Go 客户端或真实 HTTP/SSE 客户端做互操作验证；记录可重复执行的测试脚本于仓库内（不含真实秘密）。
  - 修复发现的请求方法、URL、认证、字段和响应差异。
- **Acceptance Criteria Addressed**: AC-1, AC-2, AC-3
- **Test Requirements**:
  - `rule` TR-12.1: 固定版本的官方 Apprise 以 `ntfy://`/`ntfys://` 指向测试实例，文本和附件均成功；消息字段与附件 SHA-256 断言通过。
  - `rule` TR-12.2: 至少一个真实 ntfy 客户端完成发布、JSON/SSE 订阅和 since 恢复；所有差异均有回归测试。
  - `rule` TR-12.3: 测试脚本默认只使用临时端口、临时数据目录和测试令牌，不读取或打印用户真实配置。
- **Notes**: 真实互操作由 `interop/` 独立 Go module（官方 `heckel.io/ntfy/v2` v2.14.0 客户端）、`interop/apprise_send.py`（Apprise 1.9.6）、`interop/verify.py`（标准库 HTTP/SSE 断言）与 `interop/tlsproxy`（临时 TLS 终止）组成，入口为 `./interop/run.sh` 或 `make interop`；Apprise 安装在 `$WORK_DIR/venv`（可用 `APPRISE_VENV` 复用以避免重复下载），不触碰 `/opt/homebrew`。脚本只使用临时端口、临时数据目录与本次生成的 `t12-*` 测试令牌，并默认 `NO_PROXY=127.0.0.1,localhost`，不读取或打印用户真实配置。发现并修复的差异：Apprise 以 JSON 发布时仍通过 `X-Title`、`X-Priority`、`X-Tags`、`X-Click`、`X-Icon`、`X-Markdown`/query 传递字段，原 JSON 路径只读正文导致优先级/标签/点击/图标/Markdown 丢失；现在 JSON 字段优先、缺省字段继承 header/query，并在 JSON 路径同样拒绝 `X-Delay` 等已知不支持参数，回归测试为 `TestJSONPublishMergesHeaderFields` 与 `TestJSONPublishKeepsRemoteAttachment`。`ntfys://` 用自签 CA + 临时 TLS 代理验证，Apprise 通过 `REQUESTS_CA_BUNDLE` 正常校验证书。验证证据：Apprise 文本/Markdown/本地附件/远程附件/TLS 共 5 条消息的字段与附件 SHA-256 断言通过；官方 Go 客户端发布 3 条并完成 JSON 轮询、JSON 订阅历史与实时消息、`since=消息 ID` 与 `since=Unix` 恢复；真实 SSE 客户端验证 `since=all`、`since=消息 ID` 与时间戳回放。

## Task 13: 性能、安全、打包与最终运维验收

- **Status**: `completed`
- **Priority**: medium
- **Depends On**: T12
- **Description**:
  - 构造 10,000+ 消息和多订阅者数据，检查索引、分页、并发发布/清理、race 和连接泄漏。
  - 审查认证授权、XSS、CSRF、附件内容、SSRF 配置边界、敏感日志、请求体大小和错误信息。
  - 增加 Dockerfile/Compose 与数据卷说明所需配置，完成单二进制和容器构建（环境允许时）。
  - 验证重启恢复、备份所需文件（DB + attachments + secret.key）、T8.5 清理统计与附件总配额，以及版本信息。
- **Acceptance Criteria Addressed**: AC-8, AC-9, AC-12
- **Test Requirements**:
  - `rule` TR-13.1: 10,000 条消息下主题列表/搜索/分页/未读统计结果正确，常规列表 API 本机平均 <200ms；并发发布与清理无死锁、丢消息或持续锁错误。
  - `rule` TR-13.2: `go test -race ./...` 通过；重复连接/断开后订阅者数量回到基线，内存无持续线性增长。
  - `rule` TR-13.3: 安全检查确认无公开注册、默认弱令牌、存储型 XSS、越权附件和敏感日志；所有发现的问题有修复与回归测试。
  - `rule` TR-13.4: 单二进制在无 Node/外部数据库环境启动；写入后优雅重启数据完整；容器构建成功或记录明确环境阻塞。
  - `rubric` TR-13.5: 运维体验；scale 1-5；anchors 1 = 故障无法定位，3 = 有基础日志但缺少关联，5 = 健康、结构化日志、投递错误、清理计数和备份边界清晰；threshold >= 4；证据为重启/故障注入演练。
  - `rule` TR-13.6: 附件总配额、最近清理统计与备份文件在重启后一致；超配额上传被拒绝且不会破坏现有附件。

---

## 规划更新记录

- 2026-12-11：T8 完成后复核实际实现，补充“当前实现快照”；新增 T8.5 收口受控 HTTP action、清理统计与附件总配额；T10/T11 增加对 T8.5 的依赖与验收项；修正包名、迁移字段与设置边界描述。
- 2026-12-11：T8.5 完成并通过测试，更新快照状态；下一步进入 T9 前端基础、登录与应用外壳。
- 2026-12-11：T9 完成（路由、API client、登录守卫、应用外壳、三态外观与四套强调色、设置页与模块骨架），快照改为 T1–T9；下一步进入 T10 收件箱、详情与实时交互。
- 2026-12-11：T10 完成（主题导航、URL 化筛选与无限加载、详情 Markdown/附件/动作、SSE 实时刷新与多标签页同步、测试发送），快照改为 T1–T10；下一步进入 T11 主题/令牌/规则/投递/设置页面。
- 2026-12-11：T11 完成（主题配置、令牌一次性秘密与可复制接入示例、规则掩码头编辑与测试、投递错误诊断与重试、设置只读环境项与维护统计），快照改为 T1–T11；下一步进入 T12 真实 Apprise 与 ntfy 客户端兼容验证。
- 2026-12-11：T12 完成（临时 venv 固定 Apprise 1.9.6、官方 ntfy Go 客户端与真实 SSE 客户端互操作；修复 JSON 发布丢失 `X-*` 字段的差异并补回归测试），快照改为 T1–T12；下一步进入 T13 性能、安全、打包与最终运维验收。
- 2026-12-11：T13 完成（10k 规模基准与并发发布/清理/Hub 生命周期测试、`go test -race ./...`、安全修复与回归、单二进制 `--version` 与管理端版本字段、Dockerfile/Compose/README、真实二进制重启与备份恢复、配额与清理统计演练、容器构建与重启持久化冒烟），快照改为 T1–T13，v1 计划全部收口。
