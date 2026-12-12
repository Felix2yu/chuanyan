#!/usr/bin/env bash
# 中枢契约端到端：临时实例 + apprise-go 的 hub 集成测试。
# 用法：make hub-e2e 或 APPRISE_GO_DIR=/path/to/apprise ./scripts/hub-e2e.sh
set -euo pipefail

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
APPRISE_GO_DIR=${APPRISE_GO_DIR:-$ROOT_DIR/../apprise}
WORK_DIR=${WORK_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/chuanyan-hub-e2e.XXXXXX")}
KEEP_WORK_DIR=${KEEP_WORK_DIR:-0}

log() { printf '\n==> %s\n' "$*"; }
fail() { printf '\nFAIL: %s\n' "$*" >&2; exit 1; }

for tool in go curl python3; do
  command -v "$tool" >/dev/null 2>&1 || fail "缺少依赖：$tool"
done
[ -d "$APPRISE_GO_DIR/hub" ] || fail "找不到 apprise-go 的 hub 包：$APPRISE_GO_DIR（可用 APPRISE_GO_DIR 指定）"

export NO_PROXY="127.0.0.1,localhost"
export no_proxy="$NO_PROXY"

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [ -n "${SERVER_PID:-}" ]; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [ "$KEEP_WORK_DIR" = "1" ]; then
    printf '工作目录保留在 %s\n' "$WORK_DIR"
  else
    rm -rf "$WORK_DIR"
  fi
  exit "$status"
}
trap cleanup EXIT INT TERM

mkdir -p "$WORK_DIR/data"
PORT=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()')
BASE="http://127.0.0.1:$PORT"
ADMIN="tk_$(python3 -c 'import secrets; print(secrets.token_hex(16))')"

log "构建传言"
(cd "$ROOT_DIR" && go build -trimpath -o "$WORK_DIR/chuanyan" ./cmd/chuanyan)

log "启动临时实例 $BASE"
CHUANYAN_DATA_DIR="$WORK_DIR/data" CHUANYAN_ADMIN_TOKEN="$ADMIN" CHUANYAN_ADDR="127.0.0.1:$PORT" \
  "$WORK_DIR/chuanyan" >"$WORK_DIR/server.log" 2>&1 &
SERVER_PID=$!
for _ in $(seq 1 100); do
  curl -fsS --noproxy '*' "$BASE/healthz" >/dev/null 2>&1 && break
  sleep 0.1
done
curl -fsS --noproxy '*' "$BASE/healthz" >/dev/null 2>&1 || { tail -20 "$WORK_DIR/server.log" >&2; fail "临时实例未能启动"; }

log "创建仅限 hubtest 的测试令牌"
TOKEN=$(curl -fsS --noproxy '*' \
  -H "Authorization: Bearer $ADMIN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"hub-e2e","permissions":["publish","subscribe"],"topic_patterns":["hubtest"]}' \
  "$BASE/api/v1/tokens" | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["token"])')
[ -n "$TOKEN" ] || fail "创建测试令牌失败"

log "运行 apprise-go hub 集成测试"
(cd "$APPRISE_GO_DIR" && CHUANYAN_HUB_URL="$BASE" CHUANYAN_HUB_TOKEN="$TOKEN" go test ./hub -run TestIntegration -v)

printf '\n中枢契约验证通过：状态覆盖、快照、订阅回放与命令往返\n'
