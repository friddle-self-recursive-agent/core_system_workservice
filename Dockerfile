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
RUN npm run build && test -f dist/console.js

FROM docker.io/library/golang:1.26-bookworm AS build
WORKDIR /src
ENV GOPROXY=https://proxy.golang.org,direct
ENV GOTOOLCHAIN=local
# #248 附带：CI 构建注入版本/commit/构建时间——新实例 /v1/version 不再回「版本未注入」。
ARG BUILD_VERSION=""
ARG BUILD_COMMIT="unknown"
ARG BUILD_TIME="unknown"
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates && rm -rf /var/lib/apt/lists/*
COPY . .
RUN set -eux; \
    if [ ! -d .deps/connectops-gh ]; then \
      git clone --depth 1 https://github.com/friddle-self-recursive-agent/connectops-gh .deps/connectops-gh; \
    fi; \
    sed -i 's#=> ../connectops-gh#=> ./.deps/connectops-gh#' go.mod; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath \
      -ldflags "-s -w -X main.buildVersion=${BUILD_VERSION} -X main.buildCommit=${BUILD_COMMIT} -X main.buildTime=${BUILD_TIME}" \
      -o /out/cored ./cmd/cored; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath \
      -o /out/connector-install ./cmd/connector-install

FROM docker.io/library/golang:1.26-bookworm AS ldap-cli
# stand-user-system#3 / #346：第三方 connectops[ldap] 不在官方镜像中——默认打进我方镜像
# 并落同构产物目录（bin/ldap-cli + version.json + install-trace.json）；独立阶段构建不触碰主 go.mod。
WORKDIR /sus
RUN set -eux; \
    git clone --depth 1 https://github.com/friddle-self-recursive-agent/stand-user-system .; \
    CGO_ENABLED=0 go build -buildvcs=false -trimpath -o /out/ldap-cli ./cmd/ldap-cli; \
    VER="git-$(git rev-parse --short HEAD)"; \
    SHA="$(sha256sum /out/ldap-cli | awk '{print $1}')"; \
    AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"; \
    GOARCH="$(go env GOARCH)"; \
    mkdir -p /out/connectors/connectops-ldap/bin; \
    cp /out/ldap-cli /out/connectors/connectops-ldap/bin/ldap-cli; \
    chmod 0755 /out/connectors/connectops-ldap/bin/ldap-cli; \
    printf '{"name":"connectops-ldap","repo":"github.com/friddle-self-recursive-agent/stand-user-system","source":"third-party","binary":"ldap-cli","binaryPath":"/opt/cored/connectors/connectops-ldap/bin/ldap-cli","version":"%s","sha256":"%s","os":"linux","arch":"%s","whichPath":"bundled-image","installedAt":"%s"}\n' "$VER" "$SHA" "$GOARCH" "$AT" > /out/connectors/connectops-ldap/version.json; \
    printf '{"connector":"connectops-ldap","repo":"github.com/friddle-self-recursive-agent/stand-user-system","source":"third-party","whichPath":"bundled-image","version":"%s","checksum":"sha256:%s","checksumOk":true,"artifactDir":"/opt/cored/connectors/connectops-ldap","binaryPath":"/opt/cored/connectors/connectops-ldap/bin/ldap-cli","versionFile":"/opt/cored/connectors/connectops-ldap/version.json","traceFile":"/opt/cored/connectors/connectops-ldap/install-trace.json","at":"%s"}\n' "$VER" "$SHA" "$AT" > /out/connectors/connectops-ldap/install-trace.json

FROM docker.io/library/debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates nodejs npm ldap-utils && rm -rf /var/lib/apt/lists/* && useradd -m -u 10001 cored
# #243/#346：自装模板用命名卷 /data/{docs,ops,scheme}；/data/connectors 供运行期双路安装落盘；
# /opt/cored/connectors 含默认 connectors 清单（含 third-party connectops-ldap）与预装同构产物。
RUN mkdir -p /data/docs /data/ops /data/scheme /data/connectors /opt/cored/connectors && chown -R cored:cored /data
COPY --from=build /out/cored /usr/local/bin/cored
COPY --from=build /out/connector-install /usr/local/bin/connector-install
COPY --from=ldap-cli /out/ldap-cli /usr/local/bin/ldap-cli
COPY --from=ldap-cli /out/connectors/connectops-ldap /opt/cored/connectors/connectops-ldap
COPY internal/install/connectors.yaml /opt/cored/connectors/manifest.yaml
COPY --from=web /web/dist /opt/cored/web/dist
ENV CORED_WEB_DIST=/opt/cored/web/dist
ENV CORED_CONNECTORS_DIR=/opt/cored/connectors
VOLUME ["/data/docs", "/data/ops", "/data/scheme"]
USER cored
EXPOSE 36711
ENTRYPOINT ["/usr/local/bin/cored"]
CMD ["--docs", "/data/docs", "--docs-backend", "sqlite", "--docs-db", "/data/ops/docs.db", "--ops-db", "/data/ops/ops.db", "--allow-apply", "--metrics-source", "--secrets-db", "/data/ops/secrets.db", "--scheme", "/data/scheme/scheme.yaml"]
