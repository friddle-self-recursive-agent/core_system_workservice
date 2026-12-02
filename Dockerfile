# syntax=docker/dockerfile:1
# cored 镜像：静态二进制 + Debian bookworm-slim 运行面（nodejs/npm 供 console 侧脚本用）。
#
# 依赖 connectops-gh：主仓 go.mod 以 `replace ... => ../connectops-gh` 挂同级目录。
# 镜像构建统一落到 `.deps/connectops-gh`：CI 在构建前预拉（见 .github/workflows/build-image.yml），
# 本地 `docker build .` 未预拉时由下面的 RUN 兜底克隆（该仓为 public，无需凭据）。
FROM docker.io/library/golang:1.26-bookworm AS build
WORKDIR /src
ENV GOPROXY=https://proxy.golang.org,direct
ENV GOTOOLCHAIN=local
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates && rm -rf /var/lib/apt/lists/*
COPY . .
RUN set -eux; \
    if [ ! -d .deps/connectops-gh ]; then \
      git clone --depth 1 https://github.com/friddle-self-recursive-agent/connectops-gh .deps/connectops-gh; \
    fi; \
    sed -i 's#=> ../connectops-gh#=> ./.deps/connectops-gh#' go.mod; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-s -w" -o /out/cored ./cmd/cored; \
    cd web && npm ci --no-audit --no-fund && npm run build && cp -r dist /out/web-dist

FROM docker.io/library/debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates nodejs npm && rm -rf /var/lib/apt/lists/* && useradd -m -u 10001 cored
COPY --from=build /out/cored /usr/local/bin/cored
# console 静态产物（/console 与 /static/console.{js,css}）：镜像必须自带 dist，
# 否则页面 404——issue #221 部署实证。
COPY --from=build /out/web-dist /opt/cored/web/dist
ENV CORED_WEB_DIST=/opt/cored/web/dist
VOLUME ["/data/docs", "/data/ops", "/data/scheme"]
USER cored
EXPOSE 36711
ENTRYPOINT ["/usr/local/bin/cored"]
CMD ["--docs", "/data/docs", "--docs-backend", "sqlite", "--docs-db", "/data/ops/docs.db", "--ops-db", "/data/ops/ops.db", "--allow-apply", "--metrics-source", "--secrets-db", "/data/ops/secrets.db", "--scheme", "/data/scheme/scheme.yaml"]
