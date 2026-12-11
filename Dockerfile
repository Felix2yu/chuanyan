# 传言装配式单二进制镜像。
# 构建前必须先执行 scripts/build.sh 产出 bin/chuanyan（make docker 已含此依赖）；
# 镜像内不含 Node / Go 工具链，前端已由 go:embed 打进二进制。
FROM ghcr.io/felix2yu/base:alpine-3.24

WORKDIR /app

# 基镜入口会把 APP_DATA_DIR 下的目录 chown 给 PUID/PGID，再 exec 降权运行。
# 应用自身的数据目录变量必须与之一致，否则挂载卷保持 root 属主、降权后写不进去。
ENV APP_DATA_DIR=/app/data \
    CHUANYAN_ADDR=0.0.0.0:8090 \
    CHUANYAN_DATA_DIR=/app/data

COPY --chmod=755 bin/chuanyan /app/chuanyan

# 数据目录必须挂载为卷：数据库、附件与 secret.key 都在这里。
VOLUME ["/app/data"]
EXPOSE 8090

# /healthz 免鉴权；start-period 覆盖首次启动建库与迁移。
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8090/healthz || exit 1

# ENTRYPOINT 由公共基镜提供（PUID/PGID 降权后 exec），这里只给应用命令。
CMD ["/app/chuanyan"]
