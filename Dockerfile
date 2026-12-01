# cored 生产镜像（多阶段）。#218 构建期依赖：connectops-gh（go.mod replace ../connectops-gh——
# GH runner 无兄弟目录，构建时 clone 同 owner 仓（GH_TOKEN=actions GITHUB_TOKEN 注入 git 凭据）。
FROM golang:1.26-bookworm AS build
WORKDIR /src
ARG GITHUB_TOKEN
ENV GOPROXY=https://proxy.golang.org,direct \
    GIT_CONFIG_COUNT=1 \
    GIT_CONFIG_KEY_0=url.https://x-access-token:${GITHUB_TOKEN}@github.com/.insteadOf=https://github.com/
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates && rm -rf /var/lib/apt/lists/*
COPY go.mod go.sum ./
COPY . .
RUN mkdir -p /src/dep && git clone --depth 1 https://github.com/friddle-self-recursive-agent/connectops-gh /src/dep/connectops-gh \
 && sed -i 's#=> ../connectops-gh#=> ./dep/connectops-gh#' go.mod \
 && go mod download \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/cored ./cmd/cored

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates nodejs npm && rm -rf /var/lib/apt/lists/* \
 && useradd -m -u 10001 cored
COPY --from=build /out/cored /usr/local/bin/cored
VOLUME ["/data/docs", "/data/ops", "/data/scheme"]
USER cored
EXPOSE 36711
ENTRYPOINT ["/usr/local/bin/cored"]
CMD ["--docs", "/data/docs", "--docs-backend", "sqlite", "--docs-db", "/data/ops/docs.db", \
     "--ops-db", "/data/ops/ops.db", "--allow-apply", "--metrics-source", \
     "--secrets-db", "/data/ops/secrets.db", \
     "--scheme", "/data/scheme/scheme.yaml"]
