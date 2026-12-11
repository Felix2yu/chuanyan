# 传言单二进制镜像：前端构建 -> Go 编译 -> 最小运行镜像。
# 前端产物会写入 internal/static/dist 并由 go:embed 打包进二进制。

FROM node:22-alpine AS web
ARG NPM_REGISTRY=https://registry.npmjs.org
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN npm config set registry "${NPM_REGISTRY}" \
    && npm install -g pnpm@latest \
    && pnpm install --frozen-lockfile --registry "${NPM_REGISTRY}"
COPY web/ ./
RUN pnpm build

FROM golang:1.27-alpine AS build
# 模块代理可按网络环境覆盖，例如 https://goproxy.cn,direct。
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY}
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/static/dist ./internal/static/dist
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w \
      -X github.com/Felix2yu/chuanyan/internal/buildinfo.Version=${VERSION} \
      -X github.com/Felix2yu/chuanyan/internal/buildinfo.Commit=${COMMIT} \
      -X github.com/Felix2yu/chuanyan/internal/buildinfo.BuildTime=${BUILD_TIME}" \
    -o /out/chuanyan ./cmd/chuanyan

FROM alpine:3.22
RUN apk add --no-cache ca-certificates wget \
    && addgroup -S -g 10001 chuanyan \
    && adduser -S -u 10001 -G chuanyan chuanyan \
    && mkdir -p /data \
    && chown chuanyan:chuanyan /data

COPY --from=build /out/chuanyan /usr/local/bin/chuanyan

# 数据目录必须挂载为卷：数据库、附件与 secret.key 都在这里。
VOLUME ["/data"]
ENV CHUANYAN_ADDR=0.0.0.0:8090 \
    CHUANYAN_DATA_DIR=/data

USER 10001:10001
EXPOSE 8090
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8090/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/chuanyan"]
