#!/usr/bin/env bash
# 传言构建脚本：前端 -> go:embed 暂存 -> 单二进制。
#
# 用法：
#   ./scripts/build.sh                 # 完整构建，产物 bin/chuanyan
#   ./scripts/build.sh --stage-only    # CI 用：只补回 embed 占位文件
#   GO_BIN=/path/to/go PNPM_BIN=/path/to/pnpm ./scripts/build.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

step() { printf '\033[1;34m==>\033[0m %s\n' "$1"; }
die()  { printf '\033[1;31m错误：\033[0m %s\n' "$1" >&2; exit 1; }

STAGE_ONLY=0
for arg in "$@"; do
  case "$arg" in
    --stage-only) STAGE_ONLY=1 ;;
    -h|--help) sed -n '2,9p' "$0"; exit 0 ;;
    *) die "未知参数：$arg" ;;
  esac
done

# Vite 的 emptyOutDir 会删掉 internal/static/dist/.gitkeep；补回来避免
# go:embed 目录为空、以及每次构建后工作区出现一条删除记录。
stage_only() {
  [ -f internal/static/dist/index.html ] || die "internal/static/dist/index.html 不存在：前端还没构建"
  touch internal/static/dist/.gitkeep
}

if [ "$STAGE_ONLY" -eq 1 ]; then
  stage_only
  exit 0
fi

resolve_bin() {
  local env_name="$1" name="$2" cand
  if [ -n "${!env_name:-}" ]; then
    [ -x "${!env_name}" ] || die "$env_name=${!env_name} 不可执行"
    return
  fi
  for cand in "$(command -v "$name" 2>/dev/null || true)" \
              "/opt/homebrew/bin/$name" "/usr/local/bin/$name"; do
    if [ -n "$cand" ] && [ -x "$cand" ]; then
      printf -v "$env_name" '%s' "$cand"
      return
    fi
  done
  die "找不到 $name，可用 $env_name 指定"
}

check_node_major() {
  local want major have
  [ -f .nvmrc ] || die "缺少 .nvmrc"
  want="$(tr -d 'v \n' < .nvmrc)"
  major="${want%%.*}"
  have="$("${NODE_BIN:-node}" -v | tr -d 'v' | cut -d. -f1)"
  [ "$have" -ge "$major" ] || die "node 版本过低：$("${NODE_BIN:-node}" -v)，.nvmrc 要求 $want"
}

resolve_bin GO_BIN go
resolve_bin PNPM_BIN pnpm
if [ -z "${NODE_BIN:-}" ]; then
  NODE_BIN="$(command -v node 2>/dev/null || true)"
  [ -n "$NODE_BIN" ] && [ -x "$NODE_BIN" ] || NODE_BIN="/opt/homebrew/bin/node"
fi
[ -x "$NODE_BIN" ] || die "找不到 node，可用 NODE_BIN 指定"
check_node_major

MODULE="$("$GO_BIN" list -m 2>/dev/null || echo github.com/Felix2yu/chuanyan)"
VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo unknown)}"
BUILD_TIME="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
LDFLAGS="-s -w -X ${MODULE}/internal/buildinfo.Version=${VERSION} -X ${MODULE}/internal/buildinfo.Commit=${COMMIT} -X ${MODULE}/internal/buildinfo.BuildTime=${BUILD_TIME}"

step "[1/3] 构建前端"
if [ ! -d web/node_modules ]; then
  (cd web && "$PNPM_BIN" install --frozen-lockfile)
fi
(cd web && "$PNPM_BIN" run build)
stage_only

step "[2/3] 编译 Go 二进制"
mkdir -p bin
CGO_ENABLED=0 "$GO_BIN" build -trimpath -ldflags "$LDFLAGS" -o bin/chuanyan ./cmd/chuanyan

step "[3/3] 完成"
printf '产物：%s（%s）\n' bin/chuanyan "$(du -h bin/chuanyan | cut -f1)"
