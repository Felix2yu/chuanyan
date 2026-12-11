GO ?= go
PNPM ?= pnpm
BIN := bin/chuanyan
MODULE := $(shell $(GO) list -m)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X $(MODULE)/internal/buildinfo.Version=$(VERSION) \
	-X $(MODULE)/internal/buildinfo.Commit=$(COMMIT) \
	-X $(MODULE)/internal/buildinfo.BuildTime=$(BUILD_TIME)

.PHONY: all dev web web-deps build test vet fmt interop clean

all: build

web-deps:
	$(PNPM) --dir web install

web: web-deps
	$(PNPM) --dir web build

build: web
	mkdir -p bin
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/chuanyan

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
