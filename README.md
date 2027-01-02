# Fio（friddle-self-recursive-agent）· Core System 运行实现

[CoredBridge 接入指南](docs/coredbridge.md) · [飞书 ChatBridge](docs/chatbridge-feishu.md)

Fio 用有版本的文档描述系统应该怎样工作，用 Scheme 定义对象、引用和校验规则，用 Workflow 组织执行与复验。这个仓库实现控制面服务 `cored`、命令行 `corectl`、控制台、运行引擎和连接器接口。

假设要给每次发布增加一条要求，**审批通过后只能发布刚刚审过的源码**。设计文档说明约束，节点声明要交付的源码快照，迁移边把获批的快照交给发布节点。执行时还要核对派发与回执。下方的离线示例可以检查这条交接链。

[设计哲学](https://github.com/friddle-self-recursive-agent/core_system/blob/master/philosophy.md) · [概念索引](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/README.md) · [实例与方案](https://github.com/friddle-self-recursive-agent/core_system_instance/blob/main/README.md) · [代码索引](docs/code-index.md) · [运行边界](docs/runtime-boundary.md)

## 从哪一层开始改

| 仓库 | 负责回答 | 例子 |
| --- | --- | --- |
| [core_system](https://github.com/friddle-self-recursive-agent/core_system) | 为什么需要这一概念，它和相邻对象怎样分工 | [共享会话](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/sessionscheme.md) · [工作流](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/workflow.md) |
| [core_system_instance](https://github.com/friddle-self-recursive-agent/core_system_instance) | 选择哪些实际对象，如何组合、检查与复验 | [会话策略](https://github.com/friddle-self-recursive-agent/core_system_instance/blob/main/runtime/session-policy.md) · [流程迁移表](https://github.com/friddle-self-recursive-agent/core_system_instance/blob/main/runtime/workflow.md) |
| **core_system_workservice** | 哪些源定义生成类型，代码怎样读取并执行 | [生成规则](docs/scheme-generation.md) · [策略装配](internal/sessionpolicy/compose.go) · [运行引擎](internal/workflow/run.go) |

系统自身的设计也可以进入这条循环。[持续复验模板](internal/setup/builtins/workflow-design-loop.yaml) 检查已授权计划并记录启动或等待原因。它出厂时关闭。实例保存自己的定义、历史和执行结果。初始化只提供首版，模板变化需通过明确的差异和迁移进入已有实例。

## 本地构建与离线检查

需要 Go 1.26 或兼容工具链、Git 和 Make。[go.mod](go.mod) 将 connectops-gh 指向同级目录。以下命令在空的父目录下执行，检查流程无需启动服务或配置真实账号。

```sh
git clone https://github.com/friddle-self-recursive-agent/connectops-gh.git
git clone https://github.com/friddle-self-recursive-agent/core_system_workservice.git
cd core_system_workservice
make scheme-validate

D=internal/workflowcontract
go run ./cmd/corectl workflow check "$D" "$D/examples/nodes.yaml" "$D/examples/delivery.yaml"
```

`make scheme-validate` 检查生成物与源声明是否一致，并编译 cored、corectl、nodeexecute-ops。最后一条命令通过时显示 `strict-v1 OK`。它检查节点、端口、适配器和图结构，不会向外部服务发送发布请求。

### 沿一条迁移边看代码

下方摘自 [delivery.yaml](internal/workflowcontract/examples/delivery.yaml)。配套的 [nodes.yaml](internal/workflowcontract/examples/nodes.yaml) 定义各节点的输入和不同出口的产物。

```yaml
- {from: Preparing, on: advance, to: Developing, bind: {base: workspace}}
- {from: Developing, on: advance, to: AwaitingApproval, bind: {source: source}}
- {from: AwaitingApproval, on: ApprovalGranted, to: Publishing, bind: {source: source}}
- {from: AwaitingApproval, on: ApprovalRejected, to: Failed}
```

| 核对点 | 实际含义 | 代码 |
| --- | --- | --- |
| Preparing → Developing | `base: workspace` 表示下游 base 取本次上游 workspace | [交接校验](internal/workflowcontract/handoff.go) |
| Developing → AwaitingApproval | 已完成的会话还要有相符的判断、信号和输出 | [Agent 适配器](internal/workflowcontract/agent.go) |
| AwaitingApproval → Publishing | 核对审批者与当前输入摘要，获批后传递原产物 | [审批适配器](internal/workflowcontract/gate.go) |
| AwaitingApproval → Failed | 驳回走独立出口，不能沿批准路径继续 | [严格图](internal/workflowcontract/workflow.go) |

严格图通过 [NodeAdapter 与 Registry](internal/workflowcontract/adapter.go) 支持 gate、connectops、nodeExecute、agent、service、workflow 六类节点，每类有自己的文档、Scheme 和实现。它用于离线验证。运行中的流程使用内联节点，按[入口选择](internal/workflow/start_run.go)和实际迁移表推进。显式 bind 当前支持 connectops、nodeExecute 和使用 ConnectorOps 的 agent。

复用单个节点时，内联定义中的 `nodeRef` 指向固定版本的已有流程节点，例如 `Workflow/global/library#check` 配 `nodeRevision: 3`。通过检查后保存[展开快照](internal/workflow/node_ref.go)。要执行整条子流程，采用 workflow 单元并声明汇聚要求。

## 一次对话怎样变成工作

| 步骤 | 默认行为 | 从哪里看 |
| --- | --- | --- |
| 选择资料 | 对话和工作方案共用 SessionScheme/global/default，引用默认规则与 full 记忆 | [类型定义](scheme_define/session.yaml) · [策略解析](internal/sessionpolicy/compose.go) |
| 确定模式 | 默认允许 chat、chat-edit、chat-install-system、chat-system-control。普通对话已具备统一工具面；模式只改变界面与行为预设，旧名称自动映射。 | [单轮路由](internal/sessionchat/modeadapter.go) · [模式清单](docs/chat-modes/README.md) |
| 起草文档 | 默认先展示差异，正式提交时检查权限、版本和冲突 | [草稿](internal/draft/) · [Apply](internal/apply/apply.go) |
| 委派任务 | 任务回执关联运行，执行者按 AgentWorkScheme 交付结果 | [任务桥接](cmd/cored/chat_task_bridge.go) · [执行会话](internal/workflow/agent_session.go) |
| 复验 | 按本次派发、目标版本和证据判断，保留原始交互 | [验证回执](internal/workflow/connector_verification.go) · [归档](cmd/cored/session_raw_archive.go) |

已有 [ChatScheme](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/chatscheme.md) 和 [WorkScheme](https://github.com/friddle-self-recursive-agent/core_system/blob/master/concepts/workscheme.md) 按各自保存的引用解析。排查行为差异时看实际 Kind 和版本。会话 S1 至 S3 描述单次调用，工作流相位描述一次 Run 的进度，实例验收另看交付证据。

## 改动与验证

| 想改什么 | 从这些文件开始 | 如何验证 |
| --- | --- | --- |
| 增加类型或字段 | [根 Scheme](internal/setup/default_scheme.yaml)、[专用源定义](scheme_define/)、[生成器](cmd/schemegen/) | `make scheme` 后检查 `git diff -- schemelib`，再跑 `make scheme-test` |
| 修改会话策略 | [出厂对象](internal/sessionpolicy/defaults.yaml)、[策略校验](internal/sessionpolicy/policy.go) | `go test ./internal/sessionpolicy ./internal/sessionchat` |
| 扩展工作流 | [节点契约](internal/workflowcontract/README.md)、[内联执行](internal/workflow/) | `go test ./internal/workflowcontract ./internal/workflow`，覆盖成功、失败和重复回执 |
| 接入外部工具 | [调用接口](connectors/opsconnector.go)、[连接器配置](scheme_define/config.yaml) | 核对协议、权限、幂等和对应连接器测试 |
| 修改控制台 | [Web 源码](web/src/)、[构建脚本](web/package.json) | 在 web 下执行 `npm ci`、`npm test`、`npm run build` |
| 修改初始化内容 | [内置知识](internal/apiserver/builtin_docs/README.md)、[工作流模板](internal/setup/builtins/)、[初始化](cmd/cored/builtin.go) | 分别检查新建实例与已编辑对象重启后的结果 |

提交字段变更时一并提交声明、生成物、消费代码和对应测试。需要检查旧声明兼容性或为外部工具生成独立配置库时，见 [Scheme 生成与部署前检查](docs/scheme-generation.md)。使用跨仓测试时，按用例要求将设计仓放在同级 `core_design`，实例仓放在同级 `core_system_instance`。独立部署和 Provider 模块的版本可以用 `git ls-files --stage` 核对，模式 `160000` 表示 Git 子模块。

## 运行与排查

连接已授权的服务时，corectl 从 `--server`、`CORED_ADDR` 或本地地址文件寻找 cored。认证可以使用 `CORED_TOKEN`。下方前两条为查询，第三条把本地候选对象交给服务端做准入预检，使用时请替换文件名。

```sh
go run ./cmd/corectl report
go run ./cmd/corectl get Workflow --scope global
go run ./cmd/corectl apply -f candidate.yaml --dry-run
```

[架构](docs/architecture.md) · [启动验收](docs/setup-acceptance.md) · [认证](docs/auth-gate.md) · [模型 Provider](docs/model-providers.md) · [工作上下文](docs/work-context.md) · [开发约定](AGENTS.md)

<details>
<summary>审批信号与文档历史</summary>

`POST /v1/events` 中的 ApprovalNeeded、ApprovalGranted 和 ApprovalRejected 关联已有运行。传入正数 run 时按编号定向。若同时提供合法的 Workflow 引用，该引用需要与运行相符。未指定编号时，按 involved 中的 `Workflow/<scope>/<name>` 查找该流程最近挂起的运行。没有匹配目标或迁移边时，检查 `GET /v1/workflows/runs` 的 signalMissed 和对应告警。

`GET /v1/doc-history/{kind}/{name}?scope=…` 按版本从新到旧返回正文历史。创建新版本的普通写入、草稿提交和恢复写入记录版本、写入者、时间和正文。noop 和冲突没有新版本。导入从可取得的版本开始，删除不会重复插入相同版本。最早记录用于判断有记录的起点，最新记录用于核对最近提交。

</details>

<details>
<summary>目录组与角色同步</summary>

管理员可在控制台的「组管理」页同步当前登录来源的组和直接成员。同步以目录中的稳定 ID 识别组。目录移除成员后，下次同步会撤销该成员通过此组获得的角色。本地角色绑定与目录组的同步可以分别管理。

- LDAP 使用 `stand-user-system` 的 `group-search` 和 `user-search`。网关或 CLI 需要包含这两个操作。成员匹配使用 `UsersOU` 下由 `runtime.userSystem.ldap.userSyncFilter` 选出的账号，组使用目录返回的 `entryUUID`。
- SSO 使用 Authentik 组列表 API。将有权读取组和成员的服务账号 API Token 存入 Secret，再在根 Scheme 设置 `spec.runtime.userSystem.ssoGroupTokenRef`，值为 `secret:<name>`。角色授予要求登录返回组声明和稳定成员标识。使用默认哈希 `sub`，或通过 OIDC 属性映射提供 `uid`。[Authentik 组列表 API](https://api.goauthentik.io/reference/core-groups-list/)

</details>

<details>
<summary>会话附件、预览与文档导入</summary>

内置会话在 `--ops-db` 对应目录的 `chat/attachments` 下保存原文件，转录只返回元数据和会话内地址。每条消息最多 8 个附件，单个 20 MiB，单条合计 50 MiB。反向代理的上传上限需要覆盖整个 multipart 请求。

图片、音频、视频、PDF 和文本可按浏览器能力直接预览。浏览器从链接导入时受源站的跨域读取权限约束。其他格式始终保留原文件下载。

设置 `CORE_CHAT_OFFICE_PREVIEW_URL` 为部署内的 Gotenberg 服务基址可启用 LibreOffice 预览。cored 通过 `POST /forms/libreoffice/convert` 将文件发给转换服务，再以会话地址提供 PDF。转换服务应仅供内网访问，并保持宏禁用、限制转换进程出网。其他 PDF 预览 Ops 可实现 `sessionchat.AttachmentPreviewOps` 并注册到会话服务。 [Gotenberg 转换接口](https://gotenberg.dev/docs/8.x/convert-with-libreoffice/convert-to-pdf/) [出网限制](https://gotenberg.dev/docs/8.x/outbound-url-filtering/)

在使用 SQLite、MariaDB 或 [MongoDB 文档库](docs/mongodb-docs.md) 的 cored 上启用 `--allow-apply`，并用 `--media-root` 指定 cored 独占的持久目录。含凭据的附件还需要 `--secrets-db` 和通过部署秘密注入的 `CORE_SYSTEM_DOCUMENT_SECRET_KEY`，其值为 Base64 编码的 32 字节加密密钥。备份包括文档数据库、秘密数据库和 media 文件，排除 media 下的临时 `incoming` 目录。

在正常 Chat 中粘贴或拖入 ZIP，再用对话说明目标，例如「将附件导入到 scope: operations」。会话已有授权 scope 时可直接说「导入附件」。正文和图稿使用现有 `Doc` 对象入口。图片文件存 media，文档版本存媒体引用。拥有目标 system 与 scope 的 `approve` 权限可通过文档的 media review 路由审查图片。

文档发布由当前 Agent 生效的 root Scheme 的 `spec.runtime.publishBindings` 授权。每条绑定填写 `remote` 和精确的 `objects` 引用。创建 Release 的绑定另填 `releaseRepository`，格式为 `owner/repo`。绑定为空时发布连接器拒绝执行。

只读 K8s 节点可在 `NodeExecuteOps.spec.credentialFiles.kubeconfig` 声明 `provider:Provider/<scope>/<name>`。集群 Provider 的 `spec.config.kubeconfigRef` 指向同 scope 的加密 Secret，`spec.remote` 声明上游 machine Provider。cored 在 `inspect` 和 `verify` 时校验 Workflow 执行 Agent 对集群及上游机器的 system 与 scope 权限。

</details>

<details>
<summary>交互提问与可选控制台入口</summary>

普通 Chat 可通过模型返回的结构化 `ask_user_question` 请求澄清。一个会话同时只接受一批问题。等待状态随会话保存，刷新或重启后可继续作答。文档修改、标题生成和 Workflow 的答复仍走各自的流程。仅支持文字补全的模型需要先确认其接口是否接受 `tools` 字段。

- 运行时可用 `CORE_CONSOLE_NOTICE_DIR` 指向受信任的只读通知目录。通知生产者按登录用户名的 UTF-8 字节计算 SHA-256，以小写十六进制摘要加 `.json` 为文件名，原子替换该用户的 JSON 数组。按最新在前排列，每项包括 `id`、`user`、`title`、`text`、`at` 和可选的 HTTPS 链接 `url`。每个文件最多 512 KiB，接口按当前登录身份过滤并返回最多 100 条。未配置时不显示入口。
- 构建控制台或容器时可设置 `CC_TICKET_LOOP_URL`。它接受 HTTPS 入口，也可在路径、查询或片段中放入 `{ticket}` 用于打开指定工单。未配置时隐藏导航入口。该值会进入公开的前端资源，请勿放入凭据。

</details>
