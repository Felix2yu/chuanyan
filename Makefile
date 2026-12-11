SHELL := /bin/bash

APP  := chuanyan
BIN  := bin/$(APP)
MAIN := ./cmd/$(APP)

GO   ?= go
PNPM ?= pnpm

.PHONY: build web dev run test web-deps lint lint-strict fmt docker clean scan

# build 是唯一构建实现 scripts/build.sh 的薄封装：前端 → embed 暂存 → go build。
build:
	./scripts/build.sh

# 前端单独构建（调试前端时用，不产出二进制）
web:
	cd web && $(PNPM) install --frozen-lockfile
	cd web && $(PNPM) run build

# 后端热启动；前端请另开终端：cd web && pnpm dev（见 README「开发」）
dev:
	$(GO) run $(MAIN) serve

run: build
	$(BIN) serve

# 干净 clone 上也能跑：.gitkeep 保证 embed 目录非空，依赖缺失时才安装。
test: web-deps
	$(GO) test ./...
	cd web && $(PNPM) run typecheck

web-deps:
	@test -d web/node_modules || (cd web && $(PNPM) install --frozen-lockfile)

# 只读检查，必须能绿。gofmt -l 有输出即视为未格式化。
lint:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then \
		printf '以下文件未格式化（make fmt 修复）：\n%s\n' "$$out"; exit 1; fi
	$(GO) vet ./...
	cd web && $(PNPM) run typecheck

# 收敛用：存量告警清零前不并入 lint，未安装时跳过（见 docs/makefile.md）
lint-strict: lint
	@if command -v golangci-lint >/dev/null 2>&1; then golangci-lint run; \
		else echo "  （未安装 golangci-lint，跳过）"; fi

# 写盘的是 fmt，只读的是 lint。
fmt:
	$(GO) fmt ./...

# 装配式镜像依赖先有 bin/，顺序不能反。
docker: build
	docker build -t $(APP):dev .

clean:
	rm -rf bin web/dist
	find internal/web/dist -mindepth 1 ! -name '.gitkeep' -delete

scan: build
	$(BIN) scan
