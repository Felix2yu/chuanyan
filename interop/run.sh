#!/usr/bin/env bash
# T12 外部互操作验证：
#   1. 临时端口 + 临时数据目录启动传言，创建仅限测试主题的令牌；
#   2. 仓库外临时 venv 安装固定版本 Apprise，用 ntfy:// 与 ntfys:// 发送文本、
#      Markdown、优先级、标签、点击/图标和附件；
#   3. 用官方 ntfy Go 客户端做发布、JSON 订阅与 since 恢复；
#   4. 用真实 SSE 客户端校验订阅回放。
# 不读取、不打印用户真实配置；所有令牌都是本次运行临时生成。
set -euo pipefail

ROOT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
INTEROP_DIR=$ROOT_DIR/interop
APPRISE_VERSION=${APPRISE_VERSION:-1.9.6}
WORK_DIR=${WORK_DIR:-$(mktemp -d "${TMPDIR:-/tmp}/chuanyan-t12.XXXXXX")}
KEEP_WORK_DIR=${KEEP_WORK_DIR:-0}

# 本机代理会拦截 127.0.0.1 请求，测试统一绕过。
export NO_PROXY="127.0.0.1,localhost"
export no_proxy="$NO_PROXY"

log() { printf '\n==> %s\n' "$*"; }
fail() { printf '\nFAIL: %s\n' "$*" >&2; exit 1; }

pick_python() {
  local candidate
  for candidate in "${PYTHON:-}" python3.12 python3.13 python3.11 python3; do
    if [ -n "$candidate" ] && command -v "$candidate" >/dev/null 2>&1; then
      printf '%s' "$candidate"
      return 0
    fi
  done
  return 1
}

free_port() {
  "$PYTHON_BIN" -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()'
}

wait_http() {
  local url=$1
  shift
  local attempt
  for attempt in $(seq 1 100); do
    if curl -fsS --noproxy '*' -m 1 "$@" "$url" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.1
  done
  return 1
}

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [ -n "${PROXY_PID:-}" ]; then
    kill "$PROXY_PID" 2>/dev/null || true
    wait "$PROXY_PID" 2>/dev/null || true
  fi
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

for tool in go curl jq openssl; do
  command -v "$tool" >/dev/null 2>&1 || fail "缺少依赖：$tool"
done
PYTHON_BIN=$(pick_python) || fail "未找到可用的 Python（可用 PYTHON=/path/to/python3.12 指定）"

mkdir -p "$WORK_DIR/data" "$WORK_DIR/certs"
SERVER_PORT=$(free_port)
TLS_PORT=$(free_port)
[ "$TLS_PORT" != "$SERVER_PORT" ] || TLS_PORT=$(free_port)
ADMIN_TOKEN="tk_$(openssl rand -hex 16)"
BASE_URL="http://127.0.0.1:$SERVER_PORT"

log "构建传言临时二进制"
(cd "$ROOT_DIR" && go build -trimpath -o "$WORK_DIR/chuanyan" ./cmd/chuanyan)

log "启动临时实例 127.0.0.1:${SERVER_PORT}（数据目录 ${WORK_DIR}/data）"
CHUANYAN_DATA_DIR="$WORK_DIR/data" \
CHUANYAN_ADMIN_TOKEN="$ADMIN_TOKEN" \
CHUANYAN_ADDR="127.0.0.1:$SERVER_PORT" \
  "$WORK_DIR/chuanyan" >"$WORK_DIR/server.log" 2>&1 &
SERVER_PID=$!
wait_http "$BASE_URL/healthz" || { tail -20 "$WORK_DIR/server.log" >&2; fail "临时实例未能启动"; }

log "创建仅限 t12-* 主题的测试令牌"
TOKEN=$(curl -fsS --noproxy '*' \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"t12-interop","permissions":["publish","subscribe"],"topic_patterns":["t12-*"]}' \
  "$BASE_URL/api/v1/tokens" | jq -r '.data.token')
[ -n "$TOKEN" ] && [ "$TOKEN" != "null" ] || fail "创建测试令牌失败"

log "准备 Apprise $APPRISE_VERSION 临时虚拟环境"
VENV=${APPRISE_VENV:-$WORK_DIR/venv}
if [ ! -x "$VENV/bin/python" ]; then
  "$PYTHON_BIN" -m venv "$VENV"
fi
if ! "$VENV/bin/python" - "$APPRISE_VERSION" <<'PY' >/dev/null 2>&1
import sys
import apprise
sys.exit(0 if apprise.__version__ == sys.argv[1] else 1)
PY
then
  PIP_ARGS=(-q --timeout 120)
  if [ -n "${PIP_INDEX_URL:-}" ]; then
    PIP_ARGS+=(--index-url "$PIP_INDEX_URL")
  fi
  if ! "$VENV/bin/pip" install "${PIP_ARGS[@]}" "apprise==$APPRISE_VERSION"; then
    printf '默认 PyPI 安装失败，改用清华镜像重试\n'
    "$VENV/bin/pip" install -q --timeout 120 -i https://pypi.tuna.tsinghua.edu.cn/simple "apprise==$APPRISE_VERSION" \
      || fail "安装 Apprise $APPRISE_VERSION 失败"
  fi
fi

ATTACHMENT="$WORK_DIR/t12-attachment.txt"
"$PYTHON_BIN" - "$ATTACHMENT" <<'PY'
import sys
path = sys.argv[1]
with open(path, "w", encoding="utf-8") as handle:
    handle.write("chuanyan T12 interop attachment\n")
    for index in range(64):
        handle.write(f"line {index:02d}: apprise -> ntfy -> chuanyan\n")
PY

log "Apprise 通过 ntfy:// 发送文本、Markdown、远程附件与本地附件"
"$VENV/bin/python" "$INTEROP_DIR/apprise_send.py" \
  --base-url "$BASE_URL" \
  --token "$TOKEN" \
  --manifest "$WORK_DIR/apprise-http.json" \
  --attachment "$ATTACHMENT" \
  --only http

log "生成自签 CA 与服务器证书"
(
  cd "$WORK_DIR/certs"
  openssl req -x509 -newkey rsa:2048 -sha256 -days 2 -nodes \
    -keyout ca.key -out ca.pem -subj "/CN=chuanyan-interop-ca" \
    -addext "basicConstraints=critical,CA:TRUE" \
    -addext "keyUsage=critical,keyCertSign,cRLSign" >/dev/null 2>&1
  openssl req -newkey rsa:2048 -sha256 -nodes \
    -keyout server.key -out server.csr -subj "/CN=127.0.0.1" >/dev/null 2>&1
  printf 'basicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\nsubjectAltName=IP:127.0.0.1\n' > server.ext
  openssl x509 -req -sha256 -days 2 -in server.csr -CA ca.pem -CAkey ca.key \
    -CAcreateserial -out server.pem -extfile server.ext >/dev/null 2>&1
)

log "构建并启动临时 TLS 终止代理 127.0.0.1:$TLS_PORT"
(cd "$INTEROP_DIR" && go build -trimpath -o "$WORK_DIR/tlsproxy" ./tlsproxy)
"$WORK_DIR/tlsproxy" \
  -listen "127.0.0.1:$TLS_PORT" \
  -target "$BASE_URL" \
  -cert "$WORK_DIR/certs/server.pem" \
  -key "$WORK_DIR/certs/server.key" >"$WORK_DIR/tlsproxy.log" 2>&1 &
PROXY_PID=$!
wait_http "https://127.0.0.1:$TLS_PORT/healthz" --cacert "$WORK_DIR/certs/ca.pem" \
  || { cat "$WORK_DIR/tlsproxy.log" >&2; fail "TLS 代理未能启动"; }

log "Apprise 通过 ntfys:// 发送消息"
REQUESTS_CA_BUNDLE="$WORK_DIR/certs/ca.pem" \
  "$VENV/bin/python" "$INTEROP_DIR/apprise_send.py" \
  --base-url "https://127.0.0.1:$TLS_PORT" \
  --token "$TOKEN" \
  --manifest "$WORK_DIR/apprise-tls.json" \
  --attachment "$ATTACHMENT" \
  --only tls

kill "$PROXY_PID" 2>/dev/null || true
wait "$PROXY_PID" 2>/dev/null || true
PROXY_PID=""

log "校验消息字段、附件 SHA-256、JSON/SSE 订阅与 since 恢复"
"$VENV/bin/python" "$INTEROP_DIR/verify.py" \
  --base-url "$BASE_URL" \
  --admin-token "$ADMIN_TOKEN" \
  --token "$TOKEN" \
  --manifest "$WORK_DIR/apprise-http.json" \
  --manifest "$WORK_DIR/apprise-tls.json" \
  --subscription-topic "t12-apprise"

log "用官方 ntfy Go 客户端验证发布、JSON 订阅与 since 恢复"
(cd "$INTEROP_DIR" && go build -trimpath -o "$WORK_DIR/ntfygo" ./ntfygo)
"$WORK_DIR/ntfygo" -base "$BASE_URL" -token "$TOKEN" -topic "t12-go"

printf '\nT12 互操作验证通过：Apprise %s、官方 ntfy Go 客户端、ntfy/ntfys 与 JSON/SSE 订阅\n' "$APPRISE_VERSION"
