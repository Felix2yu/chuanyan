# 「传言」运行时镜像：二进制由 CI 预编译并下载到 bin/ 后拼装。
#
# 编译期依赖（node_modules、Go 工具链）全部留在 CI，不进镜像。
# 前端产物已通过 go:embed 内嵌进二进制，镜像里不再有 web 目录。
#
# 基镜 ghcr.io/felix2yu/base:alpine-3.24 已提供 ca-certificates、tzdata、su-exec
# 与 PUID/PGID 降权入口（ENTRYPOINT /usr/local/bin/docker-entrypoint.sh）：
# 因此这里不再 apk add，也不再自带 scripts/docker-entrypoint.sh。
# 契约见 Felix2yu/.github/docs/docker.md。

FROM ghcr.io/felix2yu/base:alpine-3.24

WORKDIR /app

# APP_DATA_DIR 是基镜降权入口的 chown 目标，CHUANYAN_DATA_DIR 是应用自己读的。
# 两个都必须写：只写后者时基镜会去 chown 默认的 /data（本镜像里不存在），
# 绑定挂载的卷保持 root 属主，降权后的进程写不进去、容器起动即退出。
ENV APP_DATA_DIR=/app/data \
    CHUANYAN_DATA_DIR=/app/data \
    CHUANYAN_LISTEN=:8787

COPY --chmod=755 bin/chuanyan /app/chuanyan

RUN mkdir -p /app/data
VOLUME ["/app/data"]

EXPOSE 8787

# 探活走 /v1/health：该接口免鉴权，配置令牌后也不会被 401 挡住
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O- http://127.0.0.1:8787/v1/health >/dev/null || exit 1

# ENTRYPOINT 由基镜提供（PUID/PGID 降权后 exec 本命令），这里只给服务命令
CMD ["/app/chuanyan", "serve"]
