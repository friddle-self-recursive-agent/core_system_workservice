# CoredBridge 接入指南

CoredBridge 把外部客户端连接到当前实例。Go 接口 `CoredBridge` 定义 `Name()` 和 `Run(ctx)`，`Serve` 统一处理取消和故障退出。三种实现各自管理连接与身份。

| 实现 | 入口 | 调用路径 |
| --- | --- | --- |
| MCPBridge | `coredbridge mcp` | 本机 stdio 发现远端工具并逐次调用。标准输出仅含协议帧。 |
| CLIBridge | `coredbridge tools`、`coredbridge call` | 使用同一个 MCP 工具目录，输出 JSON，失败写 stderr 并以非零状态退出。 |
| [ChatBridge](chatbridge-feishu.md) | 可选的飞书长连接 | 核对租户、发送人、角色和审批，经 SessionChat 执行。保留每个绑定的去重和回执账本。 |

## 开启服务

在有身份验证的实例上设置环境变量 `CORED_MCP_ENABLED=1` 并重启。服务使用原 cored 监听地址的 `/v1/mcp`，支持 [Streamable HTTP](https://github.com/modelcontextprotocol/go-sdk/blob/main/docs/protocol.md) 的无状态 JSON 响应模式。每次 POST 都需认证。未开启时保留原有路由行为。未启用认证时拒绝接入。GET 与 DELETE 不提供会话或独立事件流。

只需本机访问时，使用已有 SSH 隧道或在已选择正确上下文的终端执行以下命令。保留回环绑定。不要把本地转发端口暴露到公网。

```sh
kubectl --namespace "$NAMESPACE" port-forward --address 127.0.0.1 service/cored 36711:36711
```

## CLI

在源码目录执行 `go build -o coredbridge ./cmd/coredbridge`。容器内安装路径为 `/usr/local/bin/coredbridge`。通过受管运行环境注入 `CORED_TOKEN`，或从专用管道读取账户口令。切勿把凭据放在 URL、命令行、工具入参和仓库配置中。HTTP 明文连接仅接受回环地址。客户端拒绝跳转。

```sh
export CORED_ADDR=http://127.0.0.1:36711
./coredbridge tools
./coredbridge call cored_version
./coredbridge call design_list '{"q":"architecture","limit":5}'
./coredbridge call design_get '{"repo":"example","path":"systems/demo/docs/design.md"}'
./coredbridge call chat_list '{"limit":5}'
./coredbridge call chat_get '{"id":"sc-example","since":0}'
./coredbridge call run_trace '{"run":42}'
```

口令从描述符读取至 EOF，登录态只保留在进程内，退出时尝试注销。可以在不使用标准输入传参的 CLI 命令中指定描述符 0。MCP stdio 和 `call NAME -` 需要独立的描述符。

```sh
read_password_from_store | ./coredbridge --login-user "$ACCOUNT" --password-fd 0 call cored_me
```

其中 `read_password_from_store` 由实例替换为其凭据管理器命令。MCP 客户端也可将程序设为 `coredbridge`，参数设为 `["mcp"]`，在进程环境注入服务地址和认证令牌。已有 Streamable HTTP 客户端可以直接连接服务并提供 Bearer 请求头。

## 工具与回读

- `cored_version` 和 `cored_me` 分别核对服务版本、当前主体。只有获准的调用者才能得到业务数据。
- `chat_list` 和 `design_list` 默认每页 25 条，范围 1 至 100。续页沿用原查询条件，传入 `cursor`。文档查询支持 `repo`。
- `chat_create` 需要 `scope`，可传 `agentRef`。向会话发消息用 `chat_send`，需要 `id`、`text` 和稳定的 `requestId`。异步受理后用 `chat_get` 回读事件。已触发工作流时用 `run_trace` 核对结果。
- `design_get` 读取仓内 Markdown，路径按仓库根目录填写。提交前先用 `design_apply` 预检。参数可从 `@change.json` 或标准输入 `-` 读取。新建时 `baseSha` 为空串，更新时使用所读文件的 SHA。只有设置 `commit: true` 才提交。遇到 409 时先重读、合并差异，再预检。对已确认的提交，用 `design_get` 核对内容和版本。

```json
{
  "repo": "example",
  "path": "systems/demo/docs/note.md",
  "baseSha": "",
  "content": "# Example\n",
  "reasonRef": "chat:sc-example",
  "commit": false
}
```

工具只构造已声明的请求。禁止指定任意 URL、主体和请求头。服务端重新执行目标接口的权限、可见性、审计和版本检查。请求体上限 4 MiB，工具响应上限 8 MiB。业务接口仍有各自的限制。超出范围时缩小输入、用分页或会话序号续读。发生超时先回查实际结果，不自动重放写请求。

## 验证与关闭

运行 `go test ./internal/coredbridge ./cmd/coredbridge ./internal/chatbridge ./internal/apiserver ./internal/sessionchat`。另用目标实例的授权客户端核验版本、主体、文档和会话。未认证请求应得到 401，禁止的跨站请求应得到 403。移除开关并重启即可关闭 MCP。飞书监听独立启用，未配置的实例不连接飞书。
