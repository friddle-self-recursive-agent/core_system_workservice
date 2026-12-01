FROM docker.io/library/golang:1.26-bookworm AS build
WORKDIR /src
ENV GOPROXY=https://proxy.golang.org,direct
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates && rm -rf /var/lib/apt/lists/*
COPY . .
RUN mkdir -p /src/dep && git clone --depth 1 https://github.com/friddle-self-recursive-agent/connectops-gh /src/dep/connectops-gh \
 && sed -i "s#=> ../connectops-gh#=> ./dep/connectops-gh#" go.mod \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/cored ./cmd/cored

FROM docker.io/library/debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends git ca-certificates nodejs npm && rm -rf /var/lib/apt/lists/* && useradd -m -u 10001 cored
COPY --from=build /out/cored /usr/local/bin/cored
VOLUME ["/data/docs", "/data/ops", "/data/scheme"]
USER cored
EXPOSE 36711
ENTRYPOINT ["/usr/local/bin/cored"]
CMD ["--docs", "/data/docs", "--docs-backend", "sqlite", "--docs-db", "/data/ops/docs.db", "--ops-db", "/data/ops/ops.db", "--allow-apply", "--metrics-source", "--secrets-db", "/data/ops/secrets.db", "--scheme", "/data/scheme/scheme.yaml"]
