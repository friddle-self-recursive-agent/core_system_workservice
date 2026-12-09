// sessionchat419_test.go —— #419「新建工作流」跳转对话 + 预装配回归：
//
//	① prefilledFirstMessage 目标预填（引导句式草稿随创建返回并随会话持久化）；
//	② preassemble ContextPack 候选预装配（workflows 清单摘要 + contract/R-UX-16/#415 词表 refs）；
//	③ 缺省引导句式草稿（preassemble=true 无预填词）；零开关=既有创建行为零翻转。
package sessionchat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type fakeLister struct{ objs []*repository.Object }

func (f fakeLister) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	out := make([]*repository.Object, 0, len(f.objs))
	for _, o := range f.objs {
		if o.Kind == kind && (scope == "" || o.Scope == scope) {
			out = append(out, o)
		}
	}
	return out, nil
}

func prefillTestSvc(t *testing.T, lister ObjectLister) *Service {
	t.Helper()
	svc := New("", fakeObjects{content: "<provider>"}, fakeSecrets{val: "sk-test"})
	svc.Lister = lister
	return svc
}

func createSession(t *testing.T, svc *Service, body string) map[string]any {
	t.Helper()
	mux := http.NewServeMux()
	svc.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/sessions", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("创建会话 HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应解析失败: %v", err)
	}
	return out
}

// TestPrefillAndContextPack #419 预装配主链：目标预填 + 上下文候选装配（断言预装配内容）。
func TestPrefillAndContextPack(t *testing.T) {
	lister := fakeLister{objs: []*repository.Object{
		{Kind: "Workflow", Scope: "global", Name: "deploy-helper"},
		{Kind: "Workflow", Scope: "global", Name: "reviewer"},
		{Kind: "Proposal", Scope: "global", Name: "not-a-workflow"},
	}}
	svc := prefillTestSvc(t, lister)
	out := createSession(t, svc, `{"prefilledFirstMessage":"我想创建一个工作流：每日巡检","preassemble":true}`)

	prefill, _ := out["prefill"].(map[string]any)
	if prefill == nil {
		t.Fatal("prefill 词形缺席")
	}
	if prefill["firstMessage"] != "我想创建一个工作流：每日巡检" {
		t.Fatalf("目标预填失败: %v", prefill["firstMessage"])
	}
	pack, _ := out["contextPack"].(map[string]any)
	if pack == nil {
		t.Fatal("contextPack 词形缺席")
	}
	// 清单摘要只含 Workflow 条目（不混其他 kind）。
	wfs := toStrings(pack["workflows"])
	if len(wfs) != 2 || !strings.Contains(pack["summary"].(string), "deploy-helper") || !strings.Contains(pack["summary"].(string), "reviewer") {
		t.Fatalf("workflows 清单摘要失败: summary=%v workflows=%v", pack["summary"], wfs)
	}
	// refs 词表：R-UX-16 / workflow contract / #415 词表。
	refs := strings.Join(toStrings(pack["refs"]), "|")
	for _, want := range []string{"R-UX-16", "workflow contract", "supply-chain-change"} {
		if !strings.Contains(refs, want) {
			t.Fatalf("refs 缺 %q: %s", want, refs)
		}
	}
	// 随会话持久化（GET 会话读回 prefill）。
	id := out["sessionId"].(string)
	mux := http.NewServeMux()
	svc.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+id, nil))
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["prefill"] == nil {
		t.Fatal("prefill 未随会话持久化")
	}
}

// TestPrefillDefaultsAndZeroFlip #419 缺省引导句式 + 零开关零翻转。
func TestPrefillDefaultsAndZeroFlip(t *testing.T) {
	svc := prefillTestSvc(t, nil)
	// preassemble=true 无预填词 → 缺省引导句式草稿。
	out := createSession(t, svc, `{"preassemble":true}`)
	prefill := out["prefill"].(map[string]any)
	if prefill["firstMessage"] != DefaultNewWorkflowPrefill {
		t.Fatalf("缺省引导句式失败: %v", prefill["firstMessage"])
	}
	pack := out["contextPack"].(map[string]any)
	if pack == nil || !strings.Contains(pack["note"].(string), "缺席") {
		t.Fatalf("清单读面缺席应显式注记: %v", pack)
	}
	if refs := toStrings(pack["refs"]); len(refs) == 0 {
		t.Fatal("缺席注记不应吞掉 refs 词表")
	}
	// 零开关：既有创建行为零翻转（无 prefill 词形）。
	out2 := createSession(t, svc, `{}`)
	if _, has := out2["prefill"]; has {
		t.Fatalf("零开关不应出预装配词形: %v", out2["prefill"])
	}
}

func toStrings(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
