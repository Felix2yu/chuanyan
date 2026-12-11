# 传言 Chuanyan

单用户个人通知与消息桥梁：兼容 ntfy 的发布/订阅协议，内置 Web 管理界面、保留清理与 Webhook/主题转发。单个 Go 二进制内嵌前端与 SQLite，无外部数据库依赖。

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
| `CHUANYAN_MAX_MESSAGE_BYTES` | `65536` | 单条消息正文上限 |
| `CHUANYAN_MAX_ATTACHMENT_BYTES` | `15728640` | 单个附件上限 |
| `CHUANYAN_MAX_TOTAL_ATTACHMENT_BYTES` | `0` | 附件总占用上限，`0` 表示不限制 |
| `CHUANYAN_RETENTION_SECONDS` | `0` | 全局保留秒数，`0` 表示永久；管理端可改 |
| `CHUANYAN_CLEANUP_INTERVAL` | `15m` | 清理周期，启动时总会先清理一次 |
| `CHUANYAN_HTTP_TIMEOUT` | `10s` | Webhook/动作请求超时 |
| `CHUANYAN_SHUTDOWN_TIMEOUT` | `10s` | 优雅退出等待时间 |

## 数据目录、备份与恢复

数据目录固定包含三部分，备份必须同时覆盖：

```text
$CHUANYAN_DATA_DIR/
├── chuanyan.db        # SQLite（WAL 模式）数据库
├── chuanyan.db-wal    # 运行中可能存在，备份时需一并处理
├── chuanyan.db-shm
├── secret.key         # 规则敏感请求头加密密钥，丢失将无法解密已保存的头
└── attachments/       # 本地附件原始文件
```

- 停机一致性备份：停止进程后复制整个数据目录。
- 在线一致性备份：先执行 `sqlite3 chuanyan.db ".backup 'backup.db'"`，再复制 `secret.key` 与 `attachments/`；恢复时用备份文件替换 `chuanyan.db` 并删除旧的 `-wal`/`-shm`。
- 丢失 `secret.key` 会导致已保存的 Webhook 敏感头无法解密；丢失 `attachments/` 会导致附件记录存在但下载 404。
- 重启恢复：SQLite 与附件先落盘再广播，正常停机或异常重启后均以数据库为准；待投递任务会从 `deliveries` 恢复。

## 容器与 Compose

```bash
# 首次启动建议显式提供管理员令牌，避免从日志获取
CHUANYAN_ADMIN_TOKEN=tk_你的管理员令牌 docker compose up -d --build

docker compose ps
curl --noproxy '*' http://127.0.0.1:8090/healthz
```

- 数据卷 `chuanyan-data` 挂载到 `/data`，包含数据库、附件与 `secret.key`；容器重建不会丢失数据。
- 镜像以非 root 用户（UID 10001）运行，暴露 `8090`，内置 `HEALTHCHECK`。
- Compose 默认只发布到 `127.0.0.1:8090`。需要外部访问时请在前面加 TLS 反向代理，并设置 `CHUANYAN_BASE_URL=https://你的域名`。
- 仅构建镜像：`docker build -t chuanyan:local .`。网络受限时可覆盖模块/包镜像源，例如 `docker build --build-arg GOPROXY=https://goproxy.cn,direct --build-arg NPM_REGISTRY=https://registry.npmmirror.com -t chuanyan:local .`；Compose 对应 `CHUANYAN_GOPROXY` 与 `CHUANYAN_NPM_REGISTRY`。

## 安全边界

- 无公开注册入口：仅管理员令牌换取 Web 会话；应用令牌按 `publish|subscribe|manage` 与主题模式授权，撤销立即生效。
- 会话 Cookie 为 `HttpOnly`、`SameSite=Strict`；管理 API 的非安全方法拒绝跨站写请求。
- 附件下载强制认证并校验主题授权；仅安全光栅图片允许内联预览，SVG/HTML 等强制下载，响应附带 CSP 沙箱。
- 远程 `Attach` 只保存 URL、不主动抓取；Webhook 与测试目标由管理员显式配置并限制为 `http(s)`。若部署在不可信环境，请通过防火墙限制服务可访问的出站地址，避免管理员配置指向内网元数据服务。
- 反向代理部署时请覆盖而非追加 `X-Forwarded-For`，避免客户端伪造来源 IP 绕过登录限流。
- 访问日志只记录方法、路径、状态与耗时，不记录查询参数、正文、令牌或附件内容。

## 运维观测

- `GET /healthz`：仅返回 `{"status":"ok"|"unavailable"}`，不泄露路径、SQL 或版本。
- 结构化日志包含 `request_id`、`duration_ms`；清理任务输出不含正文的计数；投递错误会脱敏 URL 并截断。
- 管理端 `GET /api/v1/maintenance` 返回最近清理统计与附件占用；`GET /api/v1/overview` 同时给出版本与待投递数量。

## 验证

```bash
go vet ./...
go test ./...
go test -race ./...
make build
```

端到端互操作验证（Apprise 1.9.6 + 官方 ntfy Go 客户端）见 `make interop`。
