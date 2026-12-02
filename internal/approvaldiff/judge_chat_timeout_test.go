package approvaldiff

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// TestJudgeChatIndependentTimeoutExplicitEvent #231 建议②回归：judge 直调 LLM 必须有
// 独立预算，超时落显式事件 `judge stage=chat timeout`（不再只靠 300s judge ctx / 15min
// 外层挂起闸兜底），并带阶段失败留痕（stage=chat）——现场可直接定位「LLM 发车后挂死」。
// #204 口径保留：缺省 240s，测试用短预算注入，不误杀真实长调用。
func TestJudgeChatIndependentTimeoutExplicitEvent(t *testing.T) {
	repo := newPlanRepoStub()
	// 挂死网关：响应慢于 chat 独立预算（模拟无回执的 LLM 连接）；到点后服务端自然收尾，
	// 不在 httptest.Close 里留活动连接（避免用例尾 5s 等待）。
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		http.Error(w, "slow", http.StatusGatewayTimeout)
	}))
	t.Cleanup(slow.Close)
	provider := fmt.Sprintf(`apiVersion: core/v1
kind: Provider
metadata: {name: openai-default, scope: global}
spec:
  config:
    baseUrl: %s
    modelTiers: {low: test-model}
`, slow.URL)
	if _, _, err := repo.Write(context.Background(), &repository.Object{
		Kind: "Provider", Scope: "global", Name: "openai-default", Content: []byte(provider),
	}, "test", "judge-chat-timeout"); err != nil {
		t.Fatal(err)
	}
	// 回评/事件外呼走桩（零 GitHub 外呼）；本用例只验证 chat 段预算。
	stubGH40(t, `[]`, `[]`)

	memo := workflow.NewRunMemo()
	memo.Set(231, "op:issue-list", `[{"key":"5","title":"执行面空转"}]`)
	var mu sync.Mutex
	var logs []string
	g := &Generator{
		Repo: repo, Timeout: 2 * time.Second,
		Sleep: func(time.Duration) {}, // 退避零延时（否则失败重试 3s+6s 拖慢用例）
		Logf: func(f string, a ...any) {
			mu.Lock()
			logs = append(logs, fmt.Sprintf(f, a...))
			mu.Unlock()
		},
	}
	r := &Runner{G: g, Memo: memo, HandlingStatusTimeout: 2 * time.Second, ChatTimeout: 150 * time.Millisecond}

	start := time.Now()
	decision, err := r.runJudge(workflow.RunRecord{Run: 231, Workflow: "gh-issue-trigger",
		Involved: "Repository/global/core_system_workservice"},
		workflow.NodeView{Name: "batch-judge", Op: "judge-issues-batch"})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatalf("chat 挂死应显式失败（不静默挂起），得 decision=%q err=nil", decision)
	}
	if !strings.Contains(err.Error(), "LLM 调用超时") {
		t.Fatalf("失败原因应显式写 LLM 超时，得 %v", err)
	}
	if decision != "" {
		t.Fatalf("超时不得产出判断词（不编造判决），得 %q", decision)
	}
	// 独立预算 150ms + 重试（零退避）应远小于 judge 300s ctx / 外层挂起闸。
	if elapsed > 3*time.Second {
		t.Fatalf("chat 超时未按独立预算收敛，耗时 %s", elapsed)
	}
	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()
	for _, want := range []string{
		"judge stage=chat start",
		"judge stage=chat done",
		"timeout=true",
		"judge stage=chat timeout",
		"budget=150ms",
		"judge fail", // RunInner 之外的 runJudge defer 留痕（stage 见下）
		"stage=chat",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("trace 缺 %q；logs=\n%s", want, joined)
		}
	}
}
