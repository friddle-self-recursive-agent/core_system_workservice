# ChangePlan · 系统变更

Chat、任务和控制台使用同一套预览与确认逻辑。命令按当前登记状态生成计划，展示依赖影响、阻塞项与确认摘要。把原命令的 `--plan` 改为 `--confirm=<完整摘要>` 并保留相同声明后执行。对象版本或输入改变时重新预览。在命令前加 `/task` 可以同时保留任务回执。

```text
/init system shop --plan
/task /import system shop --repo=shop --plan
/update system shop --plan
kind: ServiceDesc
spec:
  goalRef: shop/docs/goal.md
  descRef: shop/docs/desc.md
  schemeRef: SystemScheme/shop/production
/rename system shop --to=shop-next --plan
/sync system shop --plan
/refresh system shop --plan
/refresh system * --group=short-drama --plan
/refresh system shop --force --plan
/publish system shop --plan
/state system shop --state=disable --plan
/state system shop --state=predelete --plan
/delete system shop --plan
/replace Provider/global/elk Provider/global/clickhouse --plan
/delete Provider/global/elk --plan
```

每次发送一条命令。导入现有服务时，在 init 或 import 第一行之后提交 YAML 声明，或选用管理员预先通过 `--code-repo` 绑定的同名 Git 仓库。仓库导入读取已提交的 `systems/<name>/cored.json` 或 `system.yaml`。publish 将经过脱敏检查的系统声明清单提交并推送至对应 Git 分支，保留运行配置与凭据在部署环境中。部署由单独的工作流阶段负责。

更名命令的 `--to` 是新系统名；API 使用 `{"operation":"rename","system":"shop","replacement":"shop-next"}`。预览会列出原 `ServiceDesc` 身份、将迁移或改写的现行对象、引用和阻塞项，并生成 digest。核对后以相同请求加 `confirm: <digest>`，或把 Chat 命令的 `--plan` 换成 `--confirm=<完整摘要>`。更名不接受新的声明正文，也不支持 `/task` 附加任务；若原对象或目标占用在预览后发生变化，须重新预览。

ChangePlan 只负责一次系统变更的规划、阶段、审批、执行回执与系统循环状态，不定义报告状态。计划的 `spec.reports` 引用运行时报告（DiffReport、BugReport、AssistantReport、PrecheckReport、AcceptanceReport 等），`spec.wave` 记录同步波次，`spec.environments` 记录所引用的环境文档与环境状态；`systemLoop` 记录队列位置、合并修订数、最新修订与环境状态标注。系统进入 `waiting` 时合并待同步修订且不派发阶段；调度器按 `sync_flow_policy` 的 `maxSyncing`、队列顺序与波次门禁（包含集成验收报告）将其提升为 `syncing`。一批文档变更只合并为一轮计划输入。

[系统状态与切换规则](system-lifecycle.md)决定是否执行。`depending` 表示目标系统正在等待其他系统按指定版本协助，状态回执与计划携带 `assistVersion` 和 `assistDependsOn`；协助完成后由 `assistance` 流程写入新的 `syncing` 计划。默认自动批准。管理员在「系统管理 → 变更计划」可以逐阶段批准，也可以选择「全部审核通过」，核对当前系统、计划版本与剩余阶段后一次确认。执行仍按阶段顺序进行，遇到失败或新计划时，未执行的批准失效。验证工作流收敛后，兼容的 Provider 绑定可以单独批准迁移，并再次同步文档。迁移只编辑已识别的引用，保留原 Provider。尚存活动引用时无法删除它。系统最终删除保留登记和历史，不销毁外部服务。

`/sync system * --plan` 覆盖所有登记系统、仅有来源索引的系统和共享资源作用域。同步提取当前可核实的对象、来源、声明、依赖、事件和版本差异，按概念维护页面。受管正文经过人工编辑时，整批停止覆盖。原始正文不被改写。MariaDB 实例也可在受信任部署环境执行 `cored documents sync --scheme FILE --system '*'` 预览，再追加 `--confirm DIGEST`。CLI 通过文档事务和 ChangePlan 留痕，不向常驻进程的事件总线补发事件。
