// trigger330_test.go —— 接单延迟验收（issue #330 判据④）：新 issue 从 open 到首条消费 run
// <10 分钟的实现面=事件驱动（ghwatch 内置轮询即产 GhIssueEvent → dispatch 表直投
// gh-issue-trigger），不是 1h timer 全量重扫（权威 workflow YAML 在实例仓，引擎仓改不了；
// 事件路径 1m 轮询天然 <10min，timer 只留兜底）。
//
// 2026-12-31 收口：ghIssueWatch 默认不再内置（见 ghissuewatch_org349_test.go）——
// 轮询节奏声明移到启用实例的部署 scheme。本测试保留把事件路由两条声明钉在
// default_scheme.yaml 上，确保实例显式声明 ghIssueWatch 后接单路径即刻生效：
//   ① GhIssueEvent 事件行 dedup/route 直投 workflows/gh-issue-trigger；
//   ② dispatch 行：GhIssueEvent → gh-issue-trigger 即时入口在册。
package setup

import (
	"os"
	"strings"
	"testing"
)

func TestGhIssueTriggerEventDrivenPickup330(t *testing.T) {
	raw, err := os.ReadFile("default_scheme.yaml")
	if err != nil {
		t.Fatalf("读取 default_scheme.yaml: %v", err)
	}
	s := string(raw)
	// ① 事件行：GhIssueEvent → workflows/gh-issue-trigger（dedup 形态与 ghwatch 同源）。
	if !strings.Contains(s, `dedup: "gh-issue:<repo>:<num>", route: workflows/gh-issue-trigger`) {
		t.Fatal("GhIssueEvent 事件行应直投 workflows/gh-issue-trigger（事件驱动接单）——声明漂移会把新 issue 接单退回 hourly timer")
	}
	// ② dispatch 行：GhIssueEvent → gh-issue-trigger（双入口的即时半边在册）。
	if !strings.Contains(s, "on: GhIssueEvent") || !strings.Contains(s, "dispatch: workflows/gh-issue-trigger") {
		t.Fatal("dispatch 表应含 GhIssueEvent → gh-issue-trigger 即时入口")
	}
}
