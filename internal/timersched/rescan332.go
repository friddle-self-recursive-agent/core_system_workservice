// rescan332.go —— trigger 全量重扫节律声明锚（issue #332 用户裁决：gh-issue-trigger
// 全量重扫 hourly→30min）。
//
// 权威声明面在实例仓（core_system_instance examples/workflows/gh-issue-trigger.yaml）：
// logSource.timer 与 triggers.timer 两段（enabled/interval/cron/resync）现声明 1h。本仓
// （引擎仓）不持有该对象声明，故本文件只做两件事：
//
//  1. 声明变更说明（改什么）：实例仓 gh-issue-trigger.yaml 四词同改 30m——
//     logSource.timer.interval: 1h→30m；logSource.timer.cron: "0 * * * *"→"*/30 * * * *"；
//     triggers.timer.interval: 1h→30m；triggers.timer.resync: 1h→30m（cron 同步改
//     "*/30 * * * *"）。事件驱动 1m 轮询（scheme runtime.ghIssueWatch.interval=1m）不动——
//     新 issue 接单仍走事件，全量重扫只是 level-triggered 兜底。
//
//  2. 生产检出修改路径（在哪改/何时生效）：115 生产 instance 检出面按上述词形改
//     gh-issue-trigger.yaml 后经巡检轮 /v1/apply 落库即生效（timersched 每拍现扫文档库
//     全部 Workflow 对象声明——落库即接管节律，重启不丢：last/next 续接在
//     runtimestore.rt_timer_states，issue #264 机制）。
//
// 本文件同时给出引擎侧推荐值常量（RecommendedRescanInterval）与接受度闸：调度器本就接受
// 任意合法 duration（ParseTimerDecl time.ParseDuration），30m 词形零代码即生效——常量的
// 价值是给部署侧 diff/巡检一个单一回锚，避免「1h 是不是故意配的」这类二义。
package timersched

import "time"

// RecommendedRescanInterval trigger 全量重扫推荐节律（issue #332 用户裁决 2026-12-07：
// hourly→30min；积压清空预测 3–5h→45min–1.5h 的下限达成前提之一——全量兜底半频化让
// 漏事件 issue 最多延迟 30m 入链）。
const RecommendedRescanInterval = 30 * time.Minute

// RecommendedRescanCron 与推荐节律同源的 cron 词形（timersched 按 interval 生效、cron
// 接受不解析——诚实降级口径下 cron 只是声明面可读性锚，但两词打架仍误导人读面，故同锚）。
const RecommendedRescanCron = "*/30 * * * *"
