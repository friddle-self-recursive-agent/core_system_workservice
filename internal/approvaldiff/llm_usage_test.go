// llm_usage_test.go —— #354 族1 采集接线验收：LLM 回执 usage 现采现存到调用前快照。
package approvaldiff

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type usageRunStub struct {
	workflow.RunState
	attached []workflow.LLMUsage
	snapNode string
}

func (s *usageRunStub) State() workflow.RunState { return s.RunState }

func (s *usageRunStub) JoinSnapshotOf(int64) (workflow.ChildOutcomeSnapshot, bool) {
	return workflow.ChildOutcomeSnapshot{}, false
}
func (s *usageRunStub) AttachLLMSnapshot(run int64, snap workflow.LLMSnapshot) bool {
	s.snapNode = snap.Node
	return true
}
func (s *usageRunStub) AttachLLMUsage(run int64, node, kind string, u workflow.LLMUsage) bool {
	s.attached = append(s.attached, u)
	return true
}

func Test354UsageCollectedAtLLMCallPoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":42,"completion_tokens":18,"total_tokens":60}}`)
	}))
	defer srv.Close()

	stub := &usageRunStub{}
	g := &Generator{Runs: stub}
	r := &Runner{G: g, Runs: stub}
	run := workflow.RunRecord{Run: 7, Involved: "Repository/global/x#354"}
	node := workflow.NodeView{Name: "judge", Op: "judge", Phase: "Analyzing"}

	// 调用前快照（同 landLLMSnapshot 口径）+ 绑定本调用点 collector。
	stub.AttachLLMSnapshot(run.Run, workflow.NewLLMSnapshot(node.Name, node.Phase, node.Op, "judge", "sys", "user", "m", "p", nil, nil))
	ctx := r.withUsage(context.Background(), run, node, "judge", "gpt-low")
	if got := g.complete(ctx, providerCfg{BaseURL: srv.URL, Model: "gpt-low"}, "gpt-low", "sys", "user"); got != "ok" {
		t.Fatalf("chat=%q", got)
	}
	if len(stub.attached) != 1 {
		t.Fatalf("usage 应按调用点现采一次，得 %d", len(stub.attached))
	}
	u := stub.attached[0]
	if u.PromptTokens != 42 || u.CompletionTokens != 18 || u.TotalTokens != 60 || u.Model != "gpt-low" || u.Source != "openai-usage" {
		t.Fatalf("usage 采集失配: %+v", u)
	}
	if stub.snapNode != "judge" {
		t.Fatalf("快照节点=%q", stub.snapNode)
	}
}

func Test354UsageCollectorAbsentIsNoop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":9,"total_tokens":9}}`)
	}))
	defer srv.Close()
	g := &Generator{} // 无 collector 绑定
	if got := g.chat(context.Background(), providerCfg{BaseURL: srv.URL, Model: "m"}, "m", "s", "u"); got != "ok" {
		t.Fatalf("chat=%q", got)
	}
}
