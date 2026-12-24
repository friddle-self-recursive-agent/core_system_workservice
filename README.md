# core_system_workservice — 核心代码

> **品牌条款（#60，2026-11-29 用户裁决）**：**Fio（friddle-self-recursive-agent）** = friddle-self-recursive-agent 体系的品牌名 + agent 对象标准名。书面语首次出现写全称，后文用 Fio（品牌词不翻译）。对象命名族=Fio / Fio-<role>（Fio-dev、Fio-loop）。自我认知：内置 agent 被问及自身身份时按品牌名+全称回答——Go 侧唯一源 `internal/brand`（`brand.Self` 预插 system prompt 与 service-session briefing），Web 侧唯一源 `web/src/core/brand.js`（UI 品牌面/字典同形）。技术标识（`core-headless` 对象名、`CoreConsoleWeb` 全局、`data-core-console` 容器约定）非品牌词，保留旧名兼容 run 留痕 / involved 引用与插件契约，投影面双读。

> 三仓之一：声明在 [core_system](https://github.com/friddle-self-recursive-agent/core_system)（ServiceDesc），实现形式在 [core_system_instance](https://github.com/friddle-self-recursive-agent/core_system_instance)（ServiceInstance），**本仓放代码**：Igniter、Core 进程（cored）、dsh 插件、内置 Connector。builtin 系统=代码+connector 内置（R1.3），即本仓。


[模型 Provider、状态检查与 ConnectOps 按需安装](docs/model-providers.md)

## 文档

- [Scheme 声明、Go 库生成与部署前检查](docs/scheme-generation.md)

- [docs/code-index.md](docs/code-index.md) —— 代码索引：`cmd/` 入口、`internal/` 40 包按能力分组
  （每包一句话职责 + 关键文件）、`web/` 屏幕分簇、`connectors/`、`deploy/`。
- [docs/architecture.md](docs/architecture.md) —— 架构设计：intent/agent/scheme/code 分层、
  GhIssueEvent → run 投影 → console 数据流、R-ENG-7/9/11 不变量、模块依赖方向与禁反向依赖。

## 组目录同步

管理员可在控制台的「组管理」页同步当前登录来源的组和直接成员。同步以目录中的稳定 ID 识别组。目录移除成员后，下次同步会撤销该成员通过此组获得的角色。本地角色绑定与目录组的同步可以分别管理。

- LDAP 使用 `stand-user-system` 的 `group-search` 和 `user-search`。网关或 CLI 需要包含这两个操作。成员匹配使用 `UsersOU` 下由 `runtime.userSystem.ldap.userSyncFilter` 选出的账号，组使用目录返回的 `entryUUID`。
- SSO 使用 Authentik 组列表 API。将有权读取组和成员的服务账号 API Token 存入 Secret，再在根 Scheme 设置 `spec.runtime.userSystem.ssoGroupTokenRef`，值为 `secret:<name>`。角色授予要求登录返回组声明和稳定成员标识。使用默认哈希 `sub`，或通过 OIDC 属性映射提供 `uid`。[Authentik 组列表 API](https://api.goauthentik.io/reference/core-groups-list/)

## 骨架（当前状态：可编译的骨架，不含实现）

```
cmd/igniter      点火器：装载 core/ → 启动 cored → 消失（预算 <1000 行，instance 仓 loop/bootstrap.md）
cmd/cored        Core 常驻进程：Apply/Event/Loop 引擎/Scheme/Policy（instance 仓 impl/self-recursive-core.md）
cmd/corectl      命令行：桌面功能的同源投影（读面/Apply/Event 触发；core_design/concepts/cli.md）
internal/
  scheme/        类型注册表载入与自检（core_system/core/scheme.yaml）
  repository/    文档库 git | sqlite | mariadb 后端（get/apply/list/watch，串行写队列+乐观锁；
                 #268 mariadb=每 sqlite 库对应一个 MariaDB database：--docs-db→docs、
                 --ops-db→ops、--secrets-db→secrets；DSN 亦可 CORE_SYSTEM_DB_DSN 统一给）
  apply/         唯一写路径：scheme 准入→权限准入→乐观锁→git commit + ops DB 双写 + SystemChannel 必发
  draft/         草稿缓存（编辑与发布分离：代改代审先写入，apply 落真实差异后清空）
  eventbus/      事件队列：dedupKey 聚合、dispatch 路由、死信
  workflow/      Workflow 引擎（v0.8 吸收 Loop：触发规则+态机+刹车+成本，A41）
  permission/    权限系统 v0.9（Role/Group 对象装载 + 请求级主体 Check + A44 硬规则）
  opslog/        SQLite ops 日志（apply_log/event_log 双轨，instance 仓 runtime/ops-log.md）
connectors/      gitfs / dsh —— builtin 幂等驱动实现（五方法契约；类型绑定在 WorkService 六面体 connector 面，A53）
                 用法型驱动（onedev/nas/oss 等）不进本仓：放部署侧用法仓（rule.md R-ENG-3，私域）
internal/workservice/ WorkService 六面体（连接/观测/数据/流程/运行状态/工具，A53）
internal/refresolve/ 声明式 Ref 运行时解析（v0.10：逻辑声明→owning system 返回真实地址，A46）
internal/workflow/ Workflow 引擎（v0.8 吸收 Loop：触发规则+态机+刹车+成本，A41）
# v0.9（A43）：系统本身无 plugin 概念——dsh 为外部运行时，core 以 dsh plugin 实现；
# core/console/exec-local 等承载为 dsh 侧实现说明（见 instance 仓 runtime/），不在本仓建 plugin 目录
```

## 对应关系（拆仓后：独立仓为代码源，主仓为 submodule pin）

| builtin 服务 | 实现代码源（独立仓） | 主仓 submodule 路径 |
|---|---|---|
| self-recursive-core | 本仓（不拆） | cmd/igniter, cmd/cored, internal/* |
| builtin-developer-system | [build-developer-system](https://github.com/friddle-self-recursive-agent/build-developer-system) | `connectors/dsh` |
| builtin-deploy-system（healthprobe/version op） | [build-deploy-system](https://github.com/friddle-self-recursive-agent/build-deploy-system) | `connectors/deployhealth` |
| builtin-deploy-service（落地脚本/声明） | [builtin-deploy-service](https://github.com/friddle-self-recursive-agent/builtin-deploy-service) | `deploy` |
| builtin-storage-system | 本仓（不拆） | connectors/gitfs（nas/oss 驱动=部署方可选外接，部署侧用法仓） |

三个独立仓以 `service.yaml`（SystemImport 标准布局：`origin.repo` / `scope` / `domains`）+ README/Impl ownerRefs 与 `core_design/systems/builtin/{deploy-system,developer-system}` 的 Desc/Impl 对账；逐文件 sha256 迁移证据、commit 映射表与回退口径见 [SUBMODULE_MIGRATION.md](SUBMODULE_MIGRATION.md)。

**单一真相**：迁移后上表三行源码只改独立仓；主仓对应路径为 git submodule（只 pin commit，禁改源码）。漂移对账=`git submodule status` 三 pin 干净 + 各仓 `MIGRATION.sha256` 全 OK。

**clone 后初始化**：`git submodule update --init --recursive`（CI/build 同此步，随后 `go build ./... && go vet ./... && go test ./...`；非 Mac 开发机跑测试需带 `CORE_SYSTEM_SCHEME=<本机>/core_design/core/scheme.yaml`——测试缺省形态是 Mac 布局绝对路径，env 覆盖为既有契约）。三条 submodule 均为**不带 go.mod 的 Go 源码镜像**，纳入主仓同一 Go module 编译；自带 go.mod 会让主仓 `./...` 跳过该包、破坏编译，不要加。

## 会话附件与 Office 预览

内置会话在 `--ops-db` 对应目录的 `chat/attachments` 下保存原文件，转录只返回元数据和会话内地址。每条消息最多 8 个附件，单个 20 MiB，单条合计 50 MiB。反向代理的上传上限需要覆盖整个 multipart 请求。

图片、音频、视频、PDF 和文本可按浏览器能力直接预览。浏览器从链接导入时受源站的跨域读取权限约束。其他格式始终保留原文件下载。

设置 `CORE_CHAT_OFFICE_PREVIEW_URL` 为部署内的 Gotenberg 服务基址可启用 LibreOffice 预览。cored 通过 `POST /forms/libreoffice/convert` 将文件发给转换服务，再以会话地址提供 PDF。转换服务应仅供内网访问，并保持宏禁用、限制转换进程出网。其他 PDF 预览 Ops 可实现 `sessionchat.AttachmentPreviewOps` 并注册到会话服务。 [Gotenberg 转换接口](https://gotenberg.dev/docs/8.x/convert-with-libreoffice/convert-to-pdf/) [出网限制](https://gotenberg.dev/docs/8.x/outbound-url-filtering/)

## Chat 导入运行时文档

在使用 SQLite 或 MariaDB 文档库的 cored 上启用 `--allow-apply`，并用 `--media-root` 指定 cored 独占的持久目录。含凭据的附件还需要 `--secrets-db` 和通过部署秘密注入的 `CORE_SYSTEM_DOCUMENT_SECRET_KEY`，其值为 Base64 编码的 32 字节加密密钥。备份包括文档数据库、秘密数据库和 media 文件，排除 media 下的临时 `incoming` 目录。

在正常 Chat 中粘贴或拖入 ZIP，再用对话说明目标，例如「将附件导入到 scope: operations」。会话已有授权 scope 时可直接说「导入附件」。正文和图稿使用现有 `Doc` 对象入口。图片文件存 media，文档版本存媒体引用。拥有目标 system 与 scope 的 `approve` 权限可通过文档的 media review 路由审查图片。

文档发布由当前 Agent 生效的 root Scheme 的 `spec.runtime.publishBindings` 授权。每条绑定填写 `remote` 和精确的 `objects` 引用。创建 Release 的绑定另填 `releaseRepository`，格式为 `owner/repo`。绑定为空时发布连接器拒绝执行。

只读 K8s 节点可在 `NodeExecuteOps.spec.credentialFiles.kubeconfig` 声明 `provider:Provider/<scope>/<name>`。集群 Provider 的 `spec.config.kubeconfigRef` 指向同 scope 的加密 Secret，`spec.remote` 声明上游 machine Provider。cored 在 `inspect` 和 `verify` 时校验 Workflow 执行 Agent 对集群及上游机器的 system 与 scope 权限。

## Chat 交互提问与可选控制台入口

普通 Chat 可通过模型返回的结构化 `ask_user_question` 请求澄清。一个会话同时只接受一批问题。等待状态随会话保存，刷新或重启后可继续作答。文档修改、标题生成和 Workflow 的答复仍走各自的流程。仅支持文字补全的模型需要先确认其接口是否接受 `tools` 字段。

- 运行时可用 `CORE_CONSOLE_NOTICE_DIR` 指向受信任的只读通知目录。通知生产者按登录用户名的 UTF-8 字节计算 SHA-256，以小写十六进制摘要加 `.json` 为文件名，原子替换该用户的 JSON 数组。按最新在前排列，每项包括 `id`、`user`、`title`、`text`、`at` 和可选的 HTTPS 链接 `url`。每个文件最多 512 KiB，接口按当前登录身份过滤并返回最多 100 条。未配置时不显示入口。
- 构建控制台或容器时可设置 `CC_TICKET_LOOP_URL`。它接受 HTTPS 入口，也可在路径、查询或片段中放入 `{ticket}` 用于打开指定工单。未配置时隐藏导航入口。该值会进入公开的前端资源，请勿放入凭据。

## 命令行 corectl

桌面（console）功能的同源 CLI：读面命令对应各屏，写命令只走既有 `POST /v1/apply` 与 `POST /v1/events`（同一权限/准入/事件链，无旁路）。

```bash
CORED_ADDR=http://127.0.0.1:<port> corectl report
corectl get ServiceDesc --scope self-recursive-core
corectl apply -f systems/.../system.yaml --dry-run
corectl event publish --type ReconcileTick --dedup cli:<round>
corectl tick          # = 发布 ReconcileTick（系统事件触发 core-workflow 对账 run）
```

设计依据：core_design/concepts/cli.md（R-UX-8）。

## POST /v1/events 审批信号契约（issue #65）

审批信号族（`ApprovalNeeded` / `ApprovalGranted` / `ApprovalRejected`）是 run 域迁移事件，不是新对账触发。定向口径：

- **`run`（事件投影为 `targetRun`）> 0 是一等锚**：按 run 序号直接定位并只作用该 run，调用方**不必**知道 `involved` 的 `Workflow/<scope>/<name>` 三段形态；`involved` 省略/空/非该形态均不阻断定向（per-run 批准语义上完全成立）。仅当 `involved` 恰为合法 Workflow 锚时，退化为一致性校验——与命中 run 的 `workflow` 不符=不作用。
- **`run` = 0（缺省）**：仍按 `involved=Workflow/<scope>/<name>` 寻径，作用于该锚最新挂起 run；空/非锚 involved=零作用（旧口径不变）。
- **缺口可见**：结构性零作用（无锚 / `targetRun` 无此挂起 run / 锚不符 / 无迁移边）累加 `signalMissed`（`GET /v1/workflows/runs` 可查），并由 cored 回执一条 `level=warn` 事件（`dedupKey`=原事件 ID）+ stderr 告警。批准不再静默丢失、挂到 6h 审批超时闸被误判为「人未批」。

## 开发约定

- 设计先行：任何本仓代码必须能指回 core_system 的一条声明或 instance 仓的一份设计（P1：没有文档的对象是黑箱）。
- 驱动分仓（rule.md R-ENG-3）：本仓 connectors/ 只收 builtin 驱动（gitfs/dsh）；用法型驱动放部署侧用法仓（私域），依赖方向恒为用法仓→本仓。
- 契约测试：Provider 五方法三例（首跑/重跑幂等/失败路径）先于实现；Ops 是运行时挂载（环境+op子集+Workflow），不写死在驱动里。
- 骨架期的每个 `// TODO` 都对应 open-questions 或 runtime 文档里的一项（instance 仓 open-questions.md 与 runtime/*.md）。

## 逐次正文账（doc_history）口径

`GET /v1/doc-history/{kind}/{name}?scope=s` 的逐次账按 **每版一行** 记账（R-DOC-7 规则 4）：
凡产生新 `resourceVersion` 的写——普通 apply、`fromDraft` 稿→面、回滚式改写——都在同一事务内
落一行 `rev=新 rv` / `fieldManager=本次写者` / `at=入库时刻` / `content=该版正文逐字节`。
因此对象现值 rv=N 时账面恰有 rev=1..N 全行，不存在「最新一次改动查不到」的缺口。

明确不入库的写路径（口径边界，均**未产生新版本**，不属漏账）：
- `noop`（幂等重入：内容规范文本与现行一致）与 `conflict`（乐观锁失败）：无新版本产生；
- 种子导入（`SeedFromLayout`）：导入对象自**导入版本**起算一行（`fieldManager=seed:import`），
  导入前的历史版本正文布局未提供，不伪造占位行；
- 删除（`delete`）：被删版本在写入时已入库，删除不再重复插同 rev 行（历史库无账行时补兜底行）。

元数据显示：`创建` 取逐次账最早一行时刻，`最近提交` 取最新一行时刻/写者（账按 rev 降序返回），
两端不取反，避免「创建晚于最近提交」的时间线倒挂（issue #23）。
