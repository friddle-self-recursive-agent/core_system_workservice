# core_system_workservice — 核心代码

> **品牌条款（#60，2026-11-29 用户裁决）**：**Fio（friddle-self-recursive-agent）** = friddle-self-recursive-agent 体系的品牌名 + agent 对象标准名。书面语首次出现写全称，后文用 Fio（品牌词不翻译）。对象命名族=Fio / Fio-<role>（Fio-dev、Fio-loop）。自我认知：内置 agent 被问及自身身份时按品牌名+全称回答——Go 侧唯一源 `internal/brand`（`brand.Self` 预插 system prompt 与 service-session briefing），Web 侧唯一源 `web/src/core/brand.js`（UI 品牌面/字典同形）。技术标识（`core-headless` 对象名、`CoreConsoleWeb` 全局、`data-core-console` 容器约定）非品牌词，保留旧名兼容 run 留痕 / involved 引用与插件契约，投影面双读。

> 三仓之一：声明在 [core_system](https://github.com/friddle-self-recursive-agent/core_system)（ServiceDesc），实现形式在 [core_system_instance](https://github.com/friddle-self-recursive-agent/core_system_instance)（ServiceInstance），**本仓放代码**：Igniter、Core 进程（cored）、dsh 插件、内置 Connector。builtin 系统=代码+connector 内置（R1.3），即本仓。

## 文档

- [docs/code-index.md](docs/code-index.md) —— 代码索引：`cmd/` 入口、`internal/` 40 包按能力分组
  （每包一句话职责 + 关键文件）、`web/` 屏幕分簇、`connectors/`、`deploy/`。
- [docs/architecture.md](docs/architecture.md) —— 架构设计：intent/agent/scheme/code 分层、
  GhIssueEvent → run 投影 → console 数据流、R-ENG-7/9/11 不变量、模块依赖方向与禁反向依赖。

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
  apply/         唯一写路径：scheme 准入→权限准入→乐观锁→git commit + ops DB 双写 + DocApplied 必发
  draft/         草稿缓存（编辑与发布分离：代改代审先落稿，apply 落真实差异后清空）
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

**clone 后初始化**：`git submodule update --init --recursive`（CI/build 同此步，随后 `go build ./... && go vet ./... && go test ./...`；非 Mac 开发机跑测试需带 `CORE_SYSTEM_SCHEME=<本机>/core_design/core/scheme.yaml`——测试缺省词形是 Mac 布局绝对路径，env 覆盖为既有契约）。三条 submodule 均为**不带 go.mod 的 Go 源码镜像**，纳入主仓同一 Go module 编译；自带 go.mod 会让主仓 `./...` 跳过该包、破坏编译，不要加。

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

- **`run`（事件投影为 `targetRun`）> 0 是一等锚**：按 run 序号直接定位并只作用该 run，调用方**不必**知道 `involved` 的 `Workflow/<scope>/<name>` 三段词形；`involved` 省略/空/非该词形均不阻断定向（per-run 批准语义上完全成立）。仅当 `involved` 恰为合法 Workflow 锚时，退化为一致性校验——与命中 run 的 `workflow` 不符=不作用。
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
落一行 `rev=新 rv` / `fieldManager=本次写者` / `at=落库时刻` / `content=该版正文逐字节`。
因此对象现值 rv=N 时账面恰有 rev=1..N 全行，不存在「最新一次改动查不到」的缺口。

明确不落账的写路径（口径边界，均**未产生新版本**，不属漏账）：
- `noop`（幂等重入：内容规范文本与现行一致）与 `conflict`（乐观锁失败）：无新版本产生；
- 种子导入（`SeedFromLayout`）：导入对象自**导入版本**起算一行（`fieldManager=seed:import`），
  导入前的历史版本正文布局未提供，不伪造占位行；
- 删除（`delete`）：被删版本在写入时已落账，删除不再重复插同 rev 行（历史库无账行时补兜底行）。

元数据显示：`创建` 取逐次账最早一行时刻，`最近提交` 取最新一行时刻/写者（账按 rev 降序返回），
两端不取反，避免「创建晚于最近提交」的时间线倒挂（issue #23）。
