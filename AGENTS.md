# AGENTS.md

面向 AI 代理的项目约定。跨仓库契约以 `Felix2yu/.github` 为准，HTTP 规范见
[`docs/api-contract.md`](https://github.com/Felix2yu/.github/blob/main/docs/api-contract.md)。

## 项目概览

传言（chuanyan）是单用户个人通知与消息桥梁：`chuanyan://` / `chuanyans://` 投递入口、
Web 管理界面、保留清理与转发。Go 1.27 单二进制内嵌 Svelte 前端，SQLite（modernc.org/sqlite，无 CGO）。

## 目录

- `cmd/chuanyan/`：唯一 main 包；版本变量由 CI 注入，必须保持被引用
- `internal/`：API、存储、静默路由与 MCP 等业务包；`internal/static/dist` 是 `//go:embed all:dist` 的前端产物目录
- `web/`：Svelte 5（SvelteKit 3 + adapter-static，纯 SPA）+ TypeScript 前端工程
- `scripts/build.sh`：唯一构建实现；`interop/` 与 `scripts/hub-e2e.sh` 是互操作测试
- `docs/protocol.md`：投递协议字段矩阵与响应契约，改协议必须同步维护

## 命令

```bash
make build / dev / web / test / vet / lint / fmt / docker / clean
make interop / hub-e2e
```

前端一律用 pnpm，禁止生成 `package-lock.json` / `yarn.lock` / `bun.lockb`。

## 技术约束

- Go 1.27，`CGO_ENABLED=0`；SQLite 用 `modernc.org/sqlite`
- JSON 字段与同名请求头等价（请求头优先）；支持一次 POST 多行 JSON
- 不支持 `delay` / `email` 必须返回 400，不得静默忽略
- 投递协议与 `apprise-go` 客户端实现保持对齐；改请求 / 响应形状先改 `docs/protocol.md`

## HTTP 契约

- 提供免鉴权 `GET /healthz`（不依赖数据库）；存量健康路径保留为别名
- 错误体 `{"error":{"code","message"}}` 冻结；5xx 不泄露 `err.Error()` / SQL / 路径
- 配置优先级 `flag > env > 配置 > 默认`，环境变量前缀 `CHUANYAN_`
- 内嵌 SQLite 的 `backup` 子命令按 `.github/docs/backup.md` 实现（`manifest.json` + `format_version`）

## 改动后自查

1. `gofmt -l ./cmd ./internal` 无输出
2. `go vet ./...`
3. `go test ./...`
4. `cd web && pnpm run lint && pnpm run build`
5. 改投递协议时跑 `make interop`

## 不要做

- 不要为了“统一”改名既有 `/api/v1` 存量路径或错误信封
- 不要把 `err.Error()`、SQL 或上游响应体写进 5xx 响应
- 不要在协议未写明的字段上静默成功或静默丢弃
