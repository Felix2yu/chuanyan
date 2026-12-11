GO ?= go
PNPM ?= pnpm
# VERSION / COMMIT / BUILD_TIME 的注入统一由 scripts/build.sh 处理。

.PHONY: all dev web web-deps build test vet fmt interop clean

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

fmt:
	gofmt -l -w .

interop:
	./interop/run.sh

clean:
	rm -rf bin web/node_modules
	find internal/static/dist -mindepth 1 -delete
	mkdir -p internal/static/dist
	touch internal/static/dist/.keep
