# #447 文档补齐交付账（epic 索引）

> 本页=epic #447 的交付索引与核对留痕，不是概念/实例规则本体（R-DOC-12 文档先行注记见下）。规则本体按分层落点分别住在 core_design（概念层）与 core_system_instance（实例层），本页只链接不复制条款。

## 文档先行核对（R-DOC-12 / R-ENG-23）
- **概念层在册核对**：core_design 既有 `concepts/session.md`、`concepts/task-scheduler.md`、`concepts/spawn-bridge-addr.md`、`concepts/notification.md`、`concepts/ops-interface.md`、`rule/rule_ux.md` 均在册；本次为**补定义模型空缺**，不覆盖、不删改既有条款。
- **实例层在册核对**：core_system_instance 既有 `runtime/task-scheduler.md`、`runtime/cored-bridge.md`、`runtime/feishu-notify.md` 在册；本次补的是**现行参数/拓扑/手册**，与既有文档互指不重复。
- **冲突处置（已收敛，无遗留）**：
  1. 早期草稿引用 `R-UX-15`（当前 main 无此号）→ 改为 `R-UX-14`（`rule_ux.md` 在册），并保留 `R-UX-16` 四模式权威锚。
  2. 早期草稿引用 `rule/ops-interface.md`（main 无此路径）→ 改为 `concepts/ops-interface.md`。
  3. 早期草稿探活命令含客户端主体声明头 → 与 #453 用户裁定（证书只做传输完整性、主体由认证层注入，permission.md 规则 8）冲突 → 删除该头，改为 Bearer token + `/v1/workflows/runs/{run}/trace`。
  4. issue 原文 `secret://` 与代码权威前缀 `secret:`（provider.md 规则 2）不一致 → 正文以 `secret:` 为准并注明二者同指引用式取值。
  5. 真实地址/域名 → R-PUB-1 占位符化，真值留部署侧。

## 交付清单（概念层 → core_design/rule/）
| 篇 | 概念模型 | 实例互指 |
|---|---|---|
| 1 | `install-standard.md` | `runtime/install.md` |
| 2 | `scheduler-model.md` | `runtime/scheduler-params.md` |
| 3 | `spawn-bridge.md` | `runtime/deploy-topology.md`；`concepts/spawn-bridge-addr.md` |
| 4 | `notify-approval-interface.md` | `runtime/notify-feishu-instance.md` |
| 5 | `gh-loop.md` | `runtime/gh-loop-ops.md` |
| 6 | `security-secrets.md` | `impl/secretstore-ops.md` |
| 7 | `session-lifecycle.md` | `runtime/chat-modes-instance.md` |

每篇同目录带 `.metadatainfo` 侧车（R-DOC-6）；概念层只写定义与模型，参数/手册一律在实例层。

终态制：本文档只展示最终结果，变更历史只在 git 历史。
