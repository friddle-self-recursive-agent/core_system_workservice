// llm_response353_test.go —— #353 P0 锚测：LLM 响应面（正文/结束因由/显式缺席因由）
// 与 usage 同点现采进调用前快照——judge 为什么这么判，从产物即可复盘。
package approvaldiff

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type responseRunStub struct {
	workflow.RunState
	responses []respCall
}

type respCall struct {
	node, kind, response, finishReason, absent string
}

func (s *responseRunStub) State() workflow.RunState { return s.RunState }

func (s *responseRunStub) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}
func (s *responseRunStub) AttachLLMSnapshot(int64, workflow.LLMSnapshot) bool { return true }
func (s *responseRunStub) AttachLLMResponse(run int64, node, kind, response, finishReason, absentWhy string) bool {
	s.responses = append(s.responses, respCall{node, kind, response, finishReason, absentWhy})
	return true
}

// 成功回执：正文+finish_reason 同点落账。
func Test353ResponseAndFinishReasonLandedAtCallPoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"判决：fix 下发"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3,"total_tokens":10}}`)
	}))
	defer srv.Close()

	stub := &responseRunStub{}
	g := &Generator{Runs: stub}
	r := &Runner{G: g, Runs: stub}
	run := workflow.RunRecord{Run: 9, Involved: "Repository/global/x#353"}
	node := workflow.NodeView{Name: "batch-judge", Op: "judge-issues-batch", Phase: "Analyzing"}
	ctx := r.withUsage(context.Background(), run, node, "judge", "gpt-low")
	if got := g.complete(ctx, providerCfg{BaseURL: srv.URL, Model: "gpt-low"}, "gpt-low", "sys", "user"); got != "判决：fix 下发" {
		t.Fatalf("chat=%q", got)
	}
	if len(stub.responses) != 1 {
		t.Fatalf("响应应同点现采一次，得 %d", len(stub.responses))
	}
	rc := stub.responses[0]
	if rc.node != "batch-judge" || rc.kind != "judge" || rc.response != "判决：fix 下发" || rc.finishReason != "stop" || rc.absent != "" {
		t.Fatalf("响应面词形不符：%+v", rc)
	}
}

// 失败回执：显式缺席因由落账（「有 prompt 无下文」不再是无记录哑面）。
func Test353FailureAbsentWhyLanded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		fmt.Fprint(w, `{"code":0,"choices":[]}`) // 瞬态词形——重试尽后返回失败
	}))
	defer srv.Close()

	stub := &responseRunStub{}
	g := &Generator{Runs: stub}
	r := &Runner{G: g, Runs: stub}
	run := workflow.RunRecord{Run: 10, Involved: "Repository/global/x#353"}
	node := workflow.NodeView{Name: "judge", Phase: "Analyzing"}
	ctx := r.withUsage(context.Background(), run, node, "judge", "m")
	out, err := g.chatErr(ctx, providerCfg{BaseURL: srv.URL, Model: "m"}, "m", "sys", "user")
	if out == "" && err == nil {
		t.Fatalf("失败词形应非空")
	}
	if len(stub.responses) == 0 {
		t.Fatalf("失败因由应落账（响应面缺席必须有因由）")
	}
	last := stub.responses[len(stub.responses)-1]
	if last.response != "" || last.absent == "" {
		t.Fatalf("失败词形应为显式缺席因由：%+v", last)
	}
}
