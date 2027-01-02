# syntax=docker/dockerfile:1
# cored 镜像：静态二进制 + Debian bookworm-slim 运行面（nodejs/npm 供 console 侧脚本用）。
#
# 2026-12-02 修复（CI run 46818369827 实证）：原 Dockerfile 在 golang 构建阶段里 `cd web &&
# npm ci && npm run build`，而 golang:1.26-bookworm 里没有 npm → `/bin/sh: 1: npm: not found`，
# build-image 红、镜像推不出去。改为独立 node 阶段构建 web/dist，最终镜像只拷产物。
#
# 依赖 connectops-gh：主仓 go.mod 以 `replace ... => ../connectops-gh` 挂同级目录。
# 镜像构建统一落到 `.deps/connectops-gh`：CI 在构建前预拉（见 .github/workflows/build-image.yml），
# 本地 `docker build .` 未预拉时由下面的 RUN 兜底克隆（该仓为 public，无需凭据）。
FROM docker.io/library/node:22-bookworm-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
ARG BUILD_COMMIT=""
ARG BUILD_TIME=""
ARG CC_TICKET_LOOP_URL=""
RUN CC_TICKET_LOOP_URL="$CC_TICKET_LOOP_URL" CC_BUILD_COMMIT="$BUILD_COMMIT" CC_BUILD_TIME="$BUILD_TIME" npm run build && test -f dist/console.js

FROM docker.io/library/golang:1.26-bookworm AS build
WORKDIR /src
ENV GOPROXY=https://proxy.golang.org,direct
ENV GOTOOLCHAIN=local
# #248 附带：CI 构建注入版本/commit/构建时间——新实例 /v1/version 不再回「版本未注入」。
ARG BUILD_VERSION=""
ARG BUILD_COMMIT="unknown"
ARG BUILD_TIME="unknown"
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates make && rm -rf /var/lib/apt/lists/*
COPY . .
RUN set -eux; \
    if [ ! -d .deps/connectops-gh ]; then \
      git clone --depth 1 https://github.com/friddle-self-recursive-agent/connectops-gh .deps/connectops-gh; \
    fi; \
    sed -i 's#=> ../connectops-gh#=> ./.deps/connectops-gh#' go.mod; \
    CGO_ENABLED=0 make deploy-check; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath \
      -ldflags "-s -w -X main.buildVersion=${BUILD_VERSION} -X main.buildCommit=${BUILD_COMMIT} -X main.buildTime=${BUILD_TIME}" \
      -o /out/cored ./cmd/cored; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-s -w -X main.cliVersion=${BUILD_VERSION:-dev}" -o /out/corectl ./cmd/corectl; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/coredbridge ./cmd/coredbridge; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/nodeexecute-ops ./cmd/nodeexecute-ops

FROM docker.io/library/golang:1.26-bookworm AS ldap-cli
# stand-user-system#3：部署侧实时 LDAP bind 的 cli 信封薄壳（public 仓，depth 1），
# 独立阶段构建——不触碰主构建的 go.mod（主构建仍只依赖 connectops-gh）。
WORKDIR /sus
ARG LDAP_CLI_COMMIT=d2b4008c2c1400b1a9e83486a4342583f6e8bf8f
RUN git init . \
  && git fetch --depth 1 https://github.com/friddle-self-recursive-agent/stand-user-system "$LDAP_CLI_COMMIT" \
  && git checkout --detach FETCH_HEAD \
  && test "$(git rev-parse HEAD)" = "$LDAP_CLI_COMMIT" \
  && CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/ldap-cli ./cmd/ldap-cli

FROM docker.io/library/golang:1.26-bookworm AS chrome-ops
# The standalone CLI talks to an existing browser service. No Docker daemon
# or browser service is started by the console.
WORKDIR /chrome-ops
ARG CHROME_OPS_COMMIT=bafb214509ceab08fb6ce7ebe86d5a657770bc92
RUN git init . \
  && git fetch --depth 1 https://github.com/friddle/chrome-driverless "$CHROME_OPS_COMMIT" \
  && git checkout --detach FETCH_HEAD \
  && test "$(git rev-parse HEAD)" = "$CHROME_OPS_COMMIT" \
  && CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/chrome-driverless-ops ./cmd/chrome-driverless-ops

FROM docker.io/library/python:3.11-slim-bookworm AS monitor-tools
COPY connectors/monitor/requirements.txt /tmp/monitor-tools.txt
RUN pip install --no-cache-dir --only-binary=:all: --target /opt/cored/ansible -r /tmp/monitor-tools.txt

FROM docker.io/library/debian:bookworm-slim
COPY --from=monitor-tools /opt/cored/ansible /opt/cored/ansible
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates python3-minimal nodejs npm ldap-utils openssh-client chromium fonts-noto-cjk && rm -rf /var/lib/apt/lists/* && useradd -m -u 10001 cored
# #243：自装模板用命名卷 /data/{docs,ops,scheme}；空卷从镜像目录继承属主，
# 这里先把目录 chown 给运行用户，clean machine 上页面装完 cored 才能写库/写 scheme。
RUN mkdir -p /data/docs /data/ops /data/scheme && chown -R cored:cored /data
COPY --from=build /out/cored /usr/local/bin/cored
COPY --from=build /out/corectl /usr/local/bin/corectl
COPY --from=build /out/coredbridge /usr/local/bin/coredbridge
COPY --from=build /out/nodeexecute-ops /usr/local/bin/nodeexecute-ops
COPY --from=chrome-ops /out/chrome-driverless-ops /usr/local/bin/chrome-driverless-ops
COPY --from=ldap-cli /out/ldap-cli /usr/local/bin/ldap-cli
COPY --chmod=0755 connectors/ikuai/ikuai.py /usr/local/bin/connectops-ikuai
COPY connectors/projecttask/delivery.py /opt/cored/projecttask/delivery.py
COPY --from=web /web/dist /opt/cored/web/dist
ENV CORED_WEB_DIST=/opt/cored/web/dist
VOLUME ["/data/docs", "/data/ops", "/data/scheme"]
USER cored
EXPOSE 36711
ENTRYPOINT ["/usr/local/bin/cored"]
CMD ["--docs", "/data/docs", "--docs-backend", "sqlite", "--docs-db", "/data/ops/docs.db", "--ops-db", "/data/ops/ops.db", "--allow-apply", "--metrics-source", "--secrets-db", "/data/ops/secrets.db", "--scheme", "/data/scheme/scheme.yaml"]
