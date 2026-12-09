# usageplugin —— session-stats/v1 运行面消费（issue #214）

本包是 devops usage 追踪 plugin 的运行侧最小面：经 `connectops-magpie` 的只读
ConnectorOps 消费 `Interface/builtin/connector/session-stats`。声明终稿与回执词形的
权威源在 core_design：

- `systems/builtin/connector/interfaces/session-stats.yaml`（契约 op 面）
- `systems/builtin/connector/docs/session-stats-protocol.md`（api 通道字面协议）

## 消费的 op

| op | 用途 | 读面 | 回执词形 |
|---|---|---|---|
| `session-summary` | console 会话统计窗口汇总 | `GET /v1/usage/summary?window=&scope=` | `{sessions, tokens:{in,out}, byModel, durationP50/P95, stopReasons}` |
| `session-usage` | 单会话用量分组/深链 | `GET /v1/usage/session?ref=` | `{promptTokens, completionTokens, totalTokens, model, elapsedMs}` |

`window ∈ 1h|24h|7d|30d`（缺省 `24h`）；`scope` 可选。两 op 均只读，零写零探测。

## 三态开关（system template 勾选 → 运行面行为）

三态声明在 core_design 的 system template（`requires[].level`）；本包的运行镜像首先是
页面开关 `Plugin.enabled`（对应 `pages.devops-usage defaultOn:false`），未开启即
`ShouldFetch()==false`：

| 声明态 | 运行面 | 展示 |
|---|---|---|
| `must` | 页面开启后取数；实现缺席应显式暴露 | 汇总卡 / usage 卡；缺席=error 空态 |
| `optional` | 页面开启后取数；实现缺席不报错 | 诚实空态「统计未启用」 |
| `disable`（未勾选） | 不开启统计能力 | 零连接器调用、零展示 |

页面自身仍是 `defaultOn:false`（缺省关）；关闭态下 `ReadSummary`/`ReadUsage` 直接返回
`off`，不会触达任何连接器。

## 判据

- `disable`/关态：`/v1/usage/summary` 返回 `{state:"off"}`，invoker 零调用。
- `optional` 缺席：连接器为 nil 时返回 `{state:"empty", reason:"magpie 连接器未装配"}`。
- 回执错误信封 `{error:string}`：返回 `{state:"error", reason:...}`，不冒充空/零。
- Lint R1：`connectops-magpie` 的 `implements` / `ops` 与 interface 契约对账（见
  `internal/repository/opsiface_lint.go`）。
