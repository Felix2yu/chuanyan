SHELL := /bin/bash

PNPM ?= pnpm
GO ?= go

.PHONY: web build run dev test scan clean

web:
	cd web && $(PNPM) install --frozen-lockfile
	cd web && $(PNPM) build

build: web
	$(GO) build -o bin/chuanyan .

run: build
	./bin/chuanyan serve

dev:
	cd web && $(PNPM) dev

test:
	$(GO) test ./...
	cd web && $(PNPM) typecheck

scan:
	./bin/chuanyan scan

clean:
	rm -rf bin
