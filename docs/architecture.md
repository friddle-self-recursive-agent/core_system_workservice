# 架构设计（core_system_workservice）

> **定位**：本仓是 core_system 三仓中的**代码仓**。`core_design` 存意图与约束（ServiceDesc /
> 概念 / 规则 / scheme），`core_system_instance` 存实现形式与验证（Impl/VerifyDoc、runtime
> 流程判据），本仓把声明落成可运行的 Core 进程、内置 Connector 与控制台。
>
> **本文档只描述本仓代码如何组织、数据如何流动、哪些边界不能破**；概念定义不在这里复制，
> 以 `core_design/concepts/` 与 `core_system_instance/runtime/` 对应文档为权威。代码级入口
> 地图见 [`docs/code-index.md`](code-index.md)。

## 1. 系统位置：三仓职责

| 仓 | 概念角色 | 放什么 | 本仓关系 |
|---|---|---|---|
| `core_design`（core_system） | ServiceDesc | 声明：requirements、Goal/Desc/Rule、概念、scheme.yaml、builtin 服务声明 | 本仓的**输入**：scheme 对象模型、事件类型、workflow 声明、规则 |
| `core_system_instance` | ServiceInstance | 实现形式：Impl/VerifyDoc、runtime 流程判据、验收基线 | 本仓的**落地口径**：cored-bridge、workflow-runtime、ops-log 等 |
| `core_system_workservice`（本仓） | 代码 | Igniter、cored、内置 Connector、控制台前端 | 控制面 + 执行面代码 |

红线：本仓**不定义**「系统应该是什么」。任何本仓代码都应能指回 `core_design` 的一条声明
或 `core_system_instance` 的一份设计（P1：没有文档的对象是黑箱）；反过来，改意图不改代码、
或改代码不回写声明，都算未完成（R-DOC-5 双仓承载）。

## 2. 分层

### 2.1 四层执行模型（intent → agent → scheme → code）

与 `core_design/concepts/task-scheme.md` §1 对齐。默认执行层级四层：

| 层 | 职责 | 在本仓的落点 |
|---|---|---|
| **意图层**（intent） | Goal / 命令 / Event：说清「要什么」 | 不实现意图；本仓只提供读写面：`scheme`（声明载入）、`repository`/`docrepo`（文档存取）、`draft`/`apply`（唯一写路径）、`eventbus`/`eventpub`（信号） |
| **Agent 层** | 理解意图、路由到 Scheme、处理异常与升级；LLM 只在这层 | 本仓**不内置 LLM agent 本体**；通过 `cmd/cored` 的 service/plan/fanout 桥把 session 拉起交给宿主（dsh），并以 `agentctx`（ContextPack 装配）、`sessiontools`（只读工具闸）、`outbound`（exec 出站）提供边界能力 |
| **Scheme 层**（scheme） | 确定性步骤图：触发 → 步骤 → 失败策略（声明式、可审） | `workflow`（触发、态机、相位推进、fanout/join/terminate）、`scheduler`（并发/租约/冲突）、`flowbind`（节点→执行面绑定）、`approvaldiff`/`proposal`（判决与提案） |
| **代码层**（code） | 幂等执行：get/plan/apply/verify/undo | `connectors/*`（驱动与 Ops）、`nodeexecute`（节点执行）、`hostprog`（宿主监护）、`usersys`、`metricsinfo`、`watchsrc`/`ghwatch`/`patrol` 等事件源 |

### 2.2 四层一面（文档面 / 控制面 / 执行面 / 观测面）

与 `core_design/architecture.md` §1 对齐。本仓覆盖后三面中的「控制面/执行面」并派生观测读面：

| 面 | 职责 | 本仓落点 |
|---|---|---|
| 文档面 | 存意图与约束，不执行动作 | 权威在 `core_design` / docs DB；本仓 `repository`/`docrepo` 只做存取与校验 |
| 控制面 | 校验存取文档、调度收敛，不干活 | `cmd/cored` 装配：`scheme` → `apply` → `eventbus` → `workflow` → `scheduler` → `apiserver` |
| 执行面 | 收敛意图、驱动外部系统，不定义意图 | `connectors/*`、`nodeexecute`、service/ops 桥（session 与 op 真执行） |
| 观测面 | 让人看得见，不反向改状态 | `metricsinfo`、`opslog`、`runtimestore`、`apiserver` 只读路由、`web/` 控制台 |

## 3. 核心数据流

### 3.1 GhIssueEvent → 摄入 → workflow advance → run 投影 → console

```
connectops-gh issue-list / connector watch
        │
        ▼
 ghwatch（内置 timer 轮询） / watchsrc（驱动 Watch 通道）
        │  source=connector, dedup=gh-issue:<repo>:<num>
        ▼
 eventbus（dedup 时间窗聚合 → 按类型订阅分发 → 死信可见；归档 opslog.event_log）
        │
        ▼
 workflow.TriggerHub（scheme.dispatch 表：on / for / cc / route；表序首行胜出，多目标可 ResolveAll）
        │  workflow.StartRun(TriggerRecord)
        ▼
 workflow run（runtimestore 投影：status=triggered → running；source/trigger 锚留痕）
        │  advance（装配层定时驱动，单步迁移查表 from+on→to）
        ▼
 节点执行：service 节点 → 拉起 agent session（service_bridge）
          connectops 节点 → 调 ConnectorOps op（ops_bridge）
          fanout/join → 批量分诊与交叉汇总
        │  挂起/恢复：审批信号（ApprovalNeeded/Granted/Rejected）、service/op 回执
        ▼
 run 投影（runtimestore）→ apiserver `/v1/workflows/runs`、`/v1/triggers`、`/v1/events`
        │  WebSocket 流（apiserver/stream.go）
        ▼
 web console（workflows / workflow-runs-ui / events / tasks / approvals 屏）
```

关键边界：

- **Event 只触发，不修改**：收到事件的反应永远是触发一次 Workflow 对账；run 出现 ≠ 执行完毕，
  `status=running` 只证明已推进到声明序列下一相位（`internal/workflow/run.go` 头注）。
- **相位推进是查表**：`advance` 只做单步迁移（`from + on → to`），未命中=零动作停（保持 running，
  诚实投影不冒充执行完毕）；序列尾/终态不迁移。
- **挂起缺口可见**：service/connectops 节点未回执时 run 保持挂起；失败走显式 error 词形，
  不静默续行（`service_bridge.go` / `ops_bridge.go` 头注）。
- **审批信号不是新对账**：`ApprovalNeeded/Granted/Rejected` 是 run 域迁移事件，按 `targetRun`
  或 `involved=Workflow/<scope>/<name>` 定向，不另起 run（`internal/workflow/run.go`）。
- **verify 硬 gate**：离开 `Verifying` 相位前必须过真实审核（`verify_gate.go` →
  `connectors/codeaudit`）；findings 非空/unbound 则卡住并升级。

### 3.2 Apply 写路径（唯一写入口）

```
console / corectl / 外部系统
        │  POST /v1/apply（--allow-apply 才开）或草稿
        ▼
 apiserver（routes_objects / apply face）
        │
        ▼
 apply.Engine
  ① scheme 准入：kind 注册 + spec 结构校验（scheme.ValidateDoc）
  ② 权限准入：permission.Check（文档即权限；跨系统由被请求方判）
  ③ repository.Write：乐观锁（baseResourceVersion）+ 幂等（noop 零提交零事件）
        │
        ▼
 DocApplied 事件（noop/无差异不发，防自我唤醒）→ eventbus
        │
        ├─→ contextidx 增量 upsert/remove（RAG 索引跟随）
        └─→ web console / 审计读面
```

纪律：写路径**只有 apply**。`cmd/corectl` 也只用 `POST /v1/apply` 与 `POST /v1/events`；
不存在第二写入口、不直连 DB、不旁路权限与准入。

### 3.3 设计文档面（能力 A）

`docrepo` 注册白名单仓（`--design-repo <name>=<root>`），读面权威=git HEAD（`ls-tree`/`cat-file`），
写面=白名单 `.md` → R-PUB-1 lint → 乐观锁 `baseSha` 三检查 + 权限域 `core/design-docs` →
本地 `git commit`（不 push）。`cmd/cored/design_index.go` 把 `rule/**`、`concepts/**`、
`systems/**/docs/**` 的 markdown 并入 RAG 索引（kind=Doc、scope=design/<repo>、name=仓内路径），
让「这个包负责什么」「≤800 行」这类语义/硬约束能被 `context.find` 命中。

写面纪律（R-DOC-6）：每篇白名单 `.md` 同目录必须有 `<name>.md.metadatainfo` 侧车
（`tags: [{tag, tag_type}]` + `importance: 0-100`）；`core_design/lint/metadatainfo.sh` 对
tracked `.md` 全量对账，缺侧车=lint 红（不允许静默放过）。改完设计文档先跑
`bash core_system/lint/metadatainfo.sh`，零 MISSING 才算交付。

规则目录同受「目录即对象」约束：`rule/rule.md` §1 布局表与 §3 索引必须与 `rule/` 实物同步，
新增/删除方面文件（如 `brand.md`、`issue-judge.md`）当次补登；实物与索引不一致=总文档失真。
该对账已固化进 `core_design/lint/metadatainfo.sh`（未登记判 `UNINDEXED` 红），英文译本
`core_design/translate/en/rule/rule.md` 同表同索引一并同步，不再依赖人肉复核。

### 3.4 运行态投影与读面

- `runtimestore`：workflow run、触发留痕、通知送达、agent 唤醒、flowbind 派单、intake 会话，
  memory 与 sqlite 双实现；重启后可恢复（`w6resume_scan.go`）。
- `opslog`：`apply_log` / `event_log` / `approval_log` / draft / heartbeat；**DB 非权威、可丢弃可重建**，
  文档内容权威在 git/sqlite docs DB。
- `apiserver`：只读查询面缺省开；写面随 `--allow-apply`；未装配的能力返回 503/405 显式缺席，
  不冒充成功。

## 4. 关键不变量（不可破）

### R-ENG-7 单文件行数硬上限（≤800 行，dist 不入库）

- **规则**：一切代码文件（`.go`/`.ts`/`.js`/`.jsx`/`.tsx`/`.css`/`.html`/`.sh`/`.py`/`.mjs` 等）
  不得超过 800 行（含注释与空行）；超限必须按职责拆分。`dist/` 等构建产物**禁止入库**
  （本地构建或 env 指路），豁免仅 lockfile（`*.lock`、`go.sum` 等）。
- **本仓落点**：大包按职责拆文件（如 `internal/workflow/*.go`、`internal/apiserver/routes_*.go`、
  `cmd/cored/*.go`）；前端 `dist/` 由 `web/esbuild.mjs` 本地构建，`.gitignore` 覆盖。
- **checker**：`core_design/lint/max-file-lines.sh`（`git ls-files` + awk 数行，>800 即红）。
- **判据**：lint exit 0；超限清单与 tracked dist 清单均为空；新增文件默认受检。

### R-ENG-9 数据零编造

- **规则**：一切展示/投影/统计/报告/产物面，缺省=只呈现真实存在的数据；没有数据就诚实显示没有。
  禁止假模板卡、假历史账、幽灵词条、占位假数字；空态不得冒充有内容。
- **本仓落点**：
  - 投影/统计只来自真实账目源（`opslog`、`runtimestore`、`eventbus` 归档、对象库），不推算、不脑补；
  - 缺席=显式空态/`null`/「缺席」词形（如 `apiserver` 未装配能力返回 503，run 无节点=零投影）；
  - LLM/判决产物只依据真实输入，被审物不可读=显式占位（`approvaldiff` 的 subject 占位先例）；
  - 修复方向=修数据链（投影注册/心跳回写/快照字段补全），**不是**展示侧造数兜底。
- **判据**：任一展示数值可溯源到真实账目源；展示层零硬编码示例数据/零 mock 充数（fixtures 仅测试）；
  空态语义=真实缺席且可见；LLM 产物含显式不可得占位。

### R-ENG-11 仓库外补丁目录禁止（最终一致性）

- **规则**：一切代码/文档修改直接落各自主仓；禁止在仓库外建「补丁/暂存/待合并」目录
  （`_fixNNN/`、`patch-work/`、`stash-dir/` 等）。仓库工作树=唯一事实源；历史只住 git 与 sqlite 账。
- **本仓落点**：开发在 `worktrees/issue-<N>` 隔离分支进行，改动直接 commit；临时文件只进仓库内
  `tmp/` 且不入库、用完即删（R-ENG-8）；不建仓外补丁目录再倒灌。
- **checker**：agent 侧自查（`git rev-parse --show-toplevel` 确认在仓内；仓外零补丁词形目录）。
- **判据**：仓外零 `_fix*`/`patch*` 词形目录；每笔落仓修改有 git commit 锚；历史可由 git log /
  sqlite 账双面回查。

相关但不在本 issue 三条内的邻近约束：R-ENG-6（agent 分支与 worktree 规约）、R-ENG-8（临时文件规约）、
R-DOC-5（双仓承载）、R-DOC-6（文档元数据侧车）。

## 5. 模块依赖图（谁依赖谁；禁止反向依赖）

### 5.1 分层依赖（自上而下，箭头=import 方向）

```
cmd/cored（唯一装配点，import 全部实现包）
   │
   ├── internal/apiserver（HTTP/WS 读面 + 写入口）
   │        └── apply / workflow / scheduler / proposal / intake / flowbind / ...（编排面）
   │
   ├── internal/workflow ──→ contextidx / eventbus / runtimestore / scheme
   ├── internal/scheduler ─→ workflow / eventbus / repository / runtimestore / opslog / scheme
   ├── internal/apply ─────→ repository / permission / scheme / draft / eventbus / opslog / docrepo / scheduler
   ├── internal/flowbind ──→ apply / repository / runtimestore / eventbus / eventscope / opslog / scheme
   ├── internal/proposal ──→ apply / contextidx / eventbus / flowbind / opslog / repository / scheme
   ├── internal/intake ────→ apply / docrepo / permission / repository / runtimestore / scheme
   │
   ├── 事件源（ghwatch / watchsrc / patrol / heartbeat / metricsrc / sessionliveness / timersched）
   │        └──→ eventbus / scheme（+ connectors 契约；timersched 另依赖 workflow 触发面）
   │
   ├── internal/repository ─→ scheme / opslog（存储适配层）
   ├── internal/contextidx ─→ eventbus / repository（索引数据面）
   ├── internal/docrepo ────→ eventbus / opslog / permission
   │
   ├── 叶子包（零 internal 依赖）：scheme / eventscope / draft / runtimestore / brand / skill /
   │     workservice / refresolve / usersys / nodeexecute / hostprog / i18n / sessiontools / webdistsync
   │
   └── connectors/*（驱动与 Ops 契约；只依赖 connectors 契约包与 internal/workservice；
        codeaudit/docsdocs 额外依赖 repository / scheme 基础设施）
```

### 5.2 依赖方向规则（机读可查）

1. **`cmd/` 只做装配**：除 `cmd/cored` 外，命令不得 import 实现包；`cmd/corectl` 是纯 HTTP 客户端，
   `cmd/cored-lint` 只 import `repository`/`scheme` 做只读 lint，`cmd/igniter` 只做进程点火。
2. **`repository` 不知道上层**：不得 import `apply`/`workflow`/`scheduler`/`apiserver`；存储层只懂
   对象与版本，不懂业务编排。
3. **`eventbus` 只是传输**：不得 import `workflow`/`scheduler`/`apply`；订阅与派发由 `TriggerHub`
   与装配层完成。
4. **`contextidx` 不反向依赖 `workflow`**：`workflow` 依赖 `contextidx` 做上下文/索引；索引数据面
   不得 import 引擎。
5. **`connectors/` 不 import 引擎包**：驱动不得 import `apply`/`workflow`/`apiserver` 等；只允许
   `connectors` 契约包、`internal/workservice`（六面体类型）与 `repository`/`scheme` 基础设施。
   依赖方向恒为「用法仓 → 本仓」。
6. **叶子包零内部依赖**（或仅基础设施）：`scheme`、`eventscope`、`draft`、`runtimestore`、`brand`、
   `skill`、`workservice`、`refresolve`、`usersys`、`nodeexecute`、`hostprog`、`i18n`、`sessiontools`、
   `webdistsync`。新增叶子依赖会破坏可测试性与装配顺序，评审时按红线对待。

自检命令（仓根）：

```bash
# 列出每个 internal 包 import 了哪些内部包（人工核对方向）
/usr/local/go/bin/go list -f '{{.ImportPath}} {{join .Imports " "}}' ./internal/... \
  | sed 's#github.com/friddle-self-recursive-agent/core_system_workservice/##g'

# 反向依赖直查（应为空）
/usr/local/go/bin/go list -f '{{.ImportPath}}: {{join .Imports " "}}' ./internal/repository \
  | grep -E 'internal/(apply|workflow|scheduler|apiserver)'
```

> `go build` 本身只能拦「循环依赖」；上表是**方向**约束（单向但不成环的反向 import 编译不会报错），
> 因此靠评审 + 上述直查命令守。

### 5.3 装配顺序（cored 启动）

`main.go` 的装配顺序即依赖顺序：flag 解析 + Scheme 载入自检 → `openStores`（ops DB / 运行态投影 /
秘密库 / 文档库 / 上下文索引）→ EventBus → 写路径 Apply（permission/draft/scheduler/docrepo）→
Workflow（RunLog / Advancer / TriggerHub 与各桥）→ 事件源（ghwatch/patrol/heartbeat/watchsrc/
metricsrc/timersched/sessionliveness）→ APIServer（读面 + 可选写面）→ hostprog 监护 → 恢复扫描。
任一装配失败=启动失败（显式），不降级冒充。

## 6. 扩展指南（新代码放哪）

| 要加什么 | 放哪 | 约束 |
|---|---|---|
| 新事件源 | `internal/<capability>/`，订阅 `eventbus`，`scheme.eventTypes` 注册开关 | 未注册=不启动；source 服务侧判定；同一条总线主干零旁路 |
| 新 Workflow 节点能力 | `internal/workflow/`（迁移/执行语义）+ `cmd/cored/*_bridge.go`（装配） | 迁移必须查表；挂起/回执显式，缺口可见 |
| 新外部系统驱动 | 优先部署侧用法仓；builtin 才放 `connectors/<name>/` | 五方法幂等 + ConnectorScheme；不 import 引擎包 |
| 新 ConnectorOps 通道实现 | 非 builtin 不内嵌 binary；通道 cli/http 均合法（mode 声明值） | 见 §6.1 内嵌/分离规则 |

### 6.1 Connector 内嵌/分离规则（2026-12-05 用户裁定更正）

ConnectorOps 通道实现按「谁能内嵌进 cored」划一条线，语义按归属判定，**不按仓库名前缀判定**：

1. **builtin connector 内嵌 cored binary**：仓内 `connectors/<name>/` 声明为 builtin 的驱动
   编译进 cored（当前：ldap-cli / feishu / mail / k8s / docker / ssh / pve / onedev 等 builtin 面）。
2. **非 builtin 的 ConnectorOps 实现代码不进 cored binary**——包括以 submodule / import /
   进程托管等方式间接内嵌；但其**调用不限 http 一条路**：Ops 双通道（cli|http）均合法——
   **cli 通道=cored 进程内经本机命令行调用外部工具**（connectops-gh cli 模式即此词形），
   http 通道=独立 pod 服务消费。通道选择是 ConnectorOps `mode` 声明值（R-ENG-4：改声明
   免改代码），不是架构红线。
3. **判定依据是归属不是前缀**："不是只有 stand-*"。任何归属为外部业务系统的 ConnectorOps
   实现不内嵌；只有 core 本体自带的 builtin 驱动内嵌。
4. **更新解耦是偏好不是强制通道**：http/独立发版便于解耦升级；cli 通道（本机 cli 已装）
   同样合规——cli 缺席（如部署机未装 gh）=通道缺口，部署侧补装 cli 或声明切 http，
   属部署配置而非架构违规。存量违规（usersysso 内嵌，属 stand-user-system）按
   stand-user-system#4 拆除，作为本规则首个整改项。
| 新 HTTP 面 | `internal/apiserver/routes_*.go` + `web/src/screens/` 对应屏 | 只读缺省；写只经 apply；缺席=503/405 显式 |
| 新文档/对象类型 | 先改 `core_design/core/scheme.yaml`（声明），再在本仓消费 | 本仓不定义类型；`scheme.ValidateDoc` 即准入 |
| 新前端页面 | `web/src/screens/<name>.js` + `web/src/main.js` 注册路由 | 人话词形（R-UX）；空态诚实；测试进 `web/test/` |

## 7. 阅读顺序（新人/agent）

1. 本文件 §1–§2（系统位置与分层）→ `docs/code-index.md`（找入口）。
2. `cmd/cored/main.go` 头注 + 装配段（看一个进程如何把各面包起来）。
3. 按任务选链路：
   - 写文档/对象 → `internal/apply/apply.go` → `internal/repository/repository.go`
   - 事件/触发 → `internal/eventbus/eventbus.go` → `internal/workflow/trigger.go` → `run.go` → `advance.go`
   - 执行/连接器 → `connectors/connector.go` → `internal/flowbind/` → `cmd/cored/ops_bridge.go`
   - 读面/控制台 → `internal/apiserver/server.go` → `web/src/main.js` → `web/src/screens/`
4. 声明面口径：`core_design/concepts/{apply,event,workflow,task-scheme,connector,workservice}.md`；
   落地判据：`core_system_instance/runtime/{cored-bridge,workflow-runtime,ops-log}.md`。
