# 模型 Provider 与 ConnectOps

首次初始化只登记 DSH 和 DeepSeek。DSH 是默认执行 Agent，DeepSeek 是可选对话模型服务。二者都需要有权限的账号。内置声明不含账号、执行机或密钥，也不会下载其他连接器。

## 选择模型

管理员打开「系统设置 → 模型」，选择一个 Provider。页面只为当前账号读取一次目录，并提供手动刷新。选择模型后可先查看 Scheme，确认后点保存。刷新目录不会写回配置。旧数据的 `models` 数组、分档映射、`modelTiers` 和 `defaultModel` 均可用于离线显示。

「Provider → 添加 Provider」可选择已登记的连接器。为每个账号分别设置 `auth.secret.source` 和需要的 API 根地址。只填 `secret:` 引用。CLI 文件授权使用对应的 JSON 凭据，不能代用对话模型的 API Key。使用 OpenCode 文件授权时，连接器的 `agentAuthScheme` 和 Provider 的 `auth.scheme` 都要改成 `opencode-auth-file`。

Codex 默认用登录文件。改用 API Key 时，把连接器的 `agentAuthScheme` 和 Provider 的 `auth.scheme` 都改成 `bearer`，并填写提供 Responses API 的 HTTPS 根地址。每个会话在容器内为该账号生成独立的模型服务配置，密钥只发往这个地址，不写登录文件，也不进入登录来源。一个 Codex 连接器同一时间只使用一种授权方式；API Key 账号与其他 bearer 账号一样可以登记进工作流开发账号池。

| 选择 | 授权 | 发现方式 |
| --- | --- | --- |
| DSH | bearer | 绑定的兼容模型服务的 HTTPS 模型目录 |
| DeepSeek | bearer | HTTPS API 根地址下的 `/models` |
| GLM | bearer | 按账号填写兼容 API 根地址，读取 `/models` |
| Magpie | bearer | 复用 connectops-magpie 网关的 `/v1/models`，不使用指标面密钥 |
| OpenCode | bearer 或 opencode-auth-file | 兼容 API 或原生 `opencode models` |
| Codex | codex-auth-file 或 bearer | app-server 的 `model/list`，或 HTTPS API 根地址下的 `/models` |
| Cursor | bearer | `agent --list-models` |

原生 CLI 可能返回本地目录。目录成功只说明读到了模型名，额度未确认时显示未知。需要验证推理时，已声明回显协议的连接器仍可单独点击「测试连接」，这一步会消耗 token。401/403 为授权问题，普通 429 为限流，402 或明确的余额错误才标记额度耗尽。输出长度错误不会据此修改账号余额状态。

## 工作流开发账号池

带 WorkScheme 的开发节点可以在执行 Agent 的 `spec.selections` 里声明 `purpose: model`。使用同一全局 Pool 和 Selector 的节点共享轮询顺序。每次实际调用前检查 Provider 当前修订的健康状态，未检查、过期、已禁用、异常或不符合标签的成员不参与。恢复为 `ok` 后随下次选择重新入池。所有成员均不可用时返回错误，不回退到默认账号，也不会重放已执行的命令。已开启的终端只能续接原账号。

```yaml
# Agent.spec 的模型部分。保留已有 runtime、remote 和 startup。
defaultProvider: Provider/global/model-a
providers: [Provider/global/model-b]
selections:
  - purpose: model
    pool: Pool/global/development
    selector: Selector/global/healthy
---
apiVersion: core/v1
kind: Pool
metadata: {scope: global, name: development}
spec:
  type: provider
  fallback: empty
  members:
    - {ref: Provider/global/model-a, weight: 1}
    - {ref: Provider/global/model-b, weight: 1}
---
apiVersion: core/v1
kind: Selector
metadata: {scope: global, name: healthy}
spec:
  target: provider
  filter: {healthyOnly: true}
  strategy: roundRobin
```

池内每个账号使用独立的 bearer Secret。Agent 的默认 Provider 与 `providers` 中的备用账号须完整覆盖池成员。专用执行器可用自己的 Provider 绑定，要求各账号的 Secret 引用、HTTPS 根地址、默认模型、归属系统（`config.system`）和信任级别与池内对应账号相同。执行器仍校验本地 ConnectorOps 及授权方式，账号池不接受工具凭据。工作方案固定 Pool、Selector、账号与执行器绑定的修订。健康变化不改变计划，配置变更须重新预览。

`GET /v1/model-providers` 返回 `modelPool: provider-health-v1` 时支持上述路由。先登记账号并完成连接测试，确认健康再启用。具备回显协议的连接器可针对单个成员复测。模型列表不改变健康状态。权重取自 Pool，游标在本进程内按池和选择器分别计数。预览、探测和终端续接不参与轮转。运行的模型快照按实际选择记账。

### 池成员状态巡检

真实调用只把失败的成员标为异常。额度窗口重置后，池不再向这个成员派发调用，它的观察就不会更新。巡检是池的通用能力：根 Scheme 的 `spec.runtime.pool.statusCheckInterval` 声明巡检周期，未声明或为 0 时不巡检，修改后下一轮生效，无需重启。每轮遍历全局 Pool 的成员，成员类型实现状态复查接口（`internal/poolstatus` 的 `Probe`，按成员 kind 注册）认领后才复查；没有注册实现的成员类型照旧只随真实调用更新观察：

- 已禁用的成员和管理员手动标记为异常的成员不复查，保留现状。
- 状态为 `ok` 的成员，观察超过 12 小时才复查一次，避免空闲池因观察过期整体失效。
- 其余成员距上次观察满 `healthPolicy.unhealthyAfter`（缺省 3m）后复查。

模型账号是当前已注册的成员类型，认领形态与模型池装配同一准入：独立 bearer 账号、HTTPS 根地址、已声明默认模型。复查向该 Provider 自己的 HTTPS 根地址发送一次最小推理请求，使用它的默认模型和 Secret，不接收调用方传入的路径、模型或提示词。成功记为 `model-confirmed`，失败按真实调用的同一规则记录原因。复查消耗该账号的少量额度。复查期间已有更新的回执时保留较新的观察。

网关要求会话或路由标识时，在 Provider 的 `config.probeHeaders` 声明复查附带的请求头，例如按会话路由的推理网关缺少标识会直接拒绝请求。值是明文字面量，不放密钥引用。认证、内容类型和连接控制相关的请求头（Authorization、Content-Type、Host、Cookie 等）不可声明，至多 8 项，值不超过 512 字节。声明无效时该成员跳过复查并留日志。真实执行由执行者的客户端决定请求头，不读取这个字段。

```yaml
# Provider 的 spec.config 片段。
config:
  baseUrl: https://gateway.example/v1
  defaultModel: flash
  probeHeaders: {x-session-id: status-check}
```

专用执行器用同 Secret 的本地绑定表示共享账号时，池内调用只刷新共享账号的观察，本地绑定停在入池前的最后一次记录。本地绑定只在管理员手动标记、仍在观察有效期内的失败上排除成员；共享账号在本地失败之后被巡检或其他执行者确认可用时，以更新的观察为准，尚未检查、已过期或更早的失败不排除。

```yaml
# 根 Scheme 的 spec.runtime 片段。
pool:
  statusCheckInterval: 10m
```

## 按需安装

使用与 cored 匹配的 corectl，按现有方式配置 CORED_ADDR 和授权。以下示例先查看计划，再登记声明。可替换为 opencode、codex、cursor、glm 或 magpie。命令不改已有同名对象，重复运行可补齐缺项。

```sh
corectl model-bootstrap magpie
corectl model-bootstrap magpie --execute
```

可选声明由本机 gh 从 GitHub 读取固定版本。Magpie 使用原有独立仓，需对应读取权限。其余可选声明取自 cored 仓，固定的 Git blob ID 在 `cmd/corectl/model_bootstrap.go`。执行只走现有 Apply 权限和审计。仅登记声明不会安装宿主程序、启动容器或写入登录凭据。已有连接器可先查看计划，再通过对象编辑更新 `ops`、`modelProvider` 和 `modelProtocol`，保留已有执行机与镜像绑定。

CLI 需要在指定执行机上安装匹配的 `connectops-agent` 和运行镜像。部署方式见 [Agent 运行说明](../connectors/agentcli/README.md)。Cursor 单独使用已审核、包含 Node 22、node 用户和 agent CLI 的 Linux 基础镜像。不要在镜像中打包凭据。

```sh
go build -o bin/connectops-agent ./cmd/connectops-agent
docker build -t connectops-agent-runtime:opencode-1.19.6-pi-1.10.0 connectors/agentcli
docker build -f connectors/agentcli/Dockerfile.cursor --build-arg CURSOR_BASE="$CURSOR_BASE" -t connectops-agent-runtime:cursor connectors/agentcli
```

节点的初始化 Agent 使用自己的 `startup.cliRef`、`startup.operation` 和 runtime，对照已登记的执行操作。歧义、缺少绑定或操作不匹配时停止初始化。依赖检查、授权决策和执行后复查不变。

## API 和维护

- 管理员请求 `GET /v1/model-providers` 查看内置或可安装的连接器、授权方式和模型参数。
- `GET /v1/provider-health/global/{name}` 只读本地观测和声明。管理员通过同路径 POST 提交 `{"action":"models","revision":7}`，其中版本来自 GET。此请求不接受 URL、命令、凭据、Agent、提示词或模型名。响应的 `modelOptions.discovery` 与推理观测 `observation` 分离。
- DSH 和 DeepSeek 的声明源在 `connectors/providers/` 下的两个子模块。更新 gitlink 后运行 `go generate ./internal/modelprovider` 并提交离线快照。源代码归档和普通克隆可直接编译。可选声明更新时同步更新 Git blob ID。

```sh
git submodule update --init -- connectors/providers/dsh connectors/providers/deepseek
go generate ./internal/modelprovider
go test ./internal/modelprovider ./cmd/corectl
node --test connectors/agentcli/models.test.mjs
```

## 对话共用工作流模型池

对话账号可在 Provider 的 `spec.config.modelRouting` 下显式声明模型选择。未配置时沿用原账号。示例使用一个已经绑定的账号，池内账号的授权引用、模型、接口地址和信任级别须与绑定一致。

```yaml
modelRouting:
  selections:
    - purpose: model
      pool: Alias/global/chat-models
      selector: Selector/global/healthy
```

Alias 指向全局 Provider 池。多个账号时在 `modelRouting.providers` 中列出额外允许的 Provider 引用。每轮会话在取凭据之前选择健康成员。对话继续使用本地绑定的凭据和请求头。别名无效、账号不匹配或池中没有健康成员时返回错误。
