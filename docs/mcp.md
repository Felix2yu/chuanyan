# 传言 MCP 接入

- **状态**：已实现，2026-12-14
- **范围**：把传言的主题、收件箱与发布能力以 [Model Context Protocol](https://modelcontextprotocol.io) 暴露给 AI 客户端
- **实现**：`internal/mcp`（协议与工具）、`internal/server/server.go`（路由）、`cmd/chuanyan/mcp.go`（stdio 桥接）

传言的 MCP 面复用现有应用令牌与主题授权：**令牌能做什么，模型就能做什么**。没有额外的 MCP 专属凭据，也没有绕过权限的旁路。

---

## 1. 两种传输

| 传输 | 入口 | 适用场景 |
|---|---|---|
| Streamable HTTP | `POST /mcp` | 远程客户端、容器部署、同一令牌多客户端共用 |
| stdio 桥接 | `chuanyan mcp` | 只支持 stdio 的客户端（Claude Desktop 等） |

### 1.1 Streamable HTTP

- 单一端点 `POST /mcp`，每条 JSON-RPC 消息一次请求，响应为 `application/json`（不启用 SSE 流）。
- **不分配会话**：服务端不返回 `Mcp-Session-Id`，客户端也无需回传；可在反向代理后水平复用。
- 通知（无 `id` 的消息）返回 `202 Accepted` 且无响应体。
- `GET` / `DELETE /mcp` 返回 `405`（本实现不提供服务端主动推送，也不存在会话可删除）。
- 校验 `Origin`：浏览器带来的跨站来源返回 `403`，防止 DNS 重绑定；非浏览器客户端通常不带该头。
- 显式给出 `MCP-Protocol-Version` 且不受支持时返回 `400`。

### 1.2 stdio 桥接

```bash
chuanyan mcp --url http://127.0.0.1:8090 --token tk_你的应用令牌
```

- 从 stdin 逐行读取 JSON-RPC 消息，转发到 `<url>/mcp`，把响应按行写回 stdout；诊断信息只写 stderr。
- 不打开数据库、不启动 HTTP：数据与权限始终以运行中的服务为准，避免双进程写同一个 SQLite。
- 默认地址取 `CHUANYAN_BASE_URL`，其次 `http://$CHUANYAN_ADDR`（默认 `127.0.0.1:8090`）；令牌也可用 `CHUANYAN_TOKEN` / `CHUANYAN_ADMIN_TOKEN` 提供。
- 只支持转发到传言自身的 `/mcp`：它不做 SSE 解析，不适用于其它 MCP 服务端。

---

## 2. 鉴权与权限

- 认证方式与投递入口一致：`Authorization: Bearer tk_...`；也接受 Basic（令牌放在密码位）与管理员会话 Cookie。
- 工具按权限分组：

| 权限 | 能做什么 |
|---|---|
| `publish` | `publish_message` |
| `subscribe` | `list_topics`、`get_topic`、`list_messages`、`get_message`、`set_message_read`、`set_message_archived`、`whoami` |
| 管理员（`is_admin`） | `get_overview`、`create_topic`，以及上述全部 |

- 主题范围（`topic_patterns`）对每个工具生效：越界主题直接拒绝，不返回任何内容；未指定主题的 `list_messages` 只查询令牌可见主题。
- 权限不足、主题越界、参数非法都返回 `isError: true` 的工具结果（HTTP 仍为 200），错误文本为中文，便于模型自行纠偏。

---

## 3. 协议版本

支持 `2026-07-28`、`2025-11-25`、`2025-06-18`、`2025-03-26`、`2024-11-05`：

- 实现：官方 `github.com/modelcontextprotocol/go-sdk`（无状态 Streamable HTTP，对齐 `.github/docs/mcp-contract.md`）；HTTP 包装层保留原有 Origin 校验、Bearer 鉴权与身份注入，并对早期未带 `Mcp-Method`/`Mcp-Name` 或完整 `_meta` 三元组的 2026-07-28 客户端自动补齐。

- 旧版握手 `initialize`：若客户端请求的版本在列表内则原样回显，否则回退到 `2025-11-25`。
- 新版 `server/discover`：返回 `supportedVersions`、`capabilities`、`serverInfo` 与 `instructions`，供无会话客户端预先选择版本。
- 结果统一带 `resultType: "complete"` 与 `_meta["io.modelcontextprotocol/serverInfo"]`；旧客户端忽略未知字段，新客户端可据此识别服务端。

---

## 4. 工具

| 工具 | 权限 | 说明 |
|---|---|---|
| `publish_message` | `publish` | 发布消息，返回 `id`、`sequence_id`、`seq` 与时间 |
| `list_topics` | `subscribe` | 可见主题及消息数、未读数、最近消息时间 |
| `get_topic` | `subscribe` | 单个主题的配置、保留策略与统计 |
| `list_messages` | `subscribe` | 按主题、关键词、状态、标签、优先级、类别分页读取 |
| `get_message` | `subscribe` | 单条消息详情与所在主题的保留策略 |
| `set_message_read` | `subscribe` | 标记已读 / 未读 |
| `set_message_archived` | `subscribe` | 归档 / 取消归档 |
| `get_overview` | 管理员 | 主题、消息、附件、规则、待投递的总览 |
| `create_topic` | 管理员 | 创建空主题，可写显示名称与说明 |
| `whoami` | 任意有效令牌 | 当前令牌名称、权限与主题范围 |

### 4.1 `publish_message`

```json
{
  "topic": "app-deploy",
  "title": "构建完成",
  "message": "部署到生产环境",
  "priority": "high",
  "tags": ["ci"],
  "markdown": true
}
```

- `priority` 接受 `1`–`5` 或 `min` / `low` / `default` / `high` / `max` / `urgent`。
- `kind=state` 配合 `key` 表示状态消息（同主题同槽位后写覆盖前写）；`correlation_id` 与 `idempotency_key` 分别用于命令回执配对与幂等重放。
- 正文长度受 `CHUANYAN_MAX_MESSAGE_BYTES`（默认 256 KiB）限制；主题不存在会自动创建，与 Apprise 投递一致。

### 4.2 `list_messages`

| 参数 | 说明 |
|---|---|
| `topic` | 只看某个主题；省略则跨可见主题查询 |
| `query` | 标题与正文关键词（≥3 字符走 FTS） |
| `status` | `unread` / `read` / `archived`；省略表示未归档的全部消息 |
| `priority` / `tag` / `kind` / `pinned` | 附加筛选 |
| `limit` | 1–200，默认 50 |
| `cursor` | 上一次返回的 `next_cursor`（字符串，避免超出 JS 安全整数） |

### 4.3 资源

| URI | 权限 | 内容 |
|---|---|---|
| `chuanyan://topics` | `subscribe` | 可见主题清单（JSON 文本） |
| `chuanyan://overview` | 管理员 | 总览统计（JSON 文本） |

未开放的能力：附件上传、删除消息、清空主题、规则与投递管理。这些操作要么破坏性强，要么依赖文件句柄，仍由 Web 管理界面与 `/api/v1` 负责。

---

## 5. 客户端配置

### 5.1 HTTP 客户端（通用）

```json
{
  "mcpServers": {
    "chuanyan": {
      "type": "http",
      "url": "https://notify.example.com/mcp",
      "headers": { "Authorization": "Bearer tk_你的应用令牌" }
    }
  }
}
```

Claude Code 等 CLI 客户端：

```bash
claude mcp add --transport http chuanyan https://notify.example.com/mcp \
  --header "Authorization: Bearer tk_你的应用令牌"
```

### 5.2 stdio 客户端

```json
{
  "mcpServers": {
    "chuanyan": {
      "command": "/usr/local/bin/chuanyan",
      "args": ["mcp", "--url", "http://127.0.0.1:8090"],
      "env": { "CHUANYAN_TOKEN": "tk_你的应用令牌" }
    }
  }
}
```

> 容器部署时二进制在镜像内，请在宿主机放一份同版本 `chuanyan` 只用于桥接，或直接使用 HTTP 传输。

### 5.3 手工验证

```bash
TOKEN=tk_你的应用令牌
curl --noproxy '*' -sS http://127.0.0.1:8090/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}'

curl --noproxy '*' -sS http://127.0.0.1:8090/mcp \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_messages","arguments":{"limit":5}}}'
```

---

## 6. 安全与运维

- MCP 端点不参与投递限流（客户端一次会话会连续发起多条消息），但必须持有有效令牌；令牌撤销立即生效。
- 审计日志记录 `method`、令牌名称、状态码与耗时，不记录正文与参数。
- 令牌权限建议按用途最小化：只发通知的客户端给 `publish` + 单一主题模式；需要读取收件箱的客户端再给 `subscribe`。
- 部署在公网时务必经 TLS 反向代理，并保留 `Origin` 头透传，跨站校验才有意义。
