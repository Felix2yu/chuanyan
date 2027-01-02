# 传言投递协议契约（`chuanyan://`）

- **状态**：阶段 0 草案，2026-12-12
- **范围**：Apprise → 传言的入站投递。管理 API（`/api/v1`）不在本契约内。
- **基准客户端**：`apprise-go`（`~/Git/apprise`）的 `internal/notify/chuanyan.go`，协议 `chuanyan://` / `chuanyans://`
- **兼容面**：服务端同时接受 Python Apprise `ntfy://` / `ntfys://` 插件发出的请求形状（本契约的子集）
- **原则**：客户端发什么、服务端认什么、不支持怎么处理，三者必须一致。任何一方单独变更都视为破坏契约。

> 本文档描述**当前实现**。标注「待定」的条目尚未定案（见第 9 节），标注「计划」的条目属于阶段 1/2 的修复目标。

---

## 1. 端点

| 方法 | 路径 | 用途 | 实现 |
|---|---|---|---|
| POST | `/` | 无附件投递（JSON 正文） | `internal/ingress/handler.go:53` |
| POST | `/{topic}` | 附件投递（原始字节 + query 元数据） | `internal/ingress/handler.go:54` |
| GET | `/file/{key}` | 附件下载（需 `subscribe` + 主题授权） | `internal/ingress/handler.go:59-63` |
| GET | `/healthz` | 探活，免鉴权 | `internal/server/server.go:340-355` |
| POST | `/mcp` | MCP 端点（管理/集成面），不承载投递 | `internal/mcp/http.go` |

`POST /mcp` 保留给 MCP，不再作为主题投递路由：若确有名为 `mcp` 的主题需要发附件，请改用 JSON 入口 `POST /` 并在正文中指定 `topic`。MCP 的鉴权、工具与协议版本见 [mcp.md](mcp.md)。

`GET /{topic}` 及 `/{topic}/json|sse|ws|raw|publish|send|auth` 等 ntfy 订阅/状态端点**不是本契约的一部分**：除单段 `GET /{topic}`（与 SPA 路由同形，只能回退到页面）外，其余会返回 `501 {"error":"not_supported"}`；`PUT /{topic}` 同样返回 `501`。

---

## 2. 请求形状

### 2.1 无附件

```http
POST / HTTP/1.1
Authorization: Bearer tk_xxx
Content-Type: application/json
X-Priority: high
X-Tags: build,deploy
X-Click: https://example.com/run/1
X-Markdown: yes

{"topic":"app-demo","title":"构建完成","message":"# 结果\n- 通过"}
```

客户端固定发送：`User-Agent: Apprise`、`Accept: */*`、`Content-Type: application/json`。

JSON 正文中客户端恒带 `topic`、`title`、`message` 三个键（空值发空串）；远程附件追加 `attach`，可带 `filename`。

### 2.2 有附件

```http
POST /app-demo?filename=report.txt&title=%E6%8A%A5%E5%91%8A&message=%E8%A7%81%E9%99%84%E4%BB%B6 HTTP/1.1
Authorization: Bearer tk_xxx
X-Priority: default

<raw file bytes>
```

- 路径是**单个主题**；客户端对多主题 URL（`/a/b`）会为每个主题各发一次。`filename` 必填，缺失返回 `400 invalid request: filename is required`；`title`/`message` 可选。
- 客户端**不发 `Content-Type`**；服务端按扩展名优先、再嗅探内容判定 MIME（`internal/attachment/store.go:179-196`）。
- `message` 为空时，服务端把正文写成 `You received a file: <filename>`（`internal/ingress/handler.go:174-176`）。
- 附件按「主题 × 文件」发送，每个主题的第一条携带标题与正文（`internal/notify/chuanyan.go:238-274`）；同一主题的其余文件正文为 `You received a file: ...`。

### 2.3 请求头

| 头 | 客户端何时发 | 服务端处理 | 说明 |
|---|---|---|---|
| `X-Priority` | 优先级 ≠ `default` | 解析为 1–5，接受 `min/low/default/high/max/urgent` 与 `1`–`5` | `internal/ingress/params.go:113-117` |
| `X-Tags` | 有标签 | 逗号分隔，总量限长 | `params.go:118-121` |
| `X-Actions` | 有动作 | JSON 数组或 ntfy 简单格式，最多 3 个 | `params.go:122-125`、`internal/model/parse.go:158-181` |
| `X-Click` | 有 `click` | 保存 URL，必须 http(s) | `params.go:129` |
| `X-Icon` | **不再发送**（chuanyan 客户端已移除 `image`/`avatar_url`） | 为兼容其它客户端仍接受：保存 URL，必须 http(s)；界面不渲染 | `params.go:130` |
| `X-Markdown` | 正文格式为 markdown | 布尔；落库为 `content_type: text/markdown`（管理 API 暴露的是 `content_type`，没有 `markdown` 布尔字段） | `params.go:131`、`params.go:260-265` |
| `X-Delay` | 有 `delay` | **显式拒绝**：返回 `400 invalid request: delay is not supported` | 客户端在构造目标时就会报错，不会发出请求 |
| `X-Email` | 有 `email` | **显式拒绝**：返回 `400 invalid request: email is not supported` | 同上 |

### 2.4 JSON 字段

JSON 字段与同名请求头等价；**二者同时出现时请求头优先**。

| 字段 | 服务端 | 说明 |
|---|---|---|
| `topic` | 读取，必填 | 主题名校验 |
| `title` | 读取，`TrimSpace` | 长度校验 |
| `message` | 读取，原样保存 | 长度校验；不裁剪空白，保留 Markdown 硬换行 |
| `attach` | 读取 | 远程附件，**只保存 URL，不抓取** |
| `filename` | 读取 | 配合 `attach` |
| `priority` | 读取 | 数字 `1`–`5` 或名称 `min/low/default/high/max/urgent` |
| `tags` | 读取 | 字符串数组，总量限长 |
| `click` / `icon` | 读取 | 必须 http(s) |
| `actions` | 读取 | ntfy 动作数组或简单格式字符串，最多 3 个 |
| `markdown` | 读取 | 布尔；落库为 `content_type: text/markdown` |
| `delay` / `email` | **显式拒绝 400** | 服务端不支持；错误文案同请求头 |
| `kind` | 读取 | `event`（默认）/`state`/`command`/`result` |
| `key` | 读取 | `state` 的状态槽位；同一主题+key 后写覆盖前写 |
| `payload` | 读取 | 任意 JSON；与 `message` 互斥，落库为 `content_type: application/json` |
| `correlation_id` | 读取 | 命令/回执关联 ID（≤128 字节） |
| `idempotency_key` | 读取 | 幂等键；同名请求头 `Idempotency-Key` 优先，重放返回原消息 |
| 其它未知字段 | **显式拒绝 400** | 解码开启 `DisallowUnknownFields` |
| 多行 JSON | **逐条发布** | 一行一条消息，可各自带 `topic` |

实现：`internal/ingress/params.go:33-83,96-218`。

### 2.5 校验规则（均为 400）

| 规则 | 错误文案 | 实现 |
|---|---|---|
| `topic` 必须是合法主题名 | `invalid request: topic invalid` | `params.go:267-272` |
| `priority` 必须是 `1`–`5` 或 `min/low/default/high/max/urgent` | `invalid priority parameter` | `params.go:113-117`、`model/parse.go:67-84` |
| `click` / `icon` / `attach` 必须是 http(s) 绝对 URL | `invalid request: xxx URL is invalid` | `params.go:240-253` |
| `filename` 只能配合远程 `attach`；本地上传必须走 `POST /{topic}?filename=` | `invalid request: filename requires an attachment URL` | `params.go:254-256` |
| `X-Actions` / JSON `actions` 最多 3 个、格式合法 | `invalid request: ...` | `model/parse.go:158-181` |
| JSON 中出现未知字段 | `invalid request: unknown field "xxx"` | `params.go:149-170` |
| `X-Delay` / `X-Email` 或 JSON `delay` / `email` | `invalid request: delay/email is not supported` | `params.go:96-108,172-182` |
| JSON 中的 `priority` 非 1–5 且非合法名称 | `invalid request: priority must be 1-5` | `params.go:55-83` |

---

## 3. 认证

服务端只接受两种凭证，令牌必须以 `tk_` 开头且至少 16 字符（`internal/auth/auth.go:340`）：

| 客户端 URL 写法 | 客户端实际发送 | 服务端结果 |
|---|---|---|
| `chuanyan://host/topic?token=tk_xxx` | `Authorization: Bearer tk_xxx` | 通过 |
| `chuanyan://user:tk_xxx@host/topic` | `Basic base64(user:tk_xxx)` | 通过（令牌在密码位） |
| `chuanyan://tk_xxx@host/topic` | `Basic base64(tk_xxx:None)` | 通过（令牌在用户名位，`None` 被忽略） |
| `chuanyan://user:password@host/topic` | Basic，无 `tk_` 前缀 | `401` |
| 无凭证（cloud 模式同样不带） | — | `401` |

- 只接受 `Authorization` 头；同源 Cookie 会话可用于附件下载与测试发送，但**只要带了 `Authorization` 就不回退到 Cookie**（`auth.go:140-151`）。
- 服务端**不读取**查询参数里的 `?token=`；上表中的 `?token=` 是 Apprise URL 的参数，由客户端转换为 Bearer 头。
- 授权在认证之后：需要 `publish` 权限且主题匹配令牌的主题模式（`internal/ingress/handler.go:185-194`）；附件下载需要 `subscribe` 且主题匹配（`handler.go:252-276`）。
- 撤销立即生效，无缓存（`internal/store/token_store.go:58-70`）。

**推荐写法**：`chuanyan://host/topic?token=tk_xxx`（Bearer，语义最清晰）。

---

## 4. 响应

| 场景 | 状态码 | 正文 |
|---|---|---|
| 成功（单条） | `200` | `{"ok":"true","id":"<12 位消息 ID>"}` |
| 成功（多行 JSON 批量） | `200` | `{"ok":"true","ids":["<id>", ...]}` |
| 参数/主题非法 | `400` | `{"error":"<原因>"}` |
| 未认证 / 令牌无效 | `401` | `{"error":"unauthorized"}` |
| 权限或主题不匹配 | `403` | `{"error":"forbidden"}` |
| 正文或附件超限 | `413` | `{"error":"message too large"}` 等 |
| 内部错误 | `500` | `{"error":"internal server error"}` |

实现：`internal/ingress/handler.go:278-297`、`internal/ingress/errors.go:24-30`。

- 客户端把**任意 2xx** 视为成功；非 2xx 时错误里附带不超过 256 字节的响应体片段（`internal/notify/request.go`），因此 `{"error":"..."}` 对用户可见。
- 批量发布先整体校验（字段、主题、权限）再逐条落库；落库阶段内部错误时已写入的条目保留，响应为 `500`。
- 成功响应不是 ntfy 消息对象（没有 `id`/`time`/`event` 等字段）；不要依赖它做订阅语义。

---

## 5. 限制

| 项 | 默认值 | 环境变量 | 实现 |
|---|---|---|---|
| 单条消息正文 | 256 KiB | `CHUANYAN_MAX_MESSAGE_BYTES` | `internal/config/config.go:18`；读取上限为 2 倍（`params.go:150`），落库前再校验 |
| 单个附件 | 15 MiB | `CHUANYAN_MAX_ATTACHMENT_BYTES` | `internal/attachment/store.go:91` |
| 附件总占用 | 1 GiB | `CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES` | `internal/ingress/handler.go:229-257` |
| 请求频率 | 2 req/s，突发 40 | `CHUANYAN_INGRESS_RATE` / `CHUANYAN_INGRESS_BURST` | `internal/server/middleware.go` 的 `withIngressLimit`；按令牌哈希或来源 IP 计，超限 `429` + `Retry-After` |

- 附件落盘为原子写（临时文件 → SHA-256 → Sync → Rename），记录 SHA-256；下载支持 Range。
- 附件下载地址优先使用 `CHUANYAN_BASE_URL`，未配置才回退请求 `Host`（防 Host 头注入）。
- 文本类附件（`text/*`、JSON、XML，≤64 KiB）的正文会进入全文索引，管理端搜索可命中附件内容。
- 仅光栅图片（png/jpeg/gif/webp/avif/bmp/ico）允许 `inline` 预览，其余强制 `attachment`；所有附件响应带 `CSP: default-src 'none'; sandbox` 与 `Cross-Origin-Resource-Policy: same-origin`（`handler.go:343-367`）。
- 远程 `attach` 只保存 URL，不主动抓取；URL 必须是 http(s)（`internal/model/parse.go:54-64`）。
- 同一 `sequence_id` 重发会复活已删除消息（`internal/store/message_store.go:125-132`），转发场景需注意。

---

## 6. 与 Python Apprise `ntfy://` 的差异（客户端侧）

这些是 `chuanyan://` 客户端与 Python 插件的行为差异，服务端无法补偿：

| 差异 | 影响 | 处理 |
|---|---|---|
| 无「>8000 字节转附件」逻辑 | 长消息直接走 JSON，受 64 KiB 上限约束；超限 413，错误里可见服务端原因 | 上限调整见阶段 2 |
| 无 `tk_` 前缀自动探测 | `chuanyan://tk_xxx@host/topic` 走 Basic 而非 Bearer | 文档推荐 `?token=`；客户端可选对齐 |
| 多主题 | `chuanyan://host/a/b` 逐主题各发一次；附件按「主题 × 文件」发送 | 已修复（阶段 1） |
| 无主题 / cloud 模式 | 已取消：无主题直接报错，`mode=cloud` 报错 | 已修复（决策 4A） |
| `X-Icon` | 已从 chuanyan 客户端移除，不再发送外链图标 | 已清理（P2） |
| `X-Click` 不做二次编码 | 非 ASCII URL 原样发送（Python 会二次编码） | 无需处理 |
| 无客户端重试 | 不产生客户端侧重复投递 | 无需处理 |
| 响应体 | 非 2xx 时附带不超过 256 字节的体片段 | 已修复（阶段 1） |
| `delay` / `email` | 客户端在构造目标时直接报错，不发出请求 | 已修复（阶段 1） |

---

## 7. 当前不支持

- 订阅/回放：`/{topic}/json|sse|ws|raw`、`poll=1`、`since=`、`Last-Event-ID`、消息 ID 语义。
- 定时投递：`delay` / `X-Delay` 返回 `400`（不再静默发出）。
- 邮件回执：`email` / `X-Email` 返回 `400`。
- 非 http(s) 的 `click`/`icon`/`attach`。
- JSON 中出现未声明字段返回 `400`（客户端升级需与服务端同步）。
- 官方 ntfy 公共实例的限额与过滤器行为。

---

## 8. 变更流程

1. **客户端是基准**：字段或形状变化先在 `apprise-go` 落地。客户端用 `internal/notify/chuanyan_golden_test.go` 生成 `internal/notify/testdata/chuanyan_golden.json`：

   ```bash
   UPDATE_CHUANYAN_GOLDEN=1 go test ./internal/notify -run TestChuanyanGolden
   ```

2. **服务端契约测试**：把该文件原样复制到 `internal/ingress/testdata/chuanyan_golden.json`，`internal/ingress/contract_test.go` 会逐条回放请求并断言落库字段。golden 变更而服务端未跟进时测试必须失败（已用「改一条期望」的反向演练验证）。
3. **向后兼容**：v1 内只做加法（新增头/字段可被旧服务端忽略）；删除或改义必须同时更新本文档、服务端与客户端。
4. **忽略即缺陷**：客户端会发送的字段，服务端要么处理，要么返回 400 并写入本文档的「不支持」清单；不得静默忽略。

---

## 9. 已定案决策

| # | 决策 | 定案（2026-12-12） | 落地 |
|---|---|---|---|
| 1 | 是否继续兼容 Python Apprise 的 `ntfy://` | 保留：同一入口接受其字段子集 | 文档以本契约为基准；`make interop` 继续覆盖 ntfy 形状 |
| 2 | `delay` / `X-Delay` | 不支持：服务端 400，客户端构造目标时报错 | 服务端 `params.go`；客户端 `chuanyan.go` + schema 移除 |
| 3 | 默认消息上限与附件总配额 | 256 KiB / 1 GiB，均可环境变量覆盖 | `internal/config/config.go`、README、compose |
| 4 | `chuanyan://` cloud 与无主题 | 取消 cloud：无主题报错，`mode=cloud` 报错 | 客户端 `chuanyan.go`、schema 移除 `mode` |
| 5 | 消息 `icon` | 不渲染；客户端默认不发送 `X-Icon` | 客户端 `includeImage` 默认 false、schema `image` 默认 false |
| 6 | `manage` 权限 | 移除：只保留 `publish` / `subscribe` | `internal/auth`、令牌页选项、README/发布说明 |

---

## 10. 中枢面（应用间消息与状态）

Apprise 投递入口是「通知边」；应用之间传递消息与状态使用独立的 `/api/v1/hub` 接口。两者共用同一套令牌与主题，但语义不同：中枢面不回放文本通知给终端用户，而是给应用消费。

### 10.1 认证

- 应用令牌：`publish` 用于发布，`subscribe` 用于读取/订阅/搜索/删除，主题必须匹配令牌模式。
- 管理员令牌/会话同样可用。
- 只接受 `Authorization: Bearer` 或 Basic；响应带 `X-Chuanyan-Protocol: 1`。

### 10.2 发布

```http
POST /api/v1/hub/topics/{topic}/messages
Authorization: Bearer tk_xxx
Idempotency-Key: req-42
Content-Type: application/json

{"kind":"state","key":"battery","payload":{"pct":80}}
```

字段：

| 字段 | 说明 |
|---|---|
| `kind` | `event`（默认）/`state`/`command`/`result` |
| `key` | `state` 必填；状态槽位，同一主题+key 后写覆盖前写 |
| `title` / `message` | 文本内容；与 `payload` 互斥 |
| `payload` | 任意 JSON，落库为 `content_type: application/json` |
| `correlation_id` | 命令/回执关联 ID |
| `priority` / `tags` / `click` | 与投递入口一致 |
| `idempotency_key` | 或同名请求头；同一主题内重放返回原消息（不再触发规则/广播） |

响应 `{"data": {message}}`，包含 `id`、`kind`、`correlation_id`、`cursor` 等。

### 10.3 读取

- `GET /api/v1/hub/topics`：列出令牌主题范围内已有消息的主题（需 `subscribe`），按最近消息时间倒序；管理员可见全部。响应 `{"topics": [{name, display_name, message_count, unread_count, last_message_at, …}]}`。
- `GET /api/v1/hub/topics/{topic}/messages?after=<seq>&since_time=<unix秒>&limit=<1-1000>&kind=`：返回 `seq > after` 且（给出 `since_time` 时）消息时间 `time >= since_time` 的消息（升序），`next` 为最后一条的 `seq`，`server_time` 为响应生成时的服务端 Unix 秒（消费端用它推进游标，避免本机时钟偏快跳过消息）。`since_time` 是秒级时间窗口，与 `/events?since=<seq>` 的序号语义不同；两者同时给出取交集，可用于按时间补拉后再按序号翻页。中枢读取忽略「已读 / 归档」这类人看的收件箱状态。
- `GET /api/v1/hub/messages?q=<关键词>&topic=<主题>&limit=<1-200>`：在令牌主题范围内搜索消息（需 `subscribe`，指定 `topic` 时还须落在令牌模式内），按消息时间倒序返回 `{"messages": [...]}`；`limit` 默认 50。`q` 为空时返回范围内最新消息。
- `GET /api/v1/hub/topics/{topic}/state/{key}`：返回状态槽位最新值；不存在或不是 `state` 时 404。
- `GET /api/v1/hub/topics/{topic}/state`：返回该主题全部状态槽位的最新值（按槽位名排序），响应 `{"states": [...], "count": n}`。
- `DELETE /api/v1/hub/topics/{topic}/messages/{id}`：消费端删除单条消息（需 `subscribe` 且主题在令牌模式内）；`id` 不属于该主题按 404 处理，接口幂等（重复删除仍 200）。删除同时广播 `message_delete` 控制事件。

### 10.4 订阅（SSE）

```http
GET /api/v1/hub/topics/{topic}/events?since=<seq>
Authorization: Bearer tk_xxx
Last-Event-ID: <message-id>
```

- 连接建立后先收到一帧 `event: open`，`data:` 为 `{"protocol":1,"server_time":<unix秒>}`：服务端时间供客户端校准本地时钟。
- **默认只推实时**；`since=0` 才从最早回放，`since=<seq>` 回放该序号之后。带 `Last-Event-ID` 时按该消息的 seq 续传。
- 单次回放最多 1000 条。若回放打满上限且后面仍有缺口，服务端在回放末尾补一帧 `event: message`、`data:` 为 `{"event":"replay_limited","next_seq":<最后一条的seq>,"limit":1000}`（没有 `id:` 与 `seq`，不推进消费进度）；客户端必须改用 `/messages?after=<next_seq>` 分页把剩余缺口补齐，不能把回放到此为止当成已追平。
- 每条事件的 `id:` 是消息 ID，`event: message`，`data:` 是消息 JSON（含内部 `seq`，供客户端计算滞后与续传）。
- 语义为至少一次：订阅建立与回放之间存在极小窗口可能重复，客户端应按消息 ID 去重。
- 服务端 30 秒心跳（`keepalive` 注释行）。慢消费者会被断开，依赖 `Last-Event-ID` 重连补齐。
- 参考实现：`apprise-go` 的 `hub` 包（`Client.Subscribe` 自动带 `Last-Event-ID` 重连并按 ID 去重）。

#### 跨主题聚合订阅

```http
GET /api/v1/hub/events?topics=alerts,deploys
Authorization: Bearer tk_xxx
```

- 一条 SSE 连接同时订阅多个主题（逗号分隔，去重后 1–64 个）；每个主题都必须落在令牌主题范围内，否则整条请求返回 403；缺 `topics`、主题名不合法或超过上限返回 400。
- `event: open` 的 `data:` 为 `{"protocol":1,"server_time":<unix秒>,"topics":[...]}`，`topics` 是实际生效的覆盖范围。
- **只推实时，不支持 `since` / `Last-Event-ID` 回放**：各主题的 `seq` 彼此独立，回放与补拉请用单主题 `/events` 或 `/messages` 分页。
- 帧格式与单主题流一致：普通消息带 `id:`（消息 ID）与 `seq`，控制事件不带；30 秒 `keepalive` 心跳；慢消费者被断开后由客户端重连并补拉。聚合连接不计入单主题消费滞后统计（`/api/v1/hub/stats` 的 `lag`）。

#### 控制事件

所有帧的 SSE 帧名都是 `event: message`，真正的类型在 `data` 的 `event` 字段：

| `event` | 含义 | 附带字段 |
|---|---|---|
| `message` | 普通消息（默认） | — |
| `message_clear` | 已读，含整主题已读与过期清除 | `sequence_id` |
| `message_unread` | 取消已读 | `sequence_id` |
| `message_update` | 钉住 / 归档 | `state`：`pinned` / `unpinned` / `archived` / `unarchived` |
| `message_delete` | 删除 | `sequence_id` |

两条约束：

- 控制事件的 `id:` 是新生成的**广播 ID**，`data` 里没有 `seq`。它**不能**用作
  `Last-Event-ID`：服务端按 id 只在 `messages` 表里查序号，查不到就退化为「只推实时」，
  断线窗口的消息会静默丢失。续传游标只能来自普通消息。
- 控制事件不进 `/messages` 历史（该接口只返回 `event=message`）。断线期间错过的状态变更，
  靠重新读取消息的 `read` / `read_at` / `pinned` / `archived` 字段对齐。

### 10.5 有界长轮询（wait）

```http
GET /api/v1/hub/topics/{topic}/wait?since_time=<unix秒>&timeout=<秒>
Authorization: Bearer tk_xxx
```

- 面向没有 APNs 的后台客户端做低延迟唤醒：`since_time` 之后已有消息就立即返回，没有就挂起，直到新消息到达或超时。需要 `subscribe` 权限且主题在令牌范围内（否则 403）。
- `since_time` 语义与 `/messages` 相同（Unix 秒，按 `time >= since_time` 过滤）；`timeout` 默认 25 秒、范围 1–30 秒，越界或非法返回 400。上限刻意压短：客户端是在后台系统唤醒的时间片里消费结果的，单个请求不能挂太久。
- 有消息时响应与 `GET /messages?since_time=…` 同形：`{"messages":[...],"next":<最后一条 seq>,"server_time":<unix秒>}`，单次最多 100 条。
- 超时返回 `200`：`{"messages":[],"next":0,"server_time":<unix秒>}`；客户端收到后照常再用 `/messages` 补拉一次，再按新游标发起下一跳。
- 唤醒条件只看「普通消息且 `time > since_time`」（秒级严格大于）：与游标落在同一秒的消息不会唤醒长轮询，由下一跳或超时后的常规补拉覆盖；控制事件（已读、删除等）也不唤醒。服务端先注册订阅再检查存量消息，避免检查与订阅之间漏掉唤醒。
- 等待期间计入主题订阅连接数（`/stats` 的 `subscribers`），不计入 `lag`。语义是提醒而非投递保证：唤醒后消息内容仍以 `/messages` 为准，客户端按消息 ID 去重。

### 10.6 状态保留

- `state` 消息的 `sequence_id` 等于状态键；最新值不设到期时间，常驻。
- 被覆盖的历史修订按主题保留策略回收；主题为永久保留时历史也保留。
- 删除/归档状态槽位与普通消息一致（管理端操作）。

### 10.7 统计与注册表（管理员）

- `GET /api/v1/hub/stats`：每个主题的当前消息数、未读数、订阅连接数、最新 `seq`、最落后订阅的已送达 `seq` 与滞后（`lag = last_seq - delivered_seq`）、最近 1 小时/24 小时发布量；以及全局订阅数。
- `GET /api/v1/hub/apps`：从令牌与主题约定推导的应用注册表——令牌名、权限、主题模式、匹配到的主题、发布条数、最近发布时间、是否已撤销。

限流按「令牌 + 主题」计：一个应用刷某个主题不会拖慢它对其它主题的发布。

### 10.8 命令 / 回执模式

命令与回执不需要新存储，用主题 + 关联 ID 表达：

1. A 发布 `{"kind":"command","correlation_id":"c-1","payload":{...}}` 到 B 的主题（或共享命令主题）。
2. B 订阅该主题，处理后发布 `kind=result`、`correlation_id=c-1` 的回执。
3. A 通过订阅过滤 `correlation_id` 或按约定读取回执主题。

客户端提供 `PublishState`、`GetState`、`Subscribe`、`Reply`，以及封装好的 `Request`：发布 `command` 后等待同 `correlation_id` 的 `result`（默认同主题，可用 `ReplyTopic` 指定回执主题；超时可控）。订阅读取失败由调用方重试，`Reply` 即对命令的回执。
