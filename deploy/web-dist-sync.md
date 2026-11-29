# 前端 dist 同步闸 + 已实现未上 GUI 对账（issue #110，2026-11-29）

## 1. 为什么需要闸

用户实证（2026-11-29）：点击 workflow run 节点看不到「结果文档 / 会话 / 日志」三层。三查结论：

1. **issue 已提已实现**：#80「workflow run 详情重构：点节点看结果文档+只读会话+日志三层」— CLOSED；
2. **源码已实现**：`web/src/screens/workflow-parts.js` 有 `wfNodeDrawerHtml`/`wfNodeDocAnchors` + `data-rn-sess`/`data-rn-logs` 三层抽屉，`test/w5run_*` 全绿；
3. **部署面没更新**：dsh 挂载的 `core_system_dsh_plugin/core_system/web/dist/console.js` 是 11-28 20:50 旧产物（942KB，零 `data-rn-logs`）。

即：**源码上线 ≠ 部署面更新**。旧关闭条件「源码测试全绿」不足以证明交付，必须补闸。

本轮临时修复已做（用户实证记录）：`npm run build`（web HEAD `b30dfdf`）→ 新 dist md5 `a0f81cc2` → 覆盖部署面（备份旧产物）→ 重启 dsh → 部署 dist 命中 `data-rn-logs`×2。本文件把这套手工动作固化为幂等、可 dry-run、留痕的硬机制，防复发。

## 2. 同步闸机制

执行体：`deploy/web-dist-sync.sh`（本目录），判定核心：`internal/webdistsync`（Go 单测钉死幂等/备份命名/审计字段）。

```
web/** 变更合入 main
  → npm run build（web/dist/console.js + console.css）
  → md5 集合指纹比对（源 vs dsh 挂载 dist）
      ├─ 全一致 → noop：不动 dist、不重载（幂等）
      └─ 有差异 → 备份旧 dist（时间戳+源指纹短号）
                → 同步变更产物
                → 同步后 md5 校验（不一致 fail-loud + 回滚提示）
                → 重载 dsh（systemctl restart dsh-core-system）
                → 特征词检查（缺词告警）
                → 审计行落盘（JSON 单行 + syslog）
```

**幂等**：md5 相同不动（不备份、不重启）；重复执行安全。
**dry-run**：`--dry-run` 仍 build（否则比对陈旧产物），打印逐产物 md5、备份目录、重载命令、计划审计行，**不写盘/不重载/不落审计**。
**留痕**：`deploy/web-dist-sync.log` 一行一事件（event/at/action/source_md5/target_md5_before/after/source_commit/dry_run/detail），并进 syslog。
**失败显式告警**：build / 备份 / 同步 / 校验 / 重载任一失败 → stderr `[ALERT]` + `logger -p user.err` + `failed` 审计行 + 非 0 退出；对象保持「旧 dist 不被破坏」或给出回滚路径。

用法（CI/Apply 节点直接调用，全部参数可 env 注入）：

```bash
bash deploy/web-dist-sync.sh --dry-run   # 验证：md5 比对 + 备份/重启/留痕计划
bash deploy/web-dist-sync.sh             # 实做：build+比对+备份+同步+重载+留痕
```

关键 env：`WEB_DIR` / `DEPLOY_DIST_DIR`（默认 `<workspace>/core_system_dsh_plugin/core_system/web/dist`）/ `BACKUP_ROOT` / `AUDIT_LOG` / `RELOAD_CMD` / `ARTIFACTS` / `FEATURE_WORDS` / `SOURCE_COMMIT` / `SKIP_BUILD`（仅本地验证编排用，实做禁止）。

### CI / Apply 节点接线建议

- **CI 侧**：`web/**` 路径触发的 workflow 在 `npm ci && npm run build` 之后加一步
  `bash deploy/web-dist-sync.sh --dry-run` 作为 PR 闸（只验不写）；合入 main 后
  在部署机执行无 `--dry-run` 的同脚本完成实同步。
- **Apply 侧**：把 `bash deploy/web-dist-sync.sh` 作为 dsh 插件/部署节点的一个
  Apply 动作（env 注入 `DEPLOY_DIST_DIR` / `RELOAD_CMD`），审计行走 `AUDIT_LOG`
  回读即「同步事件/审计行」证据。重复 Apply 自动幂等。

## 3. 已实现未上 GUI 对账清单

状态口径：`源码`=代码是否已实现；`dist 特征词`=部署面产物是否含该批次特征词；
`部署时间`=部署面实际更新时间（本仓不持有部署机日志，留部署侧回填）；
`GUI 复现`=是否在 core-agent GUI 实际点验（截图或 HTTP 取 dist 特征词）。

| issue | 前端批次 | 源码 | dist 特征词（建议锚） | 部署时间 | GUI 复现状态 |
|---|---|---|---|---|---|
| #80 | workflow run 详情三层（文档/会话/日志） | 已实现（CLOSED，`test/w5run_*` 全绿） | `data-rn-sess` / `data-rn-logs` / `data-rn-drawer`（doc 锚=`wfNodeDocAnchors`）；旧 dist 零 `data-rn-logs`，临时修复后 md5 `a0f81cc2` 命中×2 | 旧产物 11-28 20:50；本轮临时同步已覆盖（需部署侧回填精确时刻） | **待用户点验**：打开 run 详情点节点确认三层；同步闸已就绪可复核 md5/特征词 |
| #77 / #96 / #105 | 首页 | 已实现（批次合入） | 待定义首页批次特征词（对账时逐条补锚） | 待部署侧回填 | 待复现（GUI 截图或 HTTP 取 dist） |
| #68 / #84 | chat | 已实现（批次合入） | 待定义 chat 批次特征词 | 待部署侧回填 | 待复现 |
| #74 / #75 | obj / tree / tags | 已实现（批次合入） | 待定义 obj/tree/tags 批次特征词 | 待部署侧回填 | 待复现 |
| #91 | run 身份 | 已实现（批次合入） | 待定义 run 身份特征词 | 待部署侧回填 | 待复现 |
| #95 | tags 假空态（三态：索引挂≠暂无标签） | 已实现（在 web HEAD `b30dfdf` 源码树） | 待定义标签三态特征词 | 待部署侧回填 | 待复现 |

> 说明：本仓只持有源码与同步闸，不持有部署机 journal / GUI 截图。表中「待部署侧回填」
> 是诚实留空位，不伪造 commit/时间/截图。对账动作：对每行跑一次
> `bash deploy/web-dist-sync.sh --dry-run`（看 md5 与特征词）+ GUI 点验，回填后本表即闭环。

## 4. 验收面（新增前端关闭条件）

用户裁决：**每次前端 issue 关闭条件增加「部署面 GUI 可复现」**（截图或 HTTP 取 dist 特征词），
不再只以源码测试全绿为准。GhIssueEvent 触发的前端批次须自带该验收项。

随代码落地的验收条款（可粘贴进 ServiceDesc `spec.ops[].job`）：

> 部署面复现验收项（#110）：凡涉及 `web/**` 的前端 issue，关闭前须在部署面 GUI 复现——截图或 HTTP 取 dist 特征词（如 #80 的 `data-rn-sess`/`data-rn-logs`/`data-rn-drawer` 三层抽屉锚），不再只以源码测试全绿为准；同步闸 `deploy/web-dist-sync.sh --dry-run` 可核 md5/备份/重载/留痕。

机读闸（本仓 `cmd/cored`，追加式 opt-in，不碰既有三闸与在册声明）：

- `LintDeployReproAcceptance(service, op, job)`：单核「部署面复现」验收项词形在场；
- `LintFrontendBatchJob(service, op, job)`：既有三闸（build/push/交付）+ 本验收闸一次核完。

调用方对「涉及 `web/**` 的 GhIssueEvent 批次」在派发/验收前调用，缺口显式暴露
（fail-visible），由上层决定拦截或告警。上表第 4 列与第 6 列即该验收项的逐条证据位。

## 5. 验收对应

1. 同步闸脚本/节点在位且 `--dry-run` 可验证（md5 比对 + 备份目录 + 重载命令 + 计划审计行）——本目录脚本 + `internal/webdistsync` 单测；
2. 对账清单产出——第 3 节表（逐条状态，未验证项诚实留空）；
3. 用户点 workflow run 节点看三层——需部署面实同步后在 GUI 点验（本仓不持有 GUI，留用户在 core-agent 复核）；
4. GhIssueEvent 前端批次自带复现验收项——第 4 节条款 + `LintFrontendBatchJob` 机读闸。
