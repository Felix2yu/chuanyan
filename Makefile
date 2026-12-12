GO ?= go
PNPM ?= pnpm
# VERSION / COMMIT / BUILD_TIME 的注入统一由 scripts/build.sh 处理。

.PHONY: all dev web web-deps build test vet lint fmt docker interop hub-e2e clean

all: build

web-deps:
	$(PNPM) --dir web install --frozen-lockfile

web: web-deps
	$(PNPM) --dir web build

build:
	./scripts/build.sh

dev:
	$(GO) run ./cmd/chuanyan

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

lint: vet
	@test -z "$$(gofmt -l cmd internal)" || { echo "gofmt 未格式化：$$(gofmt -l cmd internal)"; exit 1; }
	@if command -v golangci-lint >/dev/null 2>&1; then golangci-lint run; else echo "  （golangci-lint 未安装，跳过）"; fi

fmt:
	gofmt -l -w .

docker: build
	docker build -t chuanyan:dev .

interop:
	./interop/run.sh

hub-e2e:
	./scripts/hub-e2e.sh

clean:
	rm -rf bin web/node_modules
	find internal/static/dist -mindepth 1 -delete
	mkdir -p internal/static/dist
	touch internal/static/dist/.gitkeep
