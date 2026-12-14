# 传言 Chuanyan

单用户个人通知与消息桥梁：提供 `chuanyan://` / `chuanyans://` 投递入口（兼容 Python Apprise 的 `ntfy://` / `ntfys://` 请求形状），内置 Web 管理界面、保留清理与 Webhook/Apprise/主题转发。收件箱支持归档、批量操作、导出与全文检索（含文本附件内容）；单个 Go 二进制内嵌前端与 SQLite，无外部数据库依赖。

## 投递协议

投递契约以 `chuanyan://` 客户端（`apprise-go` 的 `internal/notify/chuanyan.go`）为准，完整字段矩阵、认证方式、响应与限制见 [docs/protocol.md](docs/protocol.md)。

```bash
# Bearer：推荐写法
apprise -t "构建完成" -b "全部通过" "chuanyan://你的主机:8090/app-demo?token=tk_你的应用令牌"
# ntfys：经 TLS 反向代理时使用
apprise -t "告警" -b "磁盘 92%" "chuanyans://notify.example.com/app-demo?token=tk_你的应用令牌"
```

服务端只读取 `Authorization` 头；URL 里的 `?token=` 由 Apprise 客户端转换为 Bearer 头，不是服务端的查询参数认证。

- JSON 字段与同名请求头等价（请求头优先）；支持一次 POST 多行 JSON，逐条落库并返回 `ids`。
- 不支持 `delay` / `email`：会返回 `400`，客户端在构造目标时也会直接报错，不会静默忽略。

## 本地构建与运行

```bash
make build                       # 安装前端依赖、构建 SPA 并编译 bin/chuanyan
CHUANYAN_DATA_DIR=/path/to/data \
CHUANYAN_ADMIN_TOKEN=tk_你的管理员令牌 \
./bin/chuanyan
```

未设置 `CHUANYAN_ADMIN_TOKEN` 时，首次启动会生成一次性管理员令牌并写入结构化日志；数据库只保存令牌哈希。管理员令牌仅用于首次引导与 Web 登录，日常集成请创建具备最小权限的应用令牌。

`./bin/chuanyan --version` 输出构建版本；运行中的版本也可在 `GET /api/v1/overview` 的 `version`/`commit` 字段查看。

### 环境变量

| 变量 | 默认值 | 说明 |
|---|---|---|
| `CHUANYAN_ADDR` | `127.0.0.1:8090` | 监听地址；默认仅回环 |
| `CHUANYAN_DATA_DIR` | 用户配置目录下 `chuanyan` | 数据目录 |
| `CHUANYAN_ADMIN_TOKEN` | 空 | 首次启动引导令牌，须以 `tk_` 开头且至少 16 个字符；已初始化后忽略 |
| `CHUANYAN_BASE_URL` | 空 | 反向代理外部地址，用于 Cookie `Secure` 判断 |
| `CHUANYAN_MAX_MESSAGE_BYTES` | `262144` | 单条消息正文上限（256 KiB） |
| `CHUANYAN_MAX_ATTACHMENT_BYTES` | `15728640` | 单个附件上限 |
| `CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES` | `1073741824` | 附件总占用上限（1 GiB），`0` 表示不限制 |
| `CHUANYAN_RETENTION_SECONDS` | `0` | 全局保留秒数，`0` 表示永久；管理端可改 |
| `CHUANYAN_CLEANUP_INTERVAL` | `15m` | 清理周期，启动时总会先清理一次 |
| `CHUANYAN_HTTP_TIMEOUT` | `10s` | Webhook/动作请求超时 |
| `CHUANYAN_SHUTDOWN_TIMEOUT` | `10s` | 优雅退出等待时间 |
| `CHUANYAN_INGRESS_RATE` | `2` | 投递入口每秒恢复的请求数（按令牌或来源 IP） |
| `CHUANYAN_INGRESS_BURST` | `40` | 投递入口允许的瞬时突发请求数 |

## 数据目录、备份与恢复

数据目录固定包含三部分，备份必须同时覆盖：

```text
$CHUANYAN_DATA_DIR/
├── chuanyan.db        # SQLite（WAL 模式）数据库
├── chuanyan.db-wal    # 运行中可能存在，备份时需一并处理
├── chuanyan.db-shm
├── secret.key         # 规则敏感请求头与签名密钥的加密密钥，丢失将无法解密
└── attachments/       # 本地附件原始文件
```

- 恢复：先停止服务，再执行 `./bin/chuanyan restore < backup.zip`（目标已有数据库时需加 `--force`，会覆盖现有库、密钥与附件目录）。恢复会校验 `manifest.json` 的 SHA-256，并拒绝任何越出数据目录的路径。
- 在线一致性备份（推荐）：`./bin/chuanyan backup > backup.zip`。stdout 只输出 zip 数据，进度与错误走 stderr；容器内用 `docker exec chuanyan /app/chuanyan backup > backup.zip`。导出内容包含 `chuanyan.db`（`VACUUM INTO` 事务一致快照）、`secret.key`、`attachments/` 与 `manifest.json`（文件清单与 SHA-256）；`.upload-*` 临时文件不打包，与清理器并发时单个附件消失会跳过；数据库不存在时报错且不创建空库。
- 停机一致性备份：停止进程后复制整个数据目录。
- 手工在线备份：先执行 `sqlite3 chuanyan.db ".backup 'backup.db'"`，再复制 `secret.key` 与 `attachments/`；恢复时替换数据库并删除旧的 `-wal`/`-shm`。
- 丢失 `secret.key` 会导致已保存的 Webhook 敏感头与 HMAC 签名密钥无法解密；丢失 `attachments/` 会导致附件记录存在但下载 404。
- 清理周期会回收附件目录中已无数据库记录的孤儿文件（含超过 1 小时的 `.upload-*` 临时文件），并广播变更让在线页面刷新。
- 重启恢复：SQLite 与附件先落盘再广播，正常停机或异常重启后均以数据库为准；待投递任务会从 `deliveries` 恢复。
- 同一 `sequence_id` 的重发不会复活已删除消息；删除接口幂等，重复删除返回成功。

## 从 ntfy 迁移历史

传言不支持订阅式回放，历史迁移走离线导入：直接读 ntfy 的缓存库，把消息、序列关系与附件整体写入传言，保留原始时间戳。导入在装载应用之前执行，不启动 HTTP 服务。

```bash
# 1. 取一份在线一致性快照（服务可不停）
sqlite3 /var/cache/ntfy/cache.db ".backup '/tmp/ntfy-cache.db'"

# 2. 先试运行，确认主题与计数
./bin/chuanyan import ntfy \
  --cache /tmp/ntfy-cache.db \
  --attachments /var/cache/ntfy/attachments \
  --base-url https://notify.example.com \
  --dry-run

# 3. 正式导入（建议先停掉 chuanyan 进程，或先 backup 兜底）
./bin/chuanyan import ntfy \
  --cache /tmp/ntfy-cache.db \
  --attachments /var/cache/ntfy/attachments \
  --base-url https://notify.example.com
```

| 参数 | 说明 |
|---|---|
| `--cache` | 必填，ntfy `cache.db` 的副本路径；以只读方式打开，不修改源库 |
| `--attachments` | ntfy 的 `attachment-cache-dir`；省略表示源端没有本地附件 |
| `--data-dir` | 传言数据目录，默认取 `CHUANYAN_DATA_DIR` |
| `--base-url` | 附件下载地址前缀，默认取 `CHUANYAN_BASE_URL`；都为空时写入相对地址 `/file/<key>` |
| `--topics` | 只导入指定主题，逗号分隔；省略为全量 |
| `--mark-read` | 把导入的消息标记为已读（默认保持未读） |
| `--dry-run` | 只统计，不写目标库、不落盘附件 |

迁移约定：

- 保留 `mid` 作为消息 ID（ntfy 的 12 位字母数字满足传言约束），`sequence_id`、原始时间、优先级、标签、`click`/`icon`、`content_type` 与动作一并还原，同一序列仍保持“后写覆盖前写”。
- **不写入到期时间**：历史消息的 `expires_at` 一律为空，是否过期由所在主题的保留策略决定。若全局 `CHUANYAN_RETENTION_SECONDS` 非 0，请先把需要长期保留的主题设为 `forever`。
- **丢弃控制事件**：`message_clear` / `message_delete` 不导入，避免清掉刚迁入的历史；未发布（`published=0`）的定时消息与不合法记录会跳过并计数。
- 附件按 `<消息 ID>.<扩展名>` 落盘并计算 SHA-256，文本附件正文进入全文索引；源端已标记删除、文件缺失或使用 S3 后端的附件只导入消息本身。
- `broadcast` 动作传言不支持，会被丢弃并计数；其余动作逐条校验，参数不合法同样丢弃。
- ntfy 的 `sender`/`user` 没有对应概念，不导入；匿名 ntfy 没有已读状态，导入后统一为未读，可用 `--mark-read` 改变。
- 导入按消息 ID 幂等：重复执行只会增加“重复跳过”计数，不会重复写消息或附件，中断后可直接重跑。

## 出站 Webhook 签名（接收端约定）

规则配置签名密钥后，每次 Webhook 请求都会附带以下两个请求头，用于接收端验证来源与完整性：

| 请求头 | 值 |
|---|---|
| `X-Chuanyan-Timestamp` | 投递时刻的 Unix 秒（十进制整数） |
| `X-Chuanyan-Signature` | `sha256=<64 位小写十六进制摘要>` |

签名算法：`HMAC-SHA256(key, timestamp + "." + body)`，其中 `key` 是规则配置的 UTF-8 签名密钥原文，`body` 是**实际发送的 JSON 原始字节**；GET/DELETE 请求不发送 body，签名载荷为空串。自定义请求头不能覆盖这两个保留头。

接收端验签步骤：

1. 读取两个请求头，缺失或格式不符（`sha256=` 前缀、64 位十六进制、整数时间戳）直接拒绝。
2. 校验时间戳与本机时间偏差，推荐上限 5 分钟（对应 `DefaultClockSkew`），超出即拒绝，防止重放。
3. 用同一密钥对收到的原始 body 重算 HMAC，必须用恒定时间比较（如 Go `hmac.Equal`）；不一致即拒绝。
4. 密钥不在 API 响应中回显，只返回 `signing_configured` 标志。密钥更新对新投递立即生效；接收端如需平滑轮换，应在过渡期同时接受新旧两个密钥。

Go 接收端可直接使用 `github.com/Felix2yu/chuanyan/internal/bridge.VerifyWebhookSignature(secret, signature, timestamp, body, time.Now(), 0)`；其他语言的等价实现只需按上述规范串计算。未配置签名密钥的规则不发送这两个请求头；密钥解密失败时投递失败关闭，不会发送未签名请求。

## 规则动作

规则在消息提交后异步执行，动作有三种：

- **主题转发**：把消息复制到另一个主题，带桥接深度与路径环路保护。
- **Webhook**：`GET/POST/PUT/PATCH/DELETE`，可自定义请求头并做 HMAC 签名（见下节）。
- **Apprise**：向 Apprise API 发送 `POST` JSON `{"title","body","type"}`，`type` 按优先级映射为 `info` / `warning` / `failure`，可复用自定义请求头做目标端认证（不支持签名密钥）。

规则列表支持复制（不含加密请求头与签名密钥）、导出为 JSON 与从 JSON 导入。收件箱可按当前筛选导出 CSV/JSON，CSV 会为 `= + - @` 开头的单元格加前缀单引号防公式注入。

## 中枢面（应用间通信）

除 Apprise 投递入口外，应用之间可以用 `/api/v1/hub` 传递事件与状态：`kind=state` 的同一 `key` 后写覆盖前写（最新值常驻），读取接口按 `seq` 游标补拉，SSE 订阅默认只听实时、带 `since`/`Last-Event-ID` 才回放。管理员可用 `/api/v1/hub/stats` 查看每主题订阅数与消费滞后、`/api/v1/hub/apps` 查看由令牌推导的应用注册表。认证沿用应用令牌的 `publish`/`subscribe` 与主题模式。完整契约见 [docs/protocol.md](docs/protocol.md) 第 10 节；Go 客户端在 `apprise-go` 的 `hub` 包，Swift 参考实现见 [docs/clients/swift.md](docs/clients/swift.md)。`make hub-e2e` 会启动临时实例并跑通 fork 的中枢集成测试。

## MCP 接入（AI 客户端）

内置 MCP 服务端，让 AI 客户端直接收发传言的信号，而不是再写一层 HTTP 客户端：

- **Streamable HTTP**：`POST /mcp`，应用令牌鉴权，不分配会话，可在反向代理后复用。
- **stdio 桥接**：`chuanyan mcp --url http://127.0.0.1:8090` 把 stdin/stdout 上的 JSON-RPC 转发到运行中的服务，适合只支持 stdio 的客户端。
- **能力**：发布消息、读取主题与收件箱、标记已读、归档、查看统计、创建主题；权限与主题范围完全沿用令牌配置。

```bash
claude mcp add --transport http chuanyan http://127.0.0.1:8090/mcp \
  --header "Authorization: Bearer tk_你的应用令牌"
```

工具参数、协议版本协商、各客户端配置与安全边界见 [docs/mcp.md](docs/mcp.md)。

## 本机应用发现

扫描只读取项目根附近的少量元数据文件（`README.md`、`go.mod`、`package.json`、Compose/配置文件、`.env*` 等），识别 `ntfy`、`apprise`、`webhook`、`notify`/`通知`/`告警` 信号，建议主题为 `app-<目录名>`。限制目录深度、单文件 256 KiB、每项目 60 个候选文件，最多返回 120 个应用；跳过隐藏目录、依赖目录与 `chuanyan` 自身。

- CLI：`./bin/chuanyan scan [root]` 向 stdout 输出 JSON（`root` 与 `apps`），位置参数优先于 `CHUANYAN_APPS_ROOT`。该子命令在配置装载前返回，不打开数据库、不读取密钥、不创建数据目录。
- 管理 API：`GET /api/v1/discovery`，需管理员令牌 Bearer 或登录会话，返回 `{data:{root,apps}}`。根目录取自 `CHUANYAN_APPS_ROOT`，支持 `~/` 前缀；未配置时返回 400 `apps_root_not_configured`。
- 注册状态：`registered` 由 `topics` 表中是否存在建议主题决定。向该主题发布首条消息即视为已接入，主题页的“发现应用”会实时反映，无需新增存储表。
- 扫描本身不修改被扫描目录；CLI 完全不读存储，API 仅读主题名。

## 容器与 Compose

```bash
# 首次启动建议显式提供管理员令牌，避免从日志获取
CHUANYAN_ADMIN_TOKEN=tk_你的管理员令牌 docker compose up -d --build

docker compose ps
curl --noproxy '*' http://127.0.0.1:8090/healthz
```

- 镜像为装配式：`Dockerfile` 只把预编译的 `bin/chuanyan` 装进公共基镜 `ghcr.io/felix2yu/base:alpine-3.24`，不含 Node/Go 工具链；基镜按 `PUID`/`PGID`（默认 `1000:1000`）chown 数据目录后降权 exec。
- 数据卷 `chuanyan-data` 挂载到 `/app/data`，包含数据库、附件与 `secret.key`；容器重建不会丢失数据。旧版挂载到 `/data` 的卷需手工迁移内容。
- 容器暴露 `8090`，内置免鉴权 `/healthz` 探活；Compose 默认只发布到 `127.0.0.1:8090`。需要外部访问时请在前面加 TLS 反向代理，并设置 `CHUANYAN_BASE_URL=https://你的域名`。
- 仅构建镜像：先 `make build` 产出 `bin/chuanyan`，再 `docker build -t chuanyan:local .`（`make docker` 等价于这两步）。跳过前置构建会因 `COPY bin/chuanyan` 找不到文件而失败。

## 安全边界

- 无公开注册入口：仅管理员令牌换取 Web 会话；应用令牌按 `publish|subscribe` 与主题模式授权，撤销立即生效。
- 客户端认证只接受 `Authorization: Bearer <token>` 与 Basic（令牌放在密码或用户名位，兼容 Apprise）；服务端不读取查询参数或 `X-Chuanyan-Token`，旧客户端须改用 Authorization 头。Apprise URL 中的 `?token=` 由客户端转成 Bearer 头，与本限制不冲突。
- 会话 Cookie 为 `HttpOnly`、`SameSite=Strict`；管理 API 的非安全方法拒绝跨站写请求。
- 附件下载强制认证并校验主题授权；仅安全光栅图片允许内联预览，SVG/HTML 等强制下载，响应附带 CSP 沙箱。
- 远程 `Attach` 只保存 URL、不主动抓取；Webhook 与测试目标由管理员显式配置并限制为 `http(s)`。若部署在不可信环境，请通过防火墙限制服务可访问的出站地址，避免管理员配置指向内网元数据服务。
- 反向代理部署时请覆盖而非追加 `X-Forwarded-For`，避免客户端伪造来源 IP 绕过登录限流。
- 附件下载地址优先使用 `CHUANYAN_BASE_URL`，未配置才回退请求 `Host`，避免 `Host` 头注入；`Content-Disposition` 同时给出 ASCII 回退与 RFC 5987 转义。
- 管理 API 响应带 `Cache-Control: no-store`；带会话 Cookie 的写请求必须带 `Origin` 或 `Sec-Fetch-Site`，否则按跨站拒绝。
- 投递入口按令牌或来源 IP 限流（默认 2 req/s、突发 40），超限返回 `429`；管理 API 不受该限流影响。
- MCP 端点 `/mcp` 需应用令牌或管理员会话，校验 `Origin` 防 DNS 重绑定；不分配会话、不参与投递限流，工具能力受令牌权限与主题范围约束。
- 管理员令牌可在设置页轮换：旧令牌与全部 Web 会话立即失效，新令牌只显示一次。
- 访问日志只记录方法、路径、状态与耗时，不记录查询参数、正文、令牌或附件内容。

## 运维观测

- `GET /healthz`：仅返回 `{"status":"ok"|"unavailable"}`，不泄露路径、SQL 或版本。
- 结构化日志包含 `request_id`、`duration_ms`；清理任务输出不含正文的计数；投递错误会脱敏 URL 并截断。
- 管理端 `GET /api/v1/maintenance` 返回最近清理统计与附件占用；`GET /api/v1/overview` 同时给出版本与待投递数量。空跑的清理不会覆盖上一次有效统计。
- 消息搜索使用 FTS5 trigram：≥3 个字符走索引子串匹配，1–2 个字符回退 `LIKE`，中文同样适用。

## 验证

```bash
go vet ./...
go test ./...
go test -race ./...
make build
```

端到端验证（Apprise 1.9.6 经 `ntfy://` / `ntfys://` 投递）见 `make interop`。中枢契约见 `make hub-e2e`（起临时实例并跑 `apprise-go` 的 hub 集成测试），CI 的 `hub-e2e` job 会自动执行。协议契约与 `chuanyan://` 的字段矩阵见 [docs/protocol.md](docs/protocol.md)；基于 `apprise-go` golden 请求的契约测试在阶段 1 接入（见 `REVIEW_2026-12-12.md`）。
