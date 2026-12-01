# 代码索引（core_system_workservice）

> **定位**：本仓是 core_system 的**代码仓**——Igniter、Core 常驻进程（cored）、内置 Connector、
> 控制台前端。声明（ServiceDesc / 概念 / 规则）在 `core_design`，实现形式与验证在
> `core_system_instance`；本仓只放代码。
>
> **解决什么问题**：仓库有 40 个 `internal/` 包、近 500 个 `.go` 文件、56 个前端 screen。
> 没有入口地图时，新人/agent 进仓只能靠猜，RAG 也只能吃代码符号、吃不到「这个包负责什么」。
> 本文档给出一张可检索的**代码地图**：每个目录/包一句话职责 + 关键文件路径。
>
> **维护口径**：职责以各包 `package` 注释与文件头注释为权威；本文档是索引，不复制实现细节。
> 新增/删除包、改包职责、拆文件时，与代码同一提交更新本索引。数字为写作时快照
> （`internal/` 40 包、494 个 tracked `.go`、56 个 screen、128 个前端测试），以命令输出为准。

## 0. 30 秒找入口

| 我想找… | 从这里进 |
|---|---|
| cored 怎么启动、装配了哪些面 | `cmd/cored/main.go`、`cmd/cored/flags.go` |
| 文档写入（Apply）唯一路径 | `internal/apply/apply.go` → `internal/repository/repository.go` |
| 事件总线 / 死信 / 去重 | `internal/eventbus/eventbus.go` |
| 事件怎么触发 workflow run | `internal/workflow/trigger.go`、`internal/workflow/run.go` |
| run 相位怎么推进 | `internal/workflow/advance.go` |
| 任务并发与租约 | `internal/scheduler/scheduler.go` |
| 节点怎么绑定到 ConnectorOps / session | `internal/flowbind/flowbind.go` |
| 审批判决文档怎么生成 | `internal/approvaldiff/approvaldiff.go` |
| RAG 索引与上下文装配 | `internal/contextidx/contextidx.go`、`internal/contextidx/assemble.go` |
| cored HTTP 面（`/v1/*`） | `internal/apiserver/server.go`、`internal/apiserver/routes_*.go` |
| 前端入口与路由 | `web/src/main.js`、`web/src/core/router.js` |
| 内置连接器契约 | `connectors/connector.go` |

## 1. `cmd/` —— 进程入口

| 目录 | 一句话职责 | 关键文件 |
|---|---|---|
| `cmd/cored` | Core 常驻进程：装载 Scheme → 装配 Repository/Apply/EventBus/Workflow/Scheduler/APIServer 与各事件源；缺省只读，`--allow-apply` 才开写面（63 个 `.go`） | `main.go`（启动/装配顺序）、`flags.go`（全部部署锚参数）、`assemble.go`（装配辅助件：样本通道/权限投影/旗标）、`service_bridge.go`（service 节点拉起 agent session）、`ops_bridge.go`（connectops 节点执行 op）、`fanout_bridge.go`（批量 fan-out 分诊）、`plan_bridge.go`（plan session 拉起）、`design_index.go`（设计文档仓 → RAG）、`agentctx.go`（agent 执行前 ContextPack 装配）、`verify_gate.go`（Verifying 相位硬 gate）、`session_writeback_derive.go`（会话完成回写三词补齐）、`repopush_batch.go`（repo-push 合批冲突分诊）、`w6resume_scan.go`（重启后 lazy 恢复扫描）、`dev_gate_lint.go`（developer-system 作业闸声明 lint）、`version.go`（`cored version` 子命令） |
| `cmd/cored-lint` | docsRoot 存量对象**净入 lint**：路径注册 / 可解析 / 身份一致 / spec 准入 / 凭据来源形态五闸 + scheme 镜像漂移闸；纯只读，exit 0/1/2 | `main.go`（薄壳，五闸引擎在 `internal/repository/lint.go`） |
| `cmd/corectl` | 控制台功能的命令行同源投影（读面/Apply/Event 触发）；只走既有 `/v1/*`，不直连 DB、不新增写路径 | `main.go`、`corectl_publish.go`、`corectl_tasks.go`、`corectl_delete.go` |
| `cmd/igniter` | 点火器骨架：装载 `core/` → 启动 cored → 退出；**当前为 skeleton（TODO，exit 2）**，冷启动以 cored 为主 | `main.go` |
| `cmd/connector-init` | ConnectorOps 接入初始化：生成通道/鉴权清单与 256bit 签名 key（`--http --scheme ... --out`，0600 落盘）；不连 cored、不发网络请求 | `main.go` |

## 2. `internal/` —— 40 个包，按能力分组

分组是「读代码时的导航」，不是强制依赖边界；依赖方向约束见 `docs/architecture.md` §5。
每组表内「职责」均为一句话，细节看包注释。

### 2.1 事件与摄入

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `eventbus` | 事件主干：dedupKey 时间窗聚合、按类型订阅分发、死信可见；归档写 `opslog.event_log` | `eventbus.go`、`w6dedup_semantic.go` |
| `eventscope` | 事件 scope 词汇与匹配（`builtin/global/systems/<s>/...` 四层）——叶子包，总线/发布/派发共用一份口径 | `eventscope.go` |
| `eventpub` | 多类型事件注入面：类型注册校验 + 来源强制（注入通道 source 恒 human）+ 发布权限域 + 总线发布 | `publish.go`、`trust_trace.go`、`w6dedup_publish.go` |
| `intake` | R-UX-1 对话式录入与三重 dry-run 准入预检（缺字段询问 → 生成 spec → lint/准入预检 → diff 确认） | `intake.go`、`helpers.go`、`persist.go` |
| `watchsrc` | Connector watch 桥：把驱动侧 `ProviderImpl.Watch` 通道接进总线（source=connector） | `watchsrc.go` |
| `ghwatch` | GitHub Issue 事件源内置化：cored 内部 timer 轮询 `connectops-gh issue-list`，自产 `GhIssueEvent`（dedup=`gh-issue:<repo>:<num>`） | `watch.go`、`watch_stats.go` |
| `patrol` | 定时巡检事件源：`ReconcileTick` 兜底对账、Provider 明文凭据周期扫描、incubator 停滞补发、auto-audit | `patrol.go`、`credscan.go`、`incubator.go`、`patrolauto.go`、`w5alive.go` |
| `metricsrc` | MetricsInfo 阈值桥：指标样本过声明阈值 → 自产 `MetricThreshold` 事件 | `metricsrc.go`、`bind.go`、`rebind.go` |

### 2.2 工作流

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `workflow` | Workflow 执行态机：触发规则 → run 受理 → 相位推进（advance/join/fanout/terminate）→ 审批挂起恢复 → 刹车/验证门（74 个 `.go`） | `workflow.go`、`trigger.go`、`run.go`、`advance.go`、`fanout.go`、`terminate.go`、`verifygate.go`、`approval.go`、`approval_needed.go`、`serviceexec.go`、`opsrun.go`、`nodeexecuterun.go`、`wake.go` |
| `scheduler` | TaskScheduler：并发上限/按服务按仓串行/冲突策略/租约与孤儿回收/会话与验证回执 | `scheduler.go`、`config.go`、`task.go`、`plan.go`、`conflict.go`、`orphan_lease.go`、`session_receipt.go`、`verify_receipt.go` |
| `flowbind` | 执行模型绑定面：节点 → ConnectorOps/session/agent 的绑定、派单日志、审批动作、持久化 | `flowbind.go`、`dispatch.go`、`execution.go`、`approval.go`、`opschannel.go`、`persist.go` |

### 2.3 判决

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `approvaldiff` | 审批判决文档生成器（batch-judge / approval-judge）：判决、去重、in-flight 合并、join 快照、LLM 快照、gh 回评 | `approvaldiff.go`、`judge.go`、`criteria.go`、`runner.go`、`ghops.go`、`llm_snapshot.go`、`inflight111.go`、`dedup40.go`、`joinsnapshot.go`、`trustgate_bridge.go` |
| `proposal` | 提案分流/派单：内容类 Proposal 独立审核闸、查重合并、审批分流、派工 | `proposal.go`、`judge.go`、`watcher.go` |

### 2.4 上下文

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `contextidx` | 上下文索引数据面：RAG 索引、0–100 全局相关性、TagCtxShard 分片、trace 1:N 聚合、设计文档索引、代码索引、ContextPack 装配 | `contextidx.go`、`assemble.go`、`relevance.go`、`shard.go`、`trace.go`、`design.go`、`code.go`、`vector.go`、`parse.go` |
| `skill` | 工具使用经验缓存（会话层经验；缓存不是真相，冲突即失效） | `skill.go` |

### 2.5 写路径与对象模型

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `scheme` | 载入/校验 `core/scheme.yaml`：类型注册、spec 准入 `ValidateDoc`、scope 注册表、trust 声明 | `scheme.go`、`validate.go`、`scope_registry.go`、`trust.go`、`trustgate.go` |
| `apply` | 文档面唯一写路径：scheme 准入 → 权限准入 → `repository.Write`（乐观锁/幂等）→ 必发 `DocApplied` | `apply.go`、`mergequeue.go` |
| `draft` | 草稿缓存：代改代审先落稿（无 Revision/无事件），apply 落库后清空；可选 ops DB 持久化 | `draft.go` |
| `permission` | 权限系统：Role/Group 对象装载与请求级 `Check`（权限只绑 role；默认 global/admin 全权限） | `permission.go`、`objects.go`、`refresh.go` |
| `refresolve` | 声明式 Ref 运行时解析：逻辑声明 → owning system 返回真实地址 | `ref.go` |
| `tracebasis` | 设计追踪 ref 回写通路的共享声明基线（trace 双端结构的单点真相） | `tracebasis.go` |

### 2.6 连接器面

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `apiserver` | cored HTTP 面：`/v1/*` 查询/写入口、WebSocket 流、console 静态资源、设计文档面、会话工具面（84 个 `.go`） | `server.go`、`routes_objects.go`、`routes_events.go`、`routes_workflow.go`、`routes_sessions.go`、`design_docs.go`、`stream.go`、`console_static.go`、`intake_face.go`、`proposals_face.go` |
| `outbound` | 进程内 exec 出站桥：送达投影 → `connectors.OutboundEnvelope` → 子进程 stdin（exit 0=成功）；不 import 任何连接器仓 | `outbound.go` |
| `workservice` | WorkService 六面体类型定义：connector / observation / data / flows / runtime / tools（叶子包） | `workservice.go` |

### 2.7 存储 / 仓库

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `repository` | 文档库存储：git/sqlite 后端、串行写队列模拟事务、乐观锁、导出、凭据来源闸、净入 lint | `repository.go`、`git.go`、`gitdoc.go`、`sqlite.go`、`sqlite_read.go`、`lint.go`、`h5_lint.go`、`credential.go`、`export.go`、`session_config.go` |
| `docrepo` | 设计文档受限文件面（能力 A）：`--design-repo` 白名单、git HEAD 读、Apply 三检查（白名单/R-PUB-1/乐观锁）、本地 commit 不 push | `docrepo.go` |
| `runtimestore` | 运行态投影存储：workflow run / 触发留痕 / 通知送达 / agent 唤醒 / flowbind 派单 / intake 会话；memory 与 sqlite 双实现 | `store.go`、`registry.go`、`memory.go`、`sqlite.go` |
| `opslog` | SQLite ops 日志（WAL）：`apply_log` / `event_log` / `approval_log` / draft / session heartbeat；DB 非权威、可重建 | `opslog.go`、`heartbeat.go` |

### 2.8 运行时

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `hostprog` | 宿主程序监护器：按 `scheme runtime.hostPrograms` 拉起/守护宿主（dsh 依赖方向反转：core 为主） | `hostprog.go` |
| `sessionliveness` | 会话活性面：心跳注册 + watchdog 停滞判定 → 自愈 → 分诊上报 → 合成事件 | `sessionliveness.go` |
| `heartbeat` | 底层周期心跳事件源：`Heartbeat`（tier=infra / visibility=default-hidden） | `heartbeat.go` |
| `timersched` | Workflow `triggers.timer` 调度源：interval/cron/resync，到点触发对应 workflow | `timer.go` |

### 2.9 执行面

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `nodeexecute` | `NodeExecuteOps` 节点执行面：节点现场跑动作 + 产物归档/复用（与 ConnectorOps 概念/执行层零复用） | `nodeexecute.go` |

### 2.10 观测与运维

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `metricsinfo` | MetricsInfo 数据面：进程内样本库 + 查询投影 + 订阅扇出 + devops 自观测探针 | `metricsinfo.go`、`sampler.go`、`devopsprobe.go`、`w6att_attention.go` |
| `usageplugin` | devops usage 追踪小 plugin（可开关、缺省关）：消费作业/run 账，经 connectops-magpie 只读三 op 展示 session 统计 | `plugin.go`、`declaration.go` |
| `webdistsync` | 前端 dist 同步闸纯判定核心（源码上线≠部署面更新）：构建产物与 dsh 挂载 dist 的一致性判定 | `sync.go` |

### 2.11 会话 / 身份 / 跨切面

| 包 | 一句话职责 | 关键文件 |
|---|---|---|
| `sessiontools` | 会话工具面的机械闸：global 只读工具集（货架/context/Status/事件/run）与会话零执行纪律 | `tools.go` |
| `usersys` | builtin-user-system 基础协议：登录/绑定/通知偏好（User/Binding/NotificationPreference） | `usersys.go` |
| `brand` | Fio 品牌条款 Go 侧唯一源：`brand.Self` 预插 system prompt 与 service-session briefing | `brand.go` |
| `i18n` | 后端双语层：`Accept-Language` → context → 英文译词；词典本体 `web/src/core/locales/en.json` | `i18n.go`、`dict.go`、`digest.go` |

## 3. `web/` —— 控制台前端

构建：`node esbuild.mjs`（IIFE bundle `dist/console.js` + `dist/console.css`，`globalName=CoreConsoleWeb`，
minify 关闭；`dist/` 是构建产物，**不入库**）。样式入口在 `web/src/main.js` 内 import `web/styles/*.css`。
测试：`node --test test/*.test.mjs`（128 个 `.mjs`）。

### 3.1 目录分层

| 路径 | 职责 | 关键文件 |
|---|---|---|
| `web/src/main.js` | 前端唯一入口：注册全部路由、装配 store/API/WS、启动渲染 | `main.js` |
| `web/src/core/` | 与屏无关的基础设施 | `router.js`（hash 路由）、`store.js`（状态）、`api.js`（`/v1/*` 客户端）、`ws.js`（事件流）、`format.js`、`theme.js`、`i18n.js`/`i18n-en.js`/`locales/en.json`、`brand.js`、`human-words.js`/`ux-words.js`/`ux11.js`（人话词形）、`trace.js`、`scope-state.js`、`session-lifecycle.js`、`fio-intro.js` |
| `web/src/render/` | 通用渲染组件 | `md.js`（Markdown）、`diff.js`（diff）、`chips.js`（对象/tag chip）、`refs.js`（引用展开）、`meta-header.js`（元数据头） |
| `web/src/screens/` | 各页面（56 个 `.js`，按下列能力分簇） | 见 §3.2 |
| `web/styles/` | 样式分层 | `base.css`、`components.css`、`screens.css`、`chat.css`、`home.css`、`theme-dsh.css` |
| `web/test/` | 前端行为/词形回归 | `home.test.mjs`、`chat-*.test.mjs`、`workflows*.test.mjs` 等 |
| `web/check-deploy-sync.mjs` | dist 与部署挂载一致性检查脚本 | `check-deploy-sync.mjs` |

### 3.2 screens 分簇

| 簇 | 一句话职责 | 文件 |
|---|---|---|
| 首屏 / 总览 | 首页关注报告、总览、系统/服务入口 | `home.js`、`welcome.js`、`dev-overview.js`、`misc.js`（docs/designdoc/connectors/tree/proposals/biz 等复合屏） |
| 对话 | 与 agent 对话、会话阶段/引用/应用链、headless 会话、文档对话 | `chat.js`、`chat-apply.js`、`chat-dock.js`、`chat-links.js`、`chat-nodes.js`、`chat-refs.js`、`chat-stage.js`、`chat-state.js`、`chat-stream.js`、`chat-views.js`、`headless_chat.js`、`doc-chat.js`、`agent-questions.js` |
| 对象 / 文档 / 编辑 | 对象清单与单对象、文档与资产、编辑器、设计文档、tag、引用详情、事件详情 | `objects.js`、`objsum.js`、`editor.js`、`editor-detail.js`、`ref-detail.js`、`tags.js`、`events.js` |
| 工作流 | workflow 列表/规格/画布/运行记录/深链身份 | `workflows.js`、`workflow-config.js`、`workflow-drawer.js`、`workflow-manage.js`、`workflow-parts.js`、`workflow-runs-ui.js`、`workflow-spec.js`、`workflow-studio.js`、`run-canvas.js`、`run-identity.js`、`wf-artifacts.js`、`wf-edge-kind.js`、`session-stages.js`、`sessionctx.js`、`llmpanel.js`、`llmpanel-node.js`、`llmpanel-templates.js` |
| 审批 / 任务 / Issue | 待批列表与详情、任务中心、Issue 列表/详情 | `approvals.js`、`approval-detail.js`、`tasks.js`、`issues.js`、`issue125-ui.js` |
| 审计 / 部署 / 运维 | 审计报告、部署状态、dev/devops 概览与 SRE/usage 状态 | `audit.js`、`deploy_status.js`、`web_deploy_status.js`、`dev-status.js`、`devops-sre.js`、`devops-sre-status.js`、`devops-usage.js`、`devops-usage-status.js` |
| 基础设施 | URL 深链校验、通用弹窗 | `router.js`、`modal.js` |

## 4. `connectors/` —— 内置驱动与 Ops 契约

`connectors/` 只收 **builtin** 驱动；用法型驱动（onedev/nas/oss 等）在部署侧用法仓，
依赖方向恒为「用法仓 → 本仓」（`core_design/rule/rule.md` R-ENG-3）。

| 路径 | 一句话职责 | 关键文件 |
|---|---|---|
| `connectors/*.go`（契约层） | 五方法幂等驱动契约（Get/Plan/Apply/Verify/Watch/Undo）、ConnectorScheme 解析、Ops 通道/鉴权/信封/签名/凭据 | `connector.go`、`connectorscheme.go`、`opsconnector.go`、`opschannel.go`、`opsauth.go`、`envelope.go`、`signed_handler.go`、`secret.go` |
| `connectors/gitfs` | 文档 git 后端驱动（get/list/write/commit） | `gitfs.go`、`doc.go` |
| `connectors/docsdocs` | docs 域发布连接器：`git-push` / `release-publish`（gh-release = git push + release 一步走） | `docsdocs.go` |
| `connectors/codeaudit` | 代码审计 Ops（Verify 相位硬 gate 的 `connectops-code-audit` 后端） | `codeaudit.go`、`backend.go` |
| `connectors/jev` | 判定域 `connectops-jev`（judge 经 connectops 到 jev） | `jev.go` |
| `connectors/http` | 通用 HTTP 探针/调用驱动 | `http.go` |
| `connectors/dsh` | 独立仓 `build-developer-system` 的镜像位：dsh 执行器宿主脚本（agent session 拉起、任务 spawn、自循环点火）；Go 驱动源码在独立仓，本仓 checkout 只含脚本与迁移账 | `service-session.mjs`、`service-session.sh`、`task-spawn.sh`、`ignite-loop.sh`、`MIGRATION.md` |
| `connectors/deployhealth` | 独立仓 `build-deploy-system` 的镜像位：deploy `healthprobe`/`version` 只读 op 的导入清单；Go 驱动源码在独立仓 | `service.yaml`、`system.yaml`、`MIGRATION.md` |

## 5. `deploy/` —— 部署脚本（submodule）

`deploy/` 是 `builtin-deploy-service` 子仓（只 pin commit，源码不在本仓改）：

| 脚本 | 一句话职责 |
|---|---|
| `selfupdate_core.sh` | 自更新参考实现：`pull --ff-only → build（带 commit 戳）→ md5 比对 → 换装（.bak/原子 mv）→ restart → 探针`；默认 dry-run |
| `core-watchdog.sh` | core 看门狗：版本自收敛（六仓 pull + 重建换装）与不在位拉起 |
| `gh-watch-run.sh` | gh-watch 常驻包装（token/地址环境注入、seen 状态幂等） |
| `web-dist-sync.sh` | 前端 dist 同步闸执行体（构建产物 → dsh 挂载 dist） |
| `w5alive-heartbeat.sh` / `w5alive-watchdog-probe.sh` | 自循环 headless 会话心跳写入 / 活性探针（profile 隔离） |

## 6. 构建与验证

```bash
# Go 全量（仓根）
/usr/local/go/bin/go build ./... && /usr/local/go/bin/go vet ./...
/usr/local/go/bin/go test ./...        # 非 Mac 开发机需带 CORE_SYSTEM_SCHEME=<core_design>/core/scheme.yaml

# 前端
cd web && npm test && node esbuild.mjs

# docsRoot 净入 lint（只读）
go run ./cmd/cored-lint --scheme <core_design>/core/scheme.yaml --docs <docsRoot>
```

## 7. 索引维护约定

1. **单一职责、命名可寻址**：新能力优先新包（如 `internal/<capability>`），不在大包里堆功能；
   单文件 ≤800 行（R-ENG-7）。
2. **每包必须有包注释**：一句话说清「负责什么、不负责什么」；本索引从包注释提炼，不另造语义。
3. **依赖方向**：新包不得反向 import 上层（`repository` 不 import `apply/workflow`、`eventbus`
   不 import `workflow`、`connectors` 不 import 引擎包）；详见 `docs/architecture.md` §5。
4. **文档同提交**：新增/删除/改名包、调整 cmd 入口、新增 screen 簇时，同步更新本文件对应表行。
