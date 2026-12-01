# cored 生产镜像（多阶段：build 层=toolchain，runtime 层=distroless-ish debian-slim + ca-certificates）
FROM golang:1.26-bookworm AS build
WORKDIR /src
ENV GOPROXY=https://goproxy.cn,direct
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates && rm -rf /var/lib/apt/lists/*
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.buildVersion=v0.0.1" -o /out/cored ./cmd/cored

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates nodejs npm && rm -rf /var/lib/apt/lists/* \
 && useradd -m -u 10001 cored
COPY --from=build /out/cored /usr/local/bin/cored
# scheme/文档面挂载点（部署侧 volume）
VOLUME ["/data/docs", "/data/ops", "/data/scheme"]
USER cored
EXPOSE 36711
ENTRYPOINT ["/usr/local/bin/cored"]
CMD ["--docs", "/data/docs", "--docs-backend", "sqlite", "--docs-db", "/data/ops/docs.db", \
     "--ops-db", "/data/ops/ops.db", "--allow-apply", "--metrics-source", \
     "--secrets-db", "/data/ops/secrets.db", \
     "--scheme", "/data/scheme/scheme.yaml"]
