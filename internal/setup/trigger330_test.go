// trigger330_test.go —— 接单延迟验收（issue #330 判据④）：新 issue 从 open 到首条消费 run
// <10 分钟的实现面=事件驱动（ghwatch 内置轮询即产 GhIssueEvent → dispatch 表直投
// gh-issue-trigger），不是 1h timer 全量重扫（权威 workflow YAML 在实例仓，引擎仓改不了；
// 事件路径 1m 轮询天然 <10min，timer 只留兜底）。
//
// 本测试把两条声明钉在 default_scheme.yaml 上，防声明漂移把接单路径退回 hourly timer：
//   ① GhIssueEvent 事件行 dedup/route 直投 workflows/gh-issue-trigger；
//   ② ghIssueWatch.interval ≤ 10m（内置轮询=接单节奏，缺省 1m）。
package setup

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestGhIssueTriggerEventDrivenPickup330(t *testing.T) {
	raw, err := os.ReadFile("default_scheme.yaml")
	if err != nil {
		t.Fatalf("读取 default_scheme.yaml: %v", err)
	}
	s := string(raw)
	// ① 事件行：GhIssueEvent → workflows/gh-issue-trigger（dedup 词形与 ghwatch 同源）。
	if !strings.Contains(s, `dedup: "gh-issue:<repo>:<num>", route: workflows/gh-issue-trigger`) {
		t.Fatal("GhIssueEvent 事件行应直投 workflows/gh-issue-trigger（事件驱动接单）——声明漂移会把新 issue 接单退回 hourly timer")
	}
	// ② dispatch 行：GhIssueEvent → gh-issue-trigger（双入口的即时半边在册）。
	if !strings.Contains(s, "on: GhIssueEvent") || !strings.Contains(s, "dispatch: workflows/gh-issue-trigger") {
		t.Fatal("dispatch 表应含 GhIssueEvent → gh-issue-trigger 即时入口")
	}
	// ③ ghIssueWatch 轮询间隔 ≤10m（接单延迟上界=轮询间隔）。
	interval := ghIssueWatchInterval330(t, s)
	if interval <= 0 || interval > 10*time.Minute {
		t.Fatalf("ghIssueWatch.interval 应在 (0,10m]（事件驱动接单节奏），得 %v", interval)
	}
}

// ghIssueWatchInterval330 从 scheme yaml 文本提取 ghIssueWatch.interval（Go duration）。
func ghIssueWatchInterval330(t *testing.T, s string) time.Duration {
	t.Helper()
	const key = "ghIssueWatch:"
	idx := strings.Index(s, key)
	if idx < 0 {
		t.Fatal("default_scheme.yaml 缺 ghIssueWatch 段（事件源关断=接单黑洞）")
	}
	for _, line := range strings.Split(s[idx:], "\n")[1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(line, "      ") {
			break // 出段
		}
		if v, ok := strings.CutPrefix(trimmed, "interval:"); ok {
			v = strings.TrimSpace(strings.SplitN(v, "#", 2)[0])
			d, err := time.ParseDuration(v)
			if err != nil {
				t.Fatalf("ghIssueWatch.interval 不可解析: %v", err)
			}
			return d
		}
	}
	t.Fatal("ghIssueWatch 段缺 interval 行（缺省关断=零轮询）")
	return 0
}
